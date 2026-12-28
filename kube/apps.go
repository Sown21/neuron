package kube

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	appslisters "k8s.io/client-go/listers/apps/v1"
	batchlisters "k8s.io/client-go/listers/batch/v1"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"
)

type Pod struct {
	Name     string
	Status   string
	Kind     string
	Restarts int32  // redémarrages cumulés de tous les conteneurs
	Usage    string // consommation actuelle, ex. « cpu 5m · mém. 40Mi » ; vide sans metrics-server
	LastExit string // raison du dernier arrêt d'un conteneur, ex. « OOMKilled (code 137) »
}

// Detail résume les redémarrages pour l'info-bulle ; vide si le pod n'a jamais redémarré.
func (p Pod) Detail() string {
	if p.Restarts == 0 {
		return ""
	}
	detail := fmt.Sprintf("%d redémarrage", p.Restarts)
	if p.Restarts > 1 {
		detail += "s"
	}
	if p.LastExit != "" {
		detail += ", dernier arrêt : " + p.LastExit
	}
	return detail
}

type App struct {
	Kind       string
	Namespace  string
	Name       string
	Ready      int32
	Desired    int32
	State      string
	Pods       []Pod
	CanRestart bool
	CanScale   bool
	// Consommation, si metrics-server répond : total des pods, et part de sa limite mémoire
	// utilisée par le pod le plus chargé (seulement si ses conteneurs ont tous une limite).
	Usage       string
	HasMemLimit bool
	MemPercent  int
	label       string // libellé du type quand le Kind brut est peu parlant (ex. « postgres »)
	stateText   string // libellé d'état propre à l'app (ex. « suspendu » pour un CronJob)
}

// Key identifie une app de façon unique : deux types différents peuvent porter le même nom dans un namespace.
func (a App) Key() string {
	return a.Kind + "/" + a.Namespace + "/" + a.Name
}

type Group struct {
	Namespace string
	System    bool
	Apps      []App
}

var stateLabels = map[string]string{
	"ok":      "ok",
	"warn":    "en attente",
	"rollout": "redémarre",
	"off":     "arrêté",
	"sleep":   "en veille",
}

var stateRanks = map[string]int{"warn": 0, "rollout": 1, "ok": 2, "sleep": 3, "off": 4}

func (a App) StateLabel() string {
	if a.stateText != "" {
		return a.stateText
	}
	return stateLabels[a.State]
}

func (a App) KindLabel() string {
	if a.label != "" {
		return a.label
	}
	return strings.ToLower(a.Kind)
}

// ownerLabels donne un libellé plus parlant à certains types d'opérateurs, par groupe d'API.
var ownerLabels = map[string]string{
	"postgresql.cnpg.io": "postgres",
}

// MemBar est la largeur de la barre mémoire, bornée à 100 % même si le pod dépasse sa limite.
func (a App) MemBar() int {
	return min(a.MemPercent, 100)
}

func (a App) PodsLabel() string {
	if len(a.Pods) == 0 {
		return "aucun pod"
	}
	parts := make([]string, 0, len(a.Pods))
	for _, p := range a.Pods {
		part := p.Name + " " + p.Status
		if detail := p.Detail(); detail != "" {
			part += " (" + detail + ")"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

type AppsWatcher struct {
	deployments  appslisters.DeploymentLister
	statefulSets appslisters.StatefulSetLister
	daemonSets   appslisters.DaemonSetLister
	pods         corelisters.PodLister
	events       corelisters.EventLister
	nodes        corelisters.NodeLister
	cronJobs     batchlisters.CronJobLister
	jobs         batchlisters.JobLister
	system       map[string]bool
	mu           sync.Mutex
	subscribers  map[chan struct{}]struct{}
	metricsMu    sync.RWMutex
	podUsage     map[string]usage
	nodeUsage    map[string]usage
	tools        tools
}

func WatchApps(ctx context.Context, client *kubernetes.Clientset, systemNamespaces []string) (*AppsWatcher, error) {
	factory := informers.NewSharedInformerFactory(client, 0)
	deployments := factory.Apps().V1().Deployments()
	statefulSets := factory.Apps().V1().StatefulSets()
	daemonSets := factory.Apps().V1().DaemonSets()
	pods := factory.Core().V1().Pods()
	events := factory.Core().V1().Events()
	nodes := factory.Core().V1().Nodes()
	cronJobs := factory.Batch().V1().CronJobs()
	jobs := factory.Batch().V1().Jobs()

	watcher := &AppsWatcher{
		deployments:  deployments.Lister(),
		statefulSets: statefulSets.Lister(),
		daemonSets:   daemonSets.Lister(),
		pods:         pods.Lister(),
		events:       events.Lister(),
		nodes:        nodes.Lister(),
		cronJobs:     cronJobs.Lister(),
		jobs:         jobs.Lister(),
		system:       make(map[string]bool),
		subscribers:  make(map[chan struct{}]struct{}),
	}
	for _, ns := range systemNamespaces {
		watcher.system[ns] = true
	}

	handler := cache.ResourceEventHandlerFuncs{
		AddFunc:    func(obj any) { watcher.notify() },
		UpdateFunc: func(oldObj, newObj any) { watcher.notify() },
		DeleteFunc: func(obj any) { watcher.notify() },
	}
	for _, informer := range []cache.SharedIndexInformer{
		deployments.Informer(), statefulSets.Informer(), daemonSets.Informer(), pods.Informer(), events.Informer(), nodes.Informer(), cronJobs.Informer(), jobs.Informer(),
	} {
		_, err := informer.AddEventHandler(handler)
		if err != nil {
			return nil, fmt.Errorf("abonnement aux changements : %w", err)
		}
	}

	factory.Start(ctx.Done())

	syncCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for informer, synced := range factory.WaitForCacheSync(syncCtx.Done()) {
		if !synced {
			return nil, fmt.Errorf("synchronisation du cache %v impossible", informer)
		}
	}
	return watcher, nil
}

func (w *AppsWatcher) Groups() ([]Group, error) {
	workloads, err := w.workloads()
	if err != nil {
		return nil, err
	}

	byNamespace := make(map[string][]App)
	claimed := make(map[string]bool)
	for _, wl := range workloads {
		app, err := w.toApp(wl)
		if err != nil {
			return nil, err
		}
		w.addUsage(&app)
		byNamespace[app.Namespace] = append(byNamespace[app.Namespace], app)
		for _, p := range app.Pods {
			claimed[app.Namespace+"/"+p.Name] = true
		}
	}

	crons, err := w.cronApps(claimed)
	if err != nil {
		return nil, err
	}
	for _, app := range crons {
		w.addUsage(&app)
		byNamespace[app.Namespace] = append(byNamespace[app.Namespace], app)
	}

	others, err := w.otherApps(claimed)
	if err != nil {
		return nil, err
	}
	for _, app := range others {
		w.addUsage(&app)
		byNamespace[app.Namespace] = append(byNamespace[app.Namespace], app)
	}

	groups := make([]Group, 0, len(byNamespace))
	for ns, apps := range byNamespace {
		slices.SortFunc(apps, func(a, b App) int {
			return cmp.Or(cmp.Compare(stateRanks[a.State], stateRanks[b.State]), cmp.Compare(a.Name, b.Name))
		})
		groups = append(groups, Group{Namespace: ns, System: w.system[ns], Apps: apps})
	}
	slices.SortFunc(groups, func(a, b Group) int {
		return cmp.Compare(a.Namespace, b.Namespace)
	})
	return groups, nil
}

func (w *AppsWatcher) Subscribe() (<-chan struct{}, func()) {
	changes := make(chan struct{}, 1)
	changes <- struct{}{}

	w.mu.Lock()
	w.subscribers[changes] = struct{}{}
	w.mu.Unlock()

	unsubscribe := func() {
		w.mu.Lock()
		delete(w.subscribers, changes)
		w.mu.Unlock()
	}
	return changes, unsubscribe
}

func (w *AppsWatcher) notify() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for changes := range w.subscribers {
		select {
		case changes <- struct{}{}:
		default:
		}
	}
}

// workload rassemble ce qui est commun aux Deployments, StatefulSets et DaemonSets,
// pour que toApp n'ait pas à connaître chaque type.
type workload struct {
	kind       string
	namespace  string
	name       string
	selector   *metav1.LabelSelector
	desired    int32
	ready      int32
	rolling    bool   // rollout en cours, d'après le status du contrôleur
	versionKey string // sinon, label des pods qui change à chaque version (Deployment)
	canRestart bool
	canScale   bool
	sleepy     bool // mis en veille à 0 pod par Sablier quand personne ne s'en sert
}

// sablierManaged dit si Sablier gère l'app : il la met à 0 pod quand elle ne sert pas
// et la relance à la première requête. À 0 pod, elle est donc en veille, pas arrêtée.
func sablierManaged(labels map[string]string) bool {
	return labels["sablier.enable"] == "true"
}

func (w *AppsWatcher) workloads() ([]workload, error) {
	deployments, err := w.deployments.List(labels.Everything())
	if err != nil {
		return nil, fmt.Errorf("lecture du cache des deployments : %w", err)
	}
	statefulSets, err := w.statefulSets.List(labels.Everything())
	if err != nil {
		return nil, fmt.Errorf("lecture du cache des statefulsets : %w", err)
	}
	daemonSets, err := w.daemonSets.List(labels.Everything())
	if err != nil {
		return nil, fmt.Errorf("lecture du cache des daemonsets : %w", err)
	}

	result := make([]workload, 0, len(deployments)+len(statefulSets)+len(daemonSets))
	for _, d := range deployments {
		result = append(result, workload{
			kind: "Deployment", namespace: d.Namespace, name: d.Name, selector: d.Spec.Selector,
			desired: replicasOrOne(d.Spec.Replicas), ready: d.Status.ReadyReplicas,
			versionKey: "pod-template-hash", canRestart: true, canScale: true,
			sleepy: sablierManaged(d.Labels),
		})
	}
	for _, s := range statefulSets {
		result = append(result, workload{
			kind: "StatefulSet", namespace: s.Namespace, name: s.Name, selector: s.Spec.Selector,
			desired: replicasOrOne(s.Spec.Replicas), ready: s.Status.ReadyReplicas,
			rolling:    s.Status.UpdateRevision != "" && s.Status.CurrentRevision != s.Status.UpdateRevision,
			canRestart: true, canScale: true,
			sleepy: sablierManaged(s.Labels),
		})
	}
	for _, d := range daemonSets {
		// Un DaemonSet place un pod par nœud éligible : le nombre voulu vient du status, pas du spec.
		result = append(result, workload{
			kind: "DaemonSet", namespace: d.Namespace, name: d.Name, selector: d.Spec.Selector,
			desired: d.Status.DesiredNumberScheduled, ready: d.Status.NumberReady,
			rolling:    d.Status.UpdatedNumberScheduled < d.Status.DesiredNumberScheduled,
			canRestart: true,
		})
	}
	return result, nil
}

func replicasOrOne(replicas *int32) int32 {
	if replicas == nil {
		return 1
	}
	return *replicas
}

func (w *AppsWatcher) toApp(wl workload) (App, error) {
	selector, err := metav1.LabelSelectorAsSelector(wl.selector)
	if err != nil {
		return App{}, fmt.Errorf("sélecteur du %s %s/%s : %w", wl.kind, wl.namespace, wl.name, err)
	}
	pods, err := w.pods.Pods(wl.namespace).List(selector)
	if err != nil {
		return App{}, fmt.Errorf("lecture du cache des pods : %w", err)
	}
	slices.SortFunc(pods, func(a, b *corev1.Pod) int {
		return cmp.Compare(a.Name, b.Name)
	})

	app := App{
		Kind:       wl.kind,
		Namespace:  wl.namespace,
		Name:       wl.name,
		Ready:      wl.ready,
		Desired:    wl.desired,
		Pods:       make([]Pod, 0, len(pods)),
		CanRestart: wl.canRestart,
		CanScale:   wl.canScale,
	}
	versions := make(map[string]bool)
	for _, p := range pods {
		app.Pods = append(app.Pods, toPod(p))
		if wl.versionKey != "" {
			versions[p.Labels[wl.versionKey]] = true
		}
	}
	app.State = appState(app.Desired, app.Ready, wl.rolling || len(versions) > 1)
	if app.State == "off" && wl.sleepy {
		app.State = "sleep"
	}
	return app, nil
}

// otherApps regroupe les pods qu'aucun Deployment, StatefulSet ou DaemonSet ne réclame
// (bases CloudNativePG, Jobs, composants internes de Longhorn…) par propriétaire.
// Ces apps sont en lecture seule : leur cycle de vie appartient à un opérateur.
func (w *AppsWatcher) otherApps(claimed map[string]bool) ([]App, error) {
	pods, err := w.pods.List(labels.Everything())
	if err != nil {
		return nil, fmt.Errorf("lecture du cache des pods : %w", err)
	}
	slices.SortFunc(pods, func(a, b *corev1.Pod) int {
		return cmp.Compare(a.Name, b.Name)
	})

	byOwner := make(map[string]*App)
	var order []string
	for _, p := range pods {
		// Un pod terminé avec succès (Job fini) n'apporte rien : on ne le montre pas.
		if claimed[p.Namespace+"/"+p.Name] || p.Status.Phase == corev1.PodSucceeded {
			continue
		}
		kind, name, label := "Pod", p.Name, ""
		if owner := podOwner(p); owner != nil {
			kind, name = owner.Kind, owner.Name
			if gv, err := schema.ParseGroupVersion(owner.APIVersion); err == nil {
				label = ownerLabels[gv.Group]
			}
		}
		key := kind + "/" + p.Namespace + "/" + name
		app, found := byOwner[key]
		if !found {
			app = &App{Kind: kind, Namespace: p.Namespace, Name: name, label: label}
			byOwner[key] = app
			order = append(order, key)
		}
		pod := toPod(p)
		app.Pods = append(app.Pods, pod)
		app.Desired++
		if pod.Kind == "ready" {
			app.Ready++
		}
	}

	apps := make([]App, 0, len(order))
	for _, key := range order {
		app := byOwner[key]
		app.State = appState(app.Desired, app.Ready, false)
		apps = append(apps, *app)
	}
	return apps, nil
}

// podOwner renvoie le contrôleur du pod, ou à défaut son premier propriétaire.
func podOwner(p *corev1.Pod) *metav1.OwnerReference {
	if owner := metav1.GetControllerOf(p); owner != nil {
		return owner
	}
	if len(p.OwnerReferences) > 0 {
		return &p.OwnerReferences[0]
	}
	return nil
}

func appState(desired, ready int32, rolling bool) string {
	switch {
	case desired == 0:
		return "off"
	case rolling:
		return "rollout"
	case ready >= desired:
		return "ok"
	default:
		return "warn"
	}
}

func toPod(p *corev1.Pod) Pod {
	pod := Pod{Name: p.Name}
	var worst int32 = -1
	for _, c := range p.Status.ContainerStatuses {
		pod.Restarts += c.RestartCount
		// On garde l'arrêt du conteneur qui a le plus redémarré : c'est lui qui pose problème.
		if t := c.LastTerminationState.Terminated; t != nil && c.RestartCount > worst {
			worst = c.RestartCount
			pod.LastExit = fmt.Sprintf("%s (code %d)", cmp.Or(t.Reason, "Terminated"), t.ExitCode)
		}
	}
	pod.Status, pod.Kind = podStatus(p)
	return pod
}

func podStatus(p *corev1.Pod) (status, kind string) {
	if p.DeletionTimestamp != nil {
		return "Terminating", "term"
	}
	for _, c := range p.Status.ContainerStatuses {
		if c.State.Waiting != nil && c.State.Waiting.Reason != "" {
			return c.State.Waiting.Reason, "pending"
		}
	}
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue {
			return string(p.Status.Phase), "ready"
		}
	}
	return string(p.Status.Phase) + ", pas prêt", "pending"
}
