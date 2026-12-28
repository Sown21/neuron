package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Sown21/neuron/kube"
	"github.com/Sown21/neuron/seal"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

var certURL string

var templates *template.Template

var kubeClient *kubernetes.Clientset

var appsWatcher *kube.AppsWatcher

//go:embed templates static
var files embed.FS

type IndexData struct {
	Title string
}

type AppsData struct {
	Title    string
	Groups   []kube.Group
	Warnings []kube.Warning
}

type NodesData struct {
	Title string
	Nodes []kube.Node
}

type SealData struct {
	Title      string
	YAML       string
	Errors     []string
	Namespace  string
	SecretName string
	Keys       []string
}

func main() {
	certURL = os.Getenv("CERT_URL")
	if certURL == "" {
		log.Fatal("la variable d'environnement CERT_URL est obligatoire")
	}

	templates = template.Must(template.ParseFS(files, "templates/*.html"))

	var err error
	var kubeConfig *rest.Config
	kubeClient, kubeConfig, err = kube.NewClient()
	if err != nil {
		log.Fatalf("connexion à Kubernetes: %v", err)
	}

	appsWatcher, err = kube.WatchApps(context.Background(), kubeClient, systemNamespaces())
	if err != nil {
		log.Fatalf("surveillance des apps : %v", err)
	}

	metricsClient, err := kube.NewMetricsClient(kubeConfig)
	if err != nil {
		log.Fatalf("client des métriques : %v", err)
	}
	// metrics-server calcule ses chiffres toutes les 15 s : inutile de l'interroger plus souvent.
	go appsWatcher.WatchMetrics(context.Background(), metricsClient, 15*time.Second)

	dynamicClient, err := dynamic.NewForConfig(kubeConfig)
	if err != nil {
		log.Fatalf("client des outils du cluster : %v", err)
	}
	// Argo CD, CNPG, cert-manager, Longhorn : un outil absent ou illisible est ignoré.
	appsWatcher.WatchTools(context.Background(), dynamicClient, kubeClient.Discovery())

	http.Handle("GET /static/", http.FileServerFS(files))
	http.HandleFunc("GET /{$}", getIndex)
	http.HandleFunc("GET /seal", getSeal)
	http.HandleFunc("POST /seal", sealSecret)
	http.HandleFunc("GET /apps", getApps)
	http.HandleFunc("GET /apps/events", appsEvents)
	http.HandleFunc("GET /apps/detail", appDetail)
	http.HandleFunc("GET /apps/logs", podLogs)
	http.HandleFunc("GET /nodes", getNodes)
	http.HandleFunc("GET /nodes/events", nodesEvents)
	http.HandleFunc("POST /apps/restart", restartApps)
	http.HandleFunc("POST /apps/scale", scaleApps)
	log.Println("neuron écoute sur :8080")
	protection := http.NewCrossOriginProtection()
	err = http.ListenAndServe(":8080", protection.Handler(http.DefaultServeMux))
	if err != nil {
		log.Fatalf("démarrage du serveur : %v", err)
	}
}

func render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	err := templates.ExecuteTemplate(&buf, name, data)
	if err != nil {
		internalError(w, "rendu du template "+name, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}

func internalError(w http.ResponseWriter, action string, err error) {
	http.Error(w, "Erreur interne du serveur", http.StatusInternalServerError)
	log.Printf("%s : %v", action, err)
}

func getIndex(w http.ResponseWriter, r *http.Request) {
	render(w, http.StatusOK, "index.html", IndexData{Title: "Neuron"})
}

func getSeal(w http.ResponseWriter, r *http.Request) {
	render(w, http.StatusOK, "seal.html", SealData{Title: "Sceller un secret"})
}

func getApps(w http.ResponseWriter, r *http.Request) {
	groups, err := appsWatcher.Groups()
	if err != nil {
		internalError(w, "liste des apps", err)
		return
	}
	warnings, err := appsWatcher.Warnings(time.Now())
	if err != nil {
		internalError(w, "liste des avertissements", err)
		return
	}
	render(w, http.StatusOK, "apps.html", AppsData{Title: "Apps", Groups: groups, Warnings: warnings})
}

func sealSecret(w http.ResponseWriter, r *http.Request) {
	var missingFields []string
	var invalidFields []string

	namespace := strings.TrimSpace(r.FormValue("namespace"))
	if namespace == "" {
		missingFields = append(missingFields, "namespace")
	}
	secret := strings.TrimSpace(r.FormValue("secret_name"))
	if secret == "" {
		missingFields = append(missingFields, "nom du secret")
	}
	keys := r.PostForm["key"]
	values := r.PostForm["value"]
	if len(keys) == 0 || len(keys) != len(values) {
		http.Error(w, "lignes clé / valeur incomplètes", http.StatusBadRequest)
		return
	}

	var formKeys []string
	for _, key := range keys {
		formKeys = append(formKeys, strings.TrimSpace(key))
	}
	formErrors := func(errs []string) {
		render(w, http.StatusBadRequest, "seal.html", SealData{
			Title:      "Sceller un secret",
			Errors:     errs,
			Namespace:  namespace,
			SecretName: secret,
			Keys:       formKeys,
		})
	}

	secretData := make(map[string]string)
	for i := range keys {
		key := strings.TrimSpace(keys[i])
		value := values[i]
		if key == "" || value == "" {
			missingFields = append(missingFields, fmt.Sprintf("clé / valeur ligne %d", i+1))
			continue
		}
		if len(validation.IsConfigMapKey(key)) > 0 {
			invalidFields = append(invalidFields, fmt.Sprintf("clé « %s » invalide : lettres, chiffres, « - », « _ » et « . »", key))
			continue
		}
		if _, exists := secretData[key]; exists {
			invalidFields = append(invalidFields, fmt.Sprintf("clé « %s » en double", key))
			continue
		}
		secretData[key] = value
	}

	if len(missingFields) > 0 {
		formErrors([]string{"champs obligatoires manquants : " + strings.Join(missingFields, ", ")})
		return
	}

	if len(validation.IsDNS1123Label(namespace)) > 0 {
		invalidFields = append(invalidFields, "namespace invalide : minuscules, chiffres et « - », 63 caractères max")
	}
	if len(validation.IsDNS1123Subdomain(secret)) > 0 {
		invalidFields = append(invalidFields, "nom du secret invalide : minuscules, chiffres, « - » et « . », 253 caractères max")
	}

	if len(invalidFields) > 0 {
		formErrors(invalidFields)
		return
	}

	cert, err := seal.FetchCert(certURL)
	if err != nil {
		internalError(w, "récupération du certificat", err)
		return
	}

	derCertificate, err := seal.OpenPem(cert)
	if err != nil {
		internalError(w, "ouverture du certificat", err)
		return
	}

	parsedCertificate, err := seal.DecodeCertificate(derCertificate)
	if err != nil {
		internalError(w, "décodage du certificat", err)
		return
	}

	rsaKey, err := seal.ExtractRSAKey(parsedCertificate)
	if err != nil {
		internalError(w, "extraction de la clé rsa", err)
		return
	}

	encryptedData := make(map[string]string)
	for key, value := range secretData {
		sealedValue, err := seal.SealValue(rsaKey, namespace, secret, value)
		if err != nil {
			internalError(w, "chiffrement de la valeur de la clé "+key, err)
			return
		}
		encryptedData[key] = sealedValue
	}

	sealedSecret := seal.BuildSealedSecret(namespace, secret, encryptedData)
	yamlOutput, err := seal.ToYAML(sealedSecret)
	if err != nil {
		internalError(w, "conversion en YAML", err)
		return
	}

	render(w, http.StatusOK, "seal.html", SealData{Title: "Sceller un secret", YAML: yamlOutput})
}

func appsEvents(w http.ResponseWriter, r *http.Request) {
	changes, unsubscribe := appsWatcher.Subscribe()
	defer unsubscribe()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	stream := http.NewResponseController(w)

	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			// Renvoyer les avertissements sert de ping et rafraîchit leur âge affiché.
			err := sendWarnings(w)
			if err != nil {
				log.Printf("rendu des avertissements en direct : %v", err)
				return
			}
		case <-changes:
			rows, err := renderAppRows()
			if err != nil {
				log.Printf("rendu des apps en direct : %v", err)
				return
			}
			writeSSE(w, "", rows)
			err = sendWarnings(w)
			if err != nil {
				log.Printf("rendu des avertissements en direct : %v", err)
				return
			}
		}
		err := stream.Flush()
		if err != nil {
			return
		}
	}
}

func getNodes(w http.ResponseWriter, r *http.Request) {
	nodes, err := appsWatcher.Nodes(time.Now())
	if err != nil {
		internalError(w, "liste des nœuds", err)
		return
	}
	render(w, http.StatusOK, "nodes.html", NodesData{Title: "Nœuds", Nodes: nodes})
}

// nodesEvents renvoie la liste des nœuds à chaque changement (nœud, pod, métriques).
func nodesEvents(w http.ResponseWriter, r *http.Request) {
	changes, unsubscribe := appsWatcher.Subscribe()
	defer unsubscribe()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	stream := http.NewResponseController(w)

	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			fmt.Fprint(w, ": ping\n\n")
		case <-changes:
			nodes, err := appsWatcher.Nodes(time.Now())
			if err != nil {
				log.Printf("liste des nœuds en direct : %v", err)
				return
			}
			var buf bytes.Buffer
			err = templates.ExecuteTemplate(&buf, "nodes-list", nodes)
			if err != nil {
				log.Printf("rendu des nœuds en direct : %v", err)
				return
			}
			writeSSE(w, "", buf.String())
		}
		err := stream.Flush()
		if err != nil {
			return
		}
	}
}

// sendWarnings envoie la carte des avertissements comme événement SSE nommé « warnings »,
// à côté du flux par défaut qui transporte la liste des apps.
func sendWarnings(w http.ResponseWriter) error {
	warnings, err := appsWatcher.Warnings(time.Now())
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	err = templates.ExecuteTemplate(&buf, "apps-warnings", warnings)
	if err != nil {
		return fmt.Errorf("rendu du template apps-warnings : %w", err)
	}
	writeSSE(w, "warnings", buf.String())
	return nil
}

// sseLineBreaks : pour un navigateur, \r, \n et \r\n terminent tous une ligne SSE.
// Les messages d'événements viennent en partie des apps (réponse d'une sonde HTTP en échec) :
// un saut de ligne laissé dans le contenu permettrait d'injecter des lignes « data: » ou « event: ».
var sseLineBreaks = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

// writeSSE écrit une trame Server-Sent Events sur une seule ligne « data: ».
// Un nom d'événement vide envoie un message par défaut (onmessage côté navigateur).
func writeSSE(w io.Writer, event, payload string) {
	if event != "" {
		fmt.Fprintf(w, "event: %s\n", event)
	}
	fmt.Fprintf(w, "data: %s\n\n", sseLineBreaks.Replace(payload))
}

func renderAppRows() (string, error) {
	groups, err := appsWatcher.Groups()
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	err = templates.ExecuteTemplate(&buf, "apps-groups", groups)
	if err != nil {
		return "", fmt.Errorf("rendu du template apps-groups : %w", err)
	}
	return buf.String(), nil
}

var defaultSystemNamespaces = []string{
	"argocd", "cert-manager", "cloudflared", "cnpg-system", "kube-node-lease", "kube-public",
	"kube-system", "local-path-storage", "longhorn-system", "monitoring", "system-upgrade", "traefik",
}

func systemNamespaces() []string {
	value := os.Getenv("SYSTEM_NAMESPACES")
	if value == "" {
		return defaultSystemNamespaces
	}
	var namespaces []string
	for _, ns := range strings.Split(value, ",") {
		ns = strings.TrimSpace(ns)
		if ns != "" {
			namespaces = append(namespaces, ns)
		}
	}
	return namespaces
}

const maxReplicas = 20

type target struct {
	Kind      string
	Namespace string
	Name      string
}

func (t target) String() string {
	return t.Kind + "/" + t.Namespace + "/" + t.Name
}

// parseKey découpe une clé d'app « type/namespace/nom » et vérifie que chaque partie a une forme valide.
func parseKey(value string) (kind, namespace, name string, err error) {
	parts := strings.SplitN(value, "/", 3)
	if len(parts) != 3 || parts[0] == "" || len(validation.IsDNS1123Label(parts[1])) > 0 || len(validation.IsDNS1123Subdomain(parts[2])) > 0 {
		return "", "", "", fmt.Errorf("app « %s » invalide", value)
	}
	return parts[0], parts[1], parts[2], nil
}

// appDetail renvoie le fragment HTML de la fiche d'une app, affiché dans le panneau latéral.
func appDetail(w http.ResponseWriter, r *http.Request) {
	kind, namespace, name, err := parseKey(r.URL.Query().Get("app"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	detail, found := appsWatcher.Detail(kind, namespace, name, time.Now())
	if !found {
		http.Error(w, "cette app n'existe plus", http.StatusNotFound)
		return
	}
	render(w, http.StatusOK, "app-detail", detail)
}

// podLogs relaie en SSE les logs d'un conteneur : événement « logs » (tableau JSON de lignes),
// puis « end » quand le flux s'arrête. Le pod et le conteneur doivent exister dans le cache.
// Les lignes ne sont ni stockées ni écrites dans les journaux de neuron.
func podLogs(w http.ResponseWriter, r *http.Request) {
	namespace, name, found := strings.Cut(r.URL.Query().Get("pod"), "/")
	if !found || len(validation.IsDNS1123Label(namespace)) > 0 || len(validation.IsDNS1123Subdomain(name)) > 0 {
		http.Error(w, "pod invalide", http.StatusBadRequest)
		return
	}
	containers, known := appsWatcher.PodContainers(namespace, name)
	if !known {
		http.Error(w, "ce pod n'existe plus", http.StatusNotFound)
		return
	}
	container := r.URL.Query().Get("container")
	if container == "" {
		container = containers[0]
	}
	if !slices.Contains(containers, container) {
		http.Error(w, "conteneur inconnu", http.StatusBadRequest)
		return
	}
	previous := r.URL.Query().Get("previous") == "1"

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	stream := http.NewResponseController(w)
	ctx, cancel := context.WithCancel(r.Context())
	// La réponse ne doit plus être touchée une fois le handler terminé : on arrête le ping
	// et on attend qu'il ait vraiment fini avant de rendre la main.
	var pinger sync.WaitGroup
	defer func() {
		cancel()
		pinger.Wait()
	}()

	// Un seul écrivain à la fois : la lecture des logs et le ping partagent la réponse.
	var mu sync.Mutex
	send := func(event, payload string) error {
		mu.Lock()
		defer mu.Unlock()
		writeSSE(w, event, payload)
		return stream.Flush()
	}
	pinger.Add(1)
	go func() {
		defer pinger.Done()
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				mu.Lock()
				fmt.Fprint(w, ": ping\n\n")
				err := stream.Flush()
				mu.Unlock()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	err := kube.StreamLogs(ctx, kubeClient, namespace, name, container, previous, func(lines []string) error {
		payload, err := json.Marshal(lines)
		if err != nil {
			return err
		}
		return send("logs", string(payload))
	})
	if ctx.Err() != nil {
		return
	}
	message := "fin du flux"
	if err != nil {
		log.Printf("logs de %s/%s (%s) : %v", namespace, name, container, err)
		message = "logs indisponibles"
		if previous {
			message = "pas de logs précédents pour ce conteneur"
		}
	}
	send("end", message)
}

// parseTargets lit les clés « type/namespace/nom » envoyées par l'interface et vérifie que chaque app
// existe et autorise l'action demandée : on ne fait pas confiance aux cases désactivées dans le HTML.
func parseTargets(values []string, allowed func(kube.App) bool, action string) ([]target, error) {
	if len(values) == 0 {
		return nil, fmt.Errorf("aucune app sélectionnée")
	}
	targets := make([]target, 0, len(values))
	for _, value := range values {
		kind, namespace, name, err := parseKey(value)
		if err != nil {
			return nil, err
		}
		app, found := appsWatcher.Find(kind, namespace, name)
		if !found {
			return nil, fmt.Errorf("app « %s » introuvable", value)
		}
		if !allowed(app) {
			return nil, fmt.Errorf("%s impossible sur « %s »", action, value)
		}
		targets = append(targets, target{Kind: app.Kind, Namespace: app.Namespace, Name: app.Name})
	}
	return targets, nil
}

func restartApps(w http.ResponseWriter, r *http.Request) {
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "formulaire illisible", http.StatusBadRequest)
		return
	}
	targets, err := parseTargets(r.PostForm["app"], func(a kube.App) bool { return a.CanRestart }, "redémarrage")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	var failed []string
	for _, t := range targets {
		err := kube.Restart(r.Context(), kubeClient, t.Kind, t.Namespace, t.Name)
		if err != nil {
			log.Printf("redémarrage de %s : %v", t, err)
			failed = append(failed, t.String())
		}
	}
	actionResult(w, failed)
}

func scaleApps(w http.ResponseWriter, r *http.Request) {
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "formulaire illisible", http.StatusBadRequest)
		return
	}
	targets, err := parseTargets(r.PostForm["app"], func(a kube.App) bool { return a.CanScale }, "scale")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	values := r.PostForm["replicas"]
	if len(values) != len(targets) {
		http.Error(w, "nombre de replicas manquant", http.StatusBadRequest)
		return
	}

	replicas := make([]int32, len(values))
	for i, value := range values {
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > maxReplicas {
			http.Error(w, fmt.Sprintf("nombre de replicas invalide : entre 0 et %d", maxReplicas), http.StatusBadRequest)
			return
		}
		replicas[i] = int32(n)
	}

	var failed []string
	for i, t := range targets {
		err := kube.Scale(r.Context(), kubeClient, t.Kind, t.Namespace, t.Name, replicas[i])
		if err != nil {
			log.Printf("scale de %s à %d : %v", t, replicas[i], err)
			failed = append(failed, t.String())
		}
	}
	actionResult(w, failed)
}

func actionResult(w http.ResponseWriter, failed []string) {
	if len(failed) > 0 {
		http.Error(w, "l'action a échoué pour : "+strings.Join(failed, ", "), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
