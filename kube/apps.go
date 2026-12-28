package kube

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	appslisters "k8s.io/client-go/listers/apps/v1"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"
)

type Pod struct {
	Name   string
	Status string
	Kind   string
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
}

var stateRanks = map[string]int{"warn": 0, "rollout": 1, "ok": 2, "off": 3}

func (a App) StateLabel() string {
	return stateLabels[a.State]
}

// kindLabels donne un nom plus parlant que le type Kubernetes brut quand c'est utile.
var kindLabels = map[string]string{}

func (a App) KindLabel() string {
	if label, ok := kindLabels[a.Kind]; ok {
		return label
	}
	return strings.ToLower(a.Kind)
}

func (a App) PodsLabel() string {
	if len(a.Pods) == 0 {
		return "aucun pod"
	}
	parts := make([]string, 0, len(a.Pods))
	for _, p := range a.Pods {
		parts = append(parts, p.Name+" "+p.Status)
	}
	return strings.Join(parts, ", ")
}

type AppsWatcher struct {
	deployments appslisters.DeploymentLister
	pods        corelisters.PodLister
	system      map[string]bool
	mu          sync.Mutex
	subscribers map[chan struct{}]struct{}
}

func WatchApps(ctx context.Context, client *kubernetes.Clientset, systemNamespaces []string) (*AppsWatcher, error) {
	factory := informers.NewSharedInformerFactory(client, 0)
	deployments := factory.Apps().V1().Deployments()
	pods := factory.Core().V1().Pods()

	watcher := &AppsWatcher{
		deployments: deployments.Lister(),
		pods:        pods.Lister(),
		system:      make(map[string]bool),
		subscribers: make(map[chan struct{}]struct{}),
	}
	for _, ns := range systemNamespaces {
		watcher.system[ns] = true
	}

	handler := cache.ResourceEventHandlerFuncs{
		AddFunc:    func(obj any) { watcher.notify() },
		UpdateFunc: func(oldObj, newObj any) { watcher.notify() },
		DeleteFunc: func(obj any) { watcher.notify() },
	}
	for _, informer := range []cache.SharedIndexInformer{deployments.Informer(), pods.Informer()} {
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
	deployments, err := w.deployments.List(labels.Everything())
	if err != nil {
		return nil, fmt.Errorf("lecture du cache des deployments : %w", err)
	}

	byNamespace := make(map[string][]App)
	for _, d := range deployments {
		app, err := w.toApp(d)
		if err != nil {
			return nil, err
		}
		byNamespace[d.Namespace] = append(byNamespace[d.Namespace], app)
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

func (w *AppsWatcher) toApp(d *appsv1.Deployment) (App, error) {
	desired := int32(1)
	if d.Spec.Replicas != nil {
		desired = *d.Spec.Replicas
	}

	selector, err := metav1.LabelSelectorAsSelector(d.Spec.Selector)
	if err != nil {
		return App{}, fmt.Errorf("sélecteur du deployment %s/%s : %w", d.Namespace, d.Name, err)
	}
	pods, err := w.pods.Pods(d.Namespace).List(selector)
	if err != nil {
		return App{}, fmt.Errorf("lecture du cache des pods : %w", err)
	}
	slices.SortFunc(pods, func(a, b *corev1.Pod) int {
		return cmp.Compare(a.Name, b.Name)
	})

	app := App{
		Kind:       "Deployment",
		Namespace:  d.Namespace,
		Name:       d.Name,
		Ready:      d.Status.ReadyReplicas,
		Desired:    desired,
		Pods:       make([]Pod, 0, len(pods)),
		CanRestart: true,
		CanScale:   true,
	}
	versions := make(map[string]bool)
	for _, p := range pods {
		app.Pods = append(app.Pods, toPod(p))
		versions[p.Labels["pod-template-hash"]] = true
	}

	switch {
	case desired == 0:
		app.State = "off"
	case len(versions) > 1:
		app.State = "rollout"
	case app.Ready >= desired:
		app.State = "ok"
	default:
		app.State = "warn"
	}
	return app, nil
}

func toPod(p *corev1.Pod) Pod {
	if p.DeletionTimestamp != nil {
		return Pod{Name: p.Name, Status: "Terminating", Kind: "term"}
	}
	for _, c := range p.Status.ContainerStatuses {
		if c.State.Waiting != nil && c.State.Waiting.Reason != "" {
			return Pod{Name: p.Name, Status: c.State.Waiting.Reason, Kind: "pending"}
		}
	}
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue {
			return Pod{Name: p.Name, Status: string(p.Status.Phase), Kind: "ready"}
		}
	}
	return Pod{Name: p.Name, Status: string(p.Status.Phase) + ", pas prêt", Kind: "pending"}
}
