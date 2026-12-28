package kube

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	appslisters "k8s.io/client-go/listers/apps/v1"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"
)

// newTestWatcher construit un AppsWatcher sur des caches remplis à la main, sans cluster.
func newTestWatcher(t *testing.T, objects ...any) *AppsWatcher {
	t.Helper()
	newIndexer := func() cache.Indexer {
		return cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	}
	deployments, pods := newIndexer(), newIndexer()
	for _, obj := range objects {
		var err error
		switch obj.(type) {
		case *appsv1.Deployment:
			err = deployments.Add(obj)
		case *corev1.Pod:
			err = pods.Add(obj)
		default:
			t.Fatalf("type non géré dans le test : %T", obj)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return &AppsWatcher{
		deployments: appslisters.NewDeploymentLister(deployments),
		pods:        corelisters.NewPodLister(pods),
		system:      map[string]bool{},
		subscribers: map[chan struct{}]struct{}{},
	}
}

func ptr[T any](v T) *T { return &v }

func testDeployment(namespace, name string, replicas, ready int32) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec: appsv1.DeploymentSpec{
			Replicas: ptr(replicas),
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
		},
		Status: appsv1.DeploymentStatus{ReadyReplicas: ready},
	}
}

func testPod(namespace, name string, labels map[string]string, ready bool) *corev1.Pod {
	status := corev1.ConditionFalse
	if ready {
		status = corev1.ConditionTrue
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Labels: labels},
		Status: corev1.PodStatus{
			Phase:      corev1.PodRunning,
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: status}},
		},
	}
}

func findApp(t *testing.T, w *AppsWatcher, kind, namespace, name string) App {
	t.Helper()
	app, ok := w.Find(kind, namespace, name)
	if !ok {
		t.Fatalf("app %s/%s/%s introuvable", kind, namespace, name)
	}
	return app
}

func TestDeploymentApp(t *testing.T) {
	w := newTestWatcher(t,
		testDeployment("web", "front", 1, 1),
		testPod("web", "front-abc", map[string]string{"app": "front", "pod-template-hash": "1"}, true),
	)

	app := findApp(t, w, "Deployment", "web", "front")

	if app.Key() != "Deployment/web/front" {
		t.Errorf("clé = %q, attendu Deployment/web/front", app.Key())
	}
	if !app.CanRestart || !app.CanScale {
		t.Errorf("un Deployment doit pouvoir être redémarré et scalé : %+v", app)
	}
	if app.State != "ok" || len(app.Pods) != 1 {
		t.Errorf("état = %q avec %d pods, attendu ok avec 1 pod", app.State, len(app.Pods))
	}
}

func TestFindUnknownKind(t *testing.T) {
	w := newTestWatcher(t, testDeployment("web", "front", 1, 1))

	_, ok := w.Find("StatefulSet", "web", "front")
	if ok {
		t.Error("un Deployment ne doit pas être trouvé sous le type StatefulSet")
	}
}
