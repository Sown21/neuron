package main

import (
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/Sown21/neuron/seal"
	"k8s.io/apimachinery/pkg/util/validation"
)

var certURL string

type IndexData struct {
	Title string
}

type SealData struct {
	Title string
	YAML  string
}

func main() {
	certURL = os.Getenv("CERT_URL")
	if certURL == "" {
		log.Fatal("la variable d'environnement CERT_URL est obligatoire")
	}

	http.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.Dir("static"))))
	http.HandleFunc("GET /{$}", getIndex)
	http.HandleFunc("GET /seal", getSeal)
	http.HandleFunc("POST /seal", sealSecret)
	log.Println("neuron écoute sur :8080")
	err := http.ListenAndServe(":8080", nil)
	if err != nil {
		log.Fatalf("démarrage du serveur : %v", err)
	}
}

func getIndex(w http.ResponseWriter, r *http.Request) {
	data := IndexData{Title: "Neuron"}
	tmpl, err := template.ParseFiles("./templates/index.html")
	if err != nil {
		http.Error(w, "Erreur interne du server", http.StatusInternalServerError)
		log.Printf("chargement du template index.html : %v", err)
		return
	}
	err = tmpl.Execute(w, data)
	if err != nil {
		http.Error(w, "Erreur interne du server", http.StatusInternalServerError)
		log.Printf("rendu du template index.html : %v", err)
		return
	}
}

func getSeal(w http.ResponseWriter, r *http.Request) {
	data := SealData{Title: "Sceller un secret"}
	tmpl, err := template.ParseFiles("./templates/seal.html")
	if err != nil {
		http.Error(w, "Erreur interne du server", http.StatusInternalServerError)
		log.Printf("chargement du template seal.html : %v", err)
		return
	}
	err = tmpl.Execute(w, data)
	if err != nil {
		http.Error(w, "Erreur interne du server", http.StatusInternalServerError)
		log.Printf("rendu du template seal.html : %v", err)
		return
	}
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

	secretData := make(map[string]string)
	for i := range keys {
		key := strings.TrimSpace(keys[i])
		value := values[i]
		if key == "" || value == "" {
			missingFields = append(missingFields, fmt.Sprintf("clé / valeur ligne %d", i+1))
			continue
		}
		if len(validation.IsConfigMapKey(key)) > 0 {
			invalidFields = append(invalidFields, fmt.Sprintf("clé « %s » (lettres, chiffres, « - », « _ » et « . »)", key))
			continue
		}
		if _, exists := secretData[key]; exists {
			invalidFields = append(invalidFields, fmt.Sprintf("clé « %s » en double", key))
			continue
		}
		secretData[key] = value
	}

	if len(missingFields) > 0 {
		http.Error(w, "champs obligatoires manquants : "+strings.Join(missingFields, ", "), http.StatusBadRequest)
		return
	}

	if len(validation.IsDNS1123Label(namespace)) > 0 {
		invalidFields = append(invalidFields, "namespace (minuscules, chiffres et « - », 63 caractères max)")
	}
	if len(validation.IsDNS1123Subdomain(secret)) > 0 {
		invalidFields = append(invalidFields, "nom du secret (minuscules, chiffres, « - » et « . », 253 caractères max)")
	}

	if len(invalidFields) > 0 {
		http.Error(w, "champs invalides : "+strings.Join(invalidFields, " ; "), http.StatusBadRequest)
		return
	}

	cert, err := seal.FetchCert(certURL)
	if err != nil {
		http.Error(w, "Erreur interne du server", http.StatusInternalServerError)
		log.Printf("récupération du certificat : %v", err)
		return
	}

	derCertificate, err := seal.OpenPem(cert)
	if err != nil {
		http.Error(w, "Erreur interne du server", http.StatusInternalServerError)
		log.Printf("ouverture du certificat: %v", err)
		return
	}

	parsedCertificate, err := seal.DecodeCertificate(derCertificate)
	if err != nil {
		http.Error(w, "Erreur interne du server", http.StatusInternalServerError)
		log.Printf("décodage du certificat: %v", err)
		return
	}

	rsaKey, err := seal.ExtractRSAKey(parsedCertificate)
	if err != nil {
		http.Error(w, "Erreur interne du server", http.StatusInternalServerError)
		log.Printf("extraction de la clé rsa: %v", err)
		return
	}

	encryptedData := make(map[string]string)
	for key, value := range secretData {
		sealedValue, err := seal.SealValue(rsaKey, namespace, secret, value)
		if err != nil {
			http.Error(w, "Erreur interne du server", http.StatusInternalServerError)
			log.Printf("chiffrement de la valeur de la clé %s: %v", key, err)
			return
		}
		encryptedData[key] = sealedValue
	}

	sealedSecret := seal.BuildSealedSecret(namespace, secret, encryptedData)
	yamlOutput, err := seal.ToYAML(sealedSecret)
	if err != nil {
		http.Error(w, "Erreur interne du server", http.StatusInternalServerError)
		log.Printf("conversion en YAML: %v", err)
		return
	}

	data := SealData{Title: "SealedSecret", YAML: yamlOutput}
	tmpl, err := template.ParseFiles("./templates/seal.html")
	if err != nil {
		http.Error(w, "Erreur interne du server", http.StatusInternalServerError)
		log.Printf("chargement du template seal.html : %v", err)
		return
	}
	err = tmpl.Execute(w, data)
	if err != nil {
		http.Error(w, "Erreur interne du server", http.StatusInternalServerError)
		log.Printf("rendu du template seal.html : %v", err)
		return
	}
}
