package kube

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

const restartKey = "kubectl.kubernetes.io/restartedAt"

func TestRestartStatefulSet(t *testing.T) {
	client := fake.NewClientset(testStatefulSet("monitoring", "alertmanager", 1, 1, "v1", "v1"))

	err := Restart(context.Background(), client, "StatefulSet", "monitoring", "alertmanager")
	if err != nil {
		t.Fatal(err)
	}

	s, err := client.AppsV1().StatefulSets("monitoring").Get(context.Background(), "alertmanager", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Spec.Template.Annotations[restartKey] == "" {
		t.Error("l'annotation de redémarrage doit être posée sur le template du StatefulSet")
	}
}

func TestRestartDaemonSet(t *testing.T) {
	client := fake.NewClientset(testDaemonSet("kube-system", "cilium", 3, 3, 3))

	err := Restart(context.Background(), client, "DaemonSet", "kube-system", "cilium")
	if err != nil {
		t.Fatal(err)
	}

	d, err := client.AppsV1().DaemonSets("kube-system").Get(context.Background(), "cilium", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if d.Spec.Template.Annotations[restartKey] == "" {
		t.Error("l'annotation de redémarrage doit être posée sur le template du DaemonSet")
	}
}

func TestRestartDoesNotTouchSameNameDeployment(t *testing.T) {
	client := fake.NewClientset(
		testDeployment("db", "postgres", 1, 1),
		testStatefulSet("db", "postgres", 1, 1, "v1", "v1"),
	)

	err := Restart(context.Background(), client, "StatefulSet", "db", "postgres")
	if err != nil {
		t.Fatal(err)
	}

	d, err := client.AppsV1().Deployments("db").Get(context.Background(), "postgres", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if d.Spec.Template.Annotations[restartKey] != "" {
		t.Error("redémarrer le StatefulSet ne doit pas toucher au Deployment du même nom")
	}
}

func TestActionsRefuseOtherKinds(t *testing.T) {
	client := fake.NewClientset()

	if err := Restart(context.Background(), client, "Cluster", "calinetic", "calinetic-db"); err == nil {
		t.Error("le redémarrage d'un Cluster CNPG doit être refusé")
	}
	if err := Scale(context.Background(), client, "DaemonSet", "kube-system", "cilium", 2); err == nil {
		t.Error("le scale d'un DaemonSet doit être refusé")
	}
}

func TestNewKindsAreActionable(t *testing.T) {
	w := newTestWatcher(t,
		testStatefulSet("monitoring", "alertmanager", 1, 1, "v1", "v1"),
		testDaemonSet("kube-system", "cilium", 3, 3, 3),
	)

	sts := findApp(t, w, "StatefulSet", "monitoring", "alertmanager")
	if !sts.CanRestart || !sts.CanScale {
		t.Errorf("un StatefulSet doit pouvoir être redémarré et scalé : %+v", sts)
	}
	ds := findApp(t, w, "DaemonSet", "kube-system", "cilium")
	if !ds.CanRestart || ds.CanScale {
		t.Errorf("un DaemonSet se redémarre mais ne se scale pas : %+v", ds)
	}
}
