package kube

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

func podMetrics(namespace, name, cpu, memory string) metricsv1beta1.PodMetrics {
	return metricsv1beta1.PodMetrics{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Containers: []metricsv1beta1.ContainerMetrics{{
			Name:  "app",
			Usage: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(memory)},
		}},
	}
}

func limitedPod(namespace, name, app, memoryLimit string) *corev1.Pod {
	p := testPod(namespace, name, map[string]string{"app": app}, true)
	c := corev1.Container{Name: "app"}
	if memoryLimit != "" {
		c.Resources.Limits = corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(memoryLimit)}
	}
	p.Spec.Containers = []corev1.Container{c}
	return p
}

func TestAppUsage(t *testing.T) {
	w := newTestWatcher(t,
		testDeployment("web", "front", 2, 2),
		limitedPod("web", "front-a", "front", "256Mi"),
		limitedPod("web", "front-b", "front", "256Mi"),
	)
	w.SetPodMetrics([]metricsv1beta1.PodMetrics{
		podMetrics("web", "front-a", "10m", "64Mi"),
		podMetrics("web", "front-b", "5m", "224Mi"),
	})

	app := findApp(t, w, "Deployment", "web", "front")

	if app.Usage != "cpu 15m · mém. 288Mi" {
		t.Errorf("consommation = %q, attendu la somme des pods", app.Usage)
	}
	if !app.HasMemLimit || app.MemPercent != 87 {
		t.Errorf("le pod le plus chargé utilise 224Mi/256Mi = 87 %%, obtenu %v %d", app.HasMemLimit, app.MemPercent)
	}
	if app.Pods[1].Usage != "cpu 5m · mém. 224Mi" {
		t.Errorf("consommation du pod = %q", app.Pods[1].Usage)
	}
}

func TestAppUsageWithoutLimit(t *testing.T) {
	w := newTestWatcher(t, testDeployment("web", "front", 1, 1), limitedPod("web", "front-a", "front", ""))
	w.SetPodMetrics([]metricsv1beta1.PodMetrics{podMetrics("web", "front-a", "1500m", "1536Mi")})

	app := findApp(t, w, "Deployment", "web", "front")

	if app.Usage != "cpu 1.5 · mém. 1.5Gi" {
		t.Errorf("consommation = %q", app.Usage)
	}
	if app.HasMemLimit {
		t.Errorf("sans limite mémoire, pas de pourcentage : %+v", app)
	}
}

func TestAppUsageWithoutMetrics(t *testing.T) {
	w := newTestWatcher(t, testDeployment("web", "front", 1, 1), limitedPod("web", "front-a", "front", "256Mi"))

	app := findApp(t, w, "Deployment", "web", "front")

	if app.Usage != "" || app.HasMemLimit {
		t.Errorf("sans métriques (metrics-server absent), rien n'est affiché : %+v", app)
	}
}

func TestDetailPodUsage(t *testing.T) {
	w := newTestWatcher(t, testDeployment("web", "front", 1, 1), limitedPod("web", "front-a", "front", "256Mi"))
	w.SetPodMetrics([]metricsv1beta1.PodMetrics{podMetrics("web", "front-a", "10m", "64Mi")})

	detail, _ := w.Detail("Deployment", "web", "front", now)

	if len(detail.PodDetails) != 1 || detail.PodDetails[0].Usage != "cpu 10m · mém. 64Mi" {
		t.Errorf("la fiche doit montrer la consommation de chaque pod : %+v", detail.PodDetails)
	}
}
