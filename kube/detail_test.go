package kube

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func detailedDeployment() *corev1.PodTemplateSpec {
	return &corev1.PodTemplateSpec{
		Spec: corev1.PodSpec{
			InitContainers: []corev1.Container{{Name: "migrate", Image: "app:1.0"}},
			Containers: []corev1.Container{{
				Name:  "app",
				Image: "ghcr.io/sown21/front:2.1",
				Ports: []corev1.ContainerPort{{Name: "http", ContainerPort: 8080}},
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("128Mi")},
					Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("256Mi")},
				},
				ReadinessProbe: &corev1.Probe{
					ProbeHandler:        corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/health", Port: intstr.FromString("http")}},
					InitialDelaySeconds: 3,
					PeriodSeconds:       10,
				},
				LivenessProbe: &corev1.Probe{
					ProbeHandler:  corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(8080)}},
					PeriodSeconds: 30,
				},
			}},
		},
	}
}

func TestDetailContainers(t *testing.T) {
	d := testDeployment("web", "front", 1, 1)
	d.Spec.Template = *detailedDeployment()
	w := newTestWatcher(t, d)

	detail, ok := w.Detail("Deployment", "web", "front", now)
	if !ok {
		t.Fatal("fiche introuvable")
	}

	if len(detail.Containers) != 2 {
		t.Fatalf("attendu le conteneur d'init puis le conteneur principal, obtenu %+v", detail.Containers)
	}
	initC, app := detail.Containers[0], detail.Containers[1]
	if !initC.Init || initC.Name != "migrate" {
		t.Errorf("conteneur d'init mal lu : %+v", initC)
	}
	if app.Image != "ghcr.io/sown21/front:2.1" || app.Requests != "cpu 100m · mém. 128Mi" || app.Limits != "mém. 256Mi" {
		t.Errorf("image ou ressources mal lues : %+v", app)
	}
	if len(app.Ports) != 1 || app.Ports[0] != "http 8080/TCP" {
		t.Errorf("ports = %v", app.Ports)
	}
	wantProbes := []string{
		"readiness : HTTP GET /health sur http, après 3 s, toutes les 10 s",
		"liveness : TCP sur 8080, toutes les 30 s",
	}
	if len(app.Probes) != 2 || app.Probes[0] != wantProbes[0] || app.Probes[1] != wantProbes[1] {
		t.Errorf("sondes = %q", app.Probes)
	}
}

func TestDetailNoResources(t *testing.T) {
	d := testDeployment("web", "front", 1, 1)
	d.Spec.Template.Spec.Containers = []corev1.Container{{Name: "app", Image: "nginx"}}
	w := newTestWatcher(t, d)

	detail, _ := w.Detail("Deployment", "web", "front", now)

	if detail.Containers[0].Requests != "" || detail.Containers[0].Limits != "" {
		t.Errorf("sans ressources, les champs restent vides : %+v", detail.Containers[0])
	}
}

func TestDetailPods(t *testing.T) {
	pod := testPod("web", "front-abc", map[string]string{"app": "front", "pod-template-hash": "1"}, true)
	pod.Spec.NodeName = "node-2"
	pod.Status.PodIP = "10.42.2.10"
	pod.CreationTimestamp = metav1.NewTime(now.Add(-3 * time.Hour))
	w := newTestWatcher(t, testDeployment("web", "front", 1, 1), pod)

	detail, _ := w.Detail("Deployment", "web", "front", now)

	if len(detail.PodDetails) != 1 {
		t.Fatalf("attendu 1 pod, obtenu %+v", detail.PodDetails)
	}
	p := detail.PodDetails[0]
	if p.Name != "front-abc" || p.Node != "node-2" || p.IP != "10.42.2.10" || p.Age != "3 h" || p.Kind != "ready" {
		t.Errorf("pod mal lu : %+v", p)
	}
}

func TestDetailWarningsOfTheApp(t *testing.T) {
	pod := testPod("web", "front-abc", map[string]string{"app": "front"}, false)
	w := newTestWatcher(t,
		testDeployment("web", "front", 1, 0),
		pod,
		testPod("web", "back-xyz", map[string]string{"app": "back"}, false),
		testEvent("web", "e1", "Pod", "front-abc", "BackOff", now.Add(-time.Minute)),
		testEvent("web", "e2", "ReplicaSet", "front-6d5f", "FailedCreate", now.Add(-2*time.Minute)),
		testEvent("web", "e3", "Deployment", "front", "ProgressDeadlineExceeded", now.Add(-3*time.Minute)),
		testEvent("web", "e4", "Pod", "back-xyz", "BackOff", now.Add(-time.Minute)),
	)

	detail, _ := w.Detail("Deployment", "web", "front", now)

	if len(detail.Warnings) != 3 {
		t.Fatalf("attendu les 3 avertissements du pod, du ReplicaSet et du Deployment, obtenu %+v", detail.Warnings)
	}
	for _, warning := range detail.Warnings {
		if warning.Object == "pod/back-xyz" {
			t.Errorf("l'avertissement d'une autre app ne doit pas apparaître : %+v", warning)
		}
	}
}

func TestDetailOperatorPods(t *testing.T) {
	pod := ownedPod("calinetic", "calinetic-db-1", "postgresql.cnpg.io/v1", "Cluster", "calinetic-db", corev1.PodRunning, true)
	pod.Spec.Containers = []corev1.Container{{Name: "postgres", Image: "ghcr.io/cloudnative-pg/postgresql:17"}}
	w := newTestWatcher(t, pod)

	detail, ok := w.Detail("Cluster", "calinetic", "calinetic-db", now)

	if !ok || len(detail.Containers) != 1 || detail.Containers[0].Image != "ghcr.io/cloudnative-pg/postgresql:17" {
		t.Errorf("sans template, les conteneurs viennent du premier pod : %+v", detail)
	}
}

func TestDetailUnknownApp(t *testing.T) {
	w := newTestWatcher(t)

	if _, ok := w.Detail("Deployment", "web", "nope", now); ok {
		t.Error("une app inconnue ne doit pas avoir de fiche")
	}
}
