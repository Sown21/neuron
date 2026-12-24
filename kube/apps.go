package kube

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	appslisters "k8s.io/client-go/listers/apps/v1"
	"k8s.io/client-go/tools/cache"
)

type App struct {
	Namespace string
	Name      string
	Ready     int32
	Desired   int32
}

type AppsWatcher struct {
	lister      appslisters.DeploymentLister
	mu          sync.Mutex
	subscribers map[chan struct{}]struct{}
}

func WatchApps(ctx context.Context, client *kubernetes.Clientset) (*AppsWatcher, error) {
	factory := informers.NewSharedInformerFactory(client, 0)
	deployments := factory.Apps().V1().Deployments()

	watcher := &AppsWatcher{
		lister:      deployments.Lister(),
		subscribers: make(map[chan struct{}]struct{}),
	}

	_, err := deployments.Informer().AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    func(obj any) { watcher.notify() },
		UpdateFunc: func(oldObj, newObj any) { watcher.notify() },
		DeleteFunc: func(obj any) { watcher.notify() },
	})
	if err != nil {
		return nil, fmt.Errorf("abonnement aux deployments : %w", err)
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

func (w *AppsWatcher) Apps() ([]App, error) {
	deployments, err := w.lister.List(labels.Everything())
	if err != nil {
		return nil, fmt.Errorf("lecture du cache des deployments : %w", err)
	}

	apps := make([]App, 0, len(deployments))
	for _, d := range deployments {
		apps = append(apps, toApp(d))
	}
	slices.SortFunc(apps, func(a, b App) int {
		return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
	})
	return apps, nil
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

func toApp(d *appsv1.Deployment) App {
	desired := int32(1)
	if d.Spec.Replicas != nil {
		desired = *d.Spec.Replicas
	}
	return App{
		Namespace: d.Namespace,
		Name:      d.Name,
		Ready:     d.Status.ReadyReplicas,
		Desired:   desired,
	}
}
