package kube

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	appslisters "k8s.io/client-go/listers/apps/v1"
	batchlisters "k8s.io/client-go/listers/batch/v1"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"
)

// newTestWatcher construit un AppsWatcher sur des caches remplis à la main, sans cluster.
func newTestWatcher(t *testing.T, objects ...any) *AppsWatcher {
	t.Helper()
	integrations := newTestIntegrations()
	newIndexer := func() cache.Indexer {
		return cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	}
	deployments, statefulSets, daemonSets, pods, events, nodes := newIndexer(), newIndexer(), newIndexer(), newIndexer(), newIndexer(), newIndexer()
	cronJobs, jobs := newIndexer(), newIndexer()
	for _, obj := range objects {
		var err error
		switch obj.(type) {
		case *appsv1.Deployment:
			err = deployments.Add(obj)
		case *appsv1.StatefulSet:
			err = statefulSets.Add(obj)
		case *appsv1.DaemonSet:
			err = daemonSets.Add(obj)
		case *corev1.Pod:
			err = pods.Add(obj)
		case *corev1.Event:
			err = events.Add(obj)
		case *corev1.Node:
			err = nodes.Add(obj)
		case *batchv1.CronJob:
			err = cronJobs.Add(obj)
		case *batchv1.Job:
			err = jobs.Add(obj)
		case *unstructured.Unstructured:
			err = integrations.add(obj.(*unstructured.Unstructured))
		default:
			t.Fatalf("type non géré dans le test : %T", obj)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return &AppsWatcher{
		deployments:  appslisters.NewDeploymentLister(deployments),
		statefulSets: appslisters.NewStatefulSetLister(statefulSets),
		daemonSets:   appslisters.NewDaemonSetLister(daemonSets),
		pods:         corelisters.NewPodLister(pods),
		events:       corelisters.NewEventLister(events),
		nodes:        corelisters.NewNodeLister(nodes),
		cronJobs:     batchlisters.NewCronJobLister(cronJobs),
		jobs:         batchlisters.NewJobLister(jobs),
		tools:        integrations.tools,
		system:       map[string]bool{},
		subscribers:  map[chan struct{}]struct{}{},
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

func testStatefulSet(namespace, name string, replicas, ready int32, current, update string) *appsv1.StatefulSet {
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec: appsv1.StatefulSetSpec{
			Replicas: ptr(replicas),
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
		},
		Status: appsv1.StatefulSetStatus{ReadyReplicas: ready, CurrentRevision: current, UpdateRevision: update},
	}
}

func testDaemonSet(namespace, name string, desired, ready, updated int32) *appsv1.DaemonSet {
	return &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
		},
		Status: appsv1.DaemonSetStatus{DesiredNumberScheduled: desired, NumberReady: ready, UpdatedNumberScheduled: updated},
	}
}

func TestStatefulSetApp(t *testing.T) {
	w := newTestWatcher(t,
		testStatefulSet("monitoring", "alertmanager", 1, 1, "v1", "v1"),
		testPod("monitoring", "alertmanager-0", map[string]string{"app": "alertmanager"}, true),
	)

	app := findApp(t, w, "StatefulSet", "monitoring", "alertmanager")

	if app.State != "ok" || app.Desired != 1 || len(app.Pods) != 1 {
		t.Errorf("état = %q, desired = %d, %d pods ; attendu ok, 1, 1", app.State, app.Desired, len(app.Pods))
	}
}

func TestStatefulSetRollout(t *testing.T) {
	w := newTestWatcher(t, testStatefulSet("monitoring", "alertmanager", 1, 1, "v1", "v2"))

	app := findApp(t, w, "StatefulSet", "monitoring", "alertmanager")

	if app.State != "rollout" {
		t.Errorf("état = %q, attendu rollout quand currentRevision != updateRevision", app.State)
	}
}

func TestDaemonSetApp(t *testing.T) {
	w := newTestWatcher(t,
		testDaemonSet("kube-system", "cilium", 3, 2, 3),
		testPod("kube-system", "cilium-a", map[string]string{"app": "cilium"}, true),
		testPod("kube-system", "cilium-b", map[string]string{"app": "cilium"}, true),
		testPod("kube-system", "cilium-c", map[string]string{"app": "cilium"}, false),
	)

	app := findApp(t, w, "DaemonSet", "kube-system", "cilium")

	if app.State != "warn" || app.Desired != 3 || app.Ready != 2 {
		t.Errorf("état = %q, %d/%d ; attendu warn, 2/3", app.State, app.Ready, app.Desired)
	}
}

func TestDaemonSetRollout(t *testing.T) {
	w := newTestWatcher(t, testDaemonSet("kube-system", "cilium", 3, 3, 1))

	app := findApp(t, w, "DaemonSet", "kube-system", "cilium")

	if app.State != "rollout" {
		t.Errorf("état = %q, attendu rollout quand tous les pods ne sont pas à jour", app.State)
	}
}

func TestSameNameDifferentKinds(t *testing.T) {
	w := newTestWatcher(t,
		testDeployment("db", "postgres", 1, 1),
		testStatefulSet("db", "postgres", 1, 1, "v1", "v1"),
	)

	groups, err := w.Groups()
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].Apps) != 2 {
		t.Fatalf("attendu 1 namespace avec 2 apps, obtenu %+v", groups)
	}
}

func ownedPod(namespace, name, apiVersion, kind, owner string, phase corev1.PodPhase, ready bool) *corev1.Pod {
	p := testPod(namespace, name, nil, ready)
	p.Status.Phase = phase
	p.OwnerReferences = []metav1.OwnerReference{{APIVersion: apiVersion, Kind: kind, Name: owner, Controller: ptr(true)}}
	return p
}

func TestCNPGClusterPods(t *testing.T) {
	w := newTestWatcher(t,
		ownedPod("calinetic", "calinetic-db-1", "postgresql.cnpg.io/v1", "Cluster", "calinetic-db", corev1.PodRunning, true),
		ownedPod("calinetic", "calinetic-db-2", "postgresql.cnpg.io/v1", "Cluster", "calinetic-db", corev1.PodRunning, true),
	)

	app := findApp(t, w, "Cluster", "calinetic", "calinetic-db")

	if len(app.Pods) != 2 || app.Desired != 2 || app.Ready != 2 || app.State != "ok" {
		t.Errorf("attendu 2 pods prêts et l'état ok, obtenu %+v", app)
	}
	if app.CanRestart || app.CanScale {
		t.Errorf("une base CNPG doit rester en lecture seule : %+v", app)
	}
	if app.KindLabel() != "postgres" {
		t.Errorf("libellé = %q, attendu postgres", app.KindLabel())
	}
}

func TestJobPodsIgnoreSucceeded(t *testing.T) {
	w := newTestWatcher(t,
		ownedPod("backup", "backup-1-a", "batch/v1", "Job", "backup-1", corev1.PodSucceeded, false),
		ownedPod("backup", "backup-2-a", "batch/v1", "Job", "backup-2", corev1.PodRunning, true),
	)

	if _, ok := w.Find("Job", "backup", "backup-1"); ok {
		t.Error("un Job terminé avec succès ne doit pas apparaître")
	}
	app := findApp(t, w, "Job", "backup", "backup-2")
	if app.State != "ok" || len(app.Pods) != 1 {
		t.Errorf("attendu un Job en cours à l'état ok, obtenu %+v", app)
	}
}

func TestPodOfWorkloadNotDuplicated(t *testing.T) {
	pod := ownedPod("web", "front-abc", "apps/v1", "ReplicaSet", "front-6d5f", corev1.PodRunning, true)
	pod.Labels = map[string]string{"app": "front", "pod-template-hash": "6d5f"}
	w := newTestWatcher(t, testDeployment("web", "front", 1, 1), pod)

	groups, err := w.Groups()
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].Apps) != 1 {
		t.Fatalf("le pod du Deployment ne doit pas réapparaître via son ReplicaSet : %+v", groups)
	}
}

func TestPodWithoutOwner(t *testing.T) {
	w := newTestWatcher(t, testPod("debug", "busybox", nil, true))

	app := findApp(t, w, "Pod", "debug", "busybox")
	if len(app.Pods) != 1 || app.CanRestart || app.CanScale {
		t.Errorf("un pod seul doit apparaître en lecture seule, obtenu %+v", app)
	}
}

func TestSablierAppAsleep(t *testing.T) {
	d := testDeployment("tools", "stirling-pdf", 0, 0)
	d.Labels = map[string]string{"sablier.enable": "true"}
	w := newTestWatcher(t, d, testDeployment("tools", "old-app", 0, 0))

	asleep := findApp(t, w, "Deployment", "tools", "stirling-pdf")
	if asleep.State != "sleep" || asleep.StateLabel() != "en veille" {
		t.Errorf("une app Sablier à 0 pod doit être en veille, obtenu %q (%q)", asleep.State, asleep.StateLabel())
	}
	stopped := findApp(t, w, "Deployment", "tools", "old-app")
	if stopped.State != "off" {
		t.Errorf("une app sans Sablier à 0 pod reste arrêtée, obtenu %q", stopped.State)
	}
}

func TestSablierAppAwake(t *testing.T) {
	d := testDeployment("tools", "stirling-pdf", 1, 1)
	d.Labels = map[string]string{"sablier.enable": "true"}
	w := newTestWatcher(t, d)

	app := findApp(t, w, "Deployment", "tools", "stirling-pdf")
	if app.State != "ok" {
		t.Errorf("une app Sablier réveillée est ok, obtenu %q", app.State)
	}
}

func TestPodRestartsAndLastExit(t *testing.T) {
	p := testPod("web", "front-abc", nil, true)
	p.Status.ContainerStatuses = []corev1.ContainerStatus{
		{Name: "app", RestartCount: 3, LastTerminationState: corev1.ContainerState{
			Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137},
		}},
		{Name: "sidecar", RestartCount: 1},
	}

	pod := toPod(p)

	if pod.Restarts != 4 {
		t.Errorf("restarts = %d, attendu 4 (somme des conteneurs)", pod.Restarts)
	}
	if pod.LastExit != "OOMKilled (code 137)" {
		t.Errorf("dernier arrêt = %q, attendu « OOMKilled (code 137) »", pod.LastExit)
	}
	if pod.Detail() != "4 redémarrages, dernier arrêt : OOMKilled (code 137)" {
		t.Errorf("détail = %q", pod.Detail())
	}
}

func TestPodWithoutRestarts(t *testing.T) {
	pod := toPod(testPod("web", "front-abc", nil, true))

	if pod.Restarts != 0 || pod.LastExit != "" || pod.Detail() != "" {
		t.Errorf("un pod sans redémarrage n'a pas de détail, obtenu %+v", pod)
	}
}
