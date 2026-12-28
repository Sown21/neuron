package kube

import (
	"context"
	"fmt"
	"log"
	"math"
	"strconv"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsclient "k8s.io/metrics/pkg/client/clientset/versioned"
)

// usage est la consommation instantanée d'un pod, tous conteneurs confondus.
type usage struct {
	cpuMilli int64
	memBytes int64
}

func NewMetricsClient(config *rest.Config) (metricsclient.Interface, error) {
	return metricsclient.NewForConfig(config)
}

// WatchMetrics interroge metrics-server à intervalle régulier. metrics-server ne permet pas de
// « watch » : on relit donc la liste complète. S'il ne répond pas, les chiffres disparaissent
// de l'interface mais le reste continue de fonctionner.
func (w *AppsWatcher) WatchMetrics(ctx context.Context, client metricsclient.Interface, every time.Duration) {
	podsFailing, nodesFailing := false, false
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		pods, err := client.MetricsV1beta1().PodMetricses("").List(ctx, metav1.ListOptions{})
		if reportMetrics("pods", err, &podsFailing) {
			w.SetPodMetrics(pods.Items)
		} else {
			w.SetPodMetrics(nil)
		}
		nodes, err := client.MetricsV1beta1().NodeMetricses().List(ctx, metav1.ListOptions{})
		if reportMetrics("nœuds", err, &nodesFailing) {
			w.SetNodeMetrics(nodes.Items)
		} else {
			w.SetNodeMetrics(nil)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// reportMetrics journalise une seule fois le passage en panne puis le retour à la normale,
// pour ne pas écrire une ligne toutes les 15 s. Renvoie vrai si la lecture a réussi.
func reportMetrics(what string, err error, failing *bool) bool {
	switch {
	case err != nil && !*failing:
		log.Printf("métriques des %s indisponibles (metrics-server) : %v", what, err)
		*failing = true
	case err == nil && *failing:
		log.Printf("métriques des %s de nouveau disponibles", what)
		*failing = false
	}
	return err == nil
}

// SetPodMetrics remplace les consommations connues et prévient les pages ouvertes.
func (w *AppsWatcher) SetPodMetrics(items []metricsv1beta1.PodMetrics) {
	usages := make(map[string]usage, len(items))
	for _, item := range items {
		var u usage
		for _, c := range item.Containers {
			u.cpuMilli += c.Usage.Cpu().MilliValue()
			u.memBytes += c.Usage.Memory().Value()
		}
		usages[item.Namespace+"/"+item.Name] = u
	}
	w.metricsMu.Lock()
	w.podUsage = usages
	w.metricsMu.Unlock()
	w.notify()
}

// addUsage complète une app avec la consommation de ses pods. MemPercent est celui du pod le
// plus proche de sa limite mémoire : c'est lui qui risque d'être tué (OOMKilled), pas la moyenne.
func (w *AppsWatcher) addUsage(app *App) {
	w.metricsMu.RLock()
	defer w.metricsMu.RUnlock()

	var total usage
	known := false
	for i := range app.Pods {
		u, ok := w.podUsage[app.Namespace+"/"+app.Pods[i].Name]
		if !ok {
			continue
		}
		known = true
		total.cpuMilli += u.cpuMilli
		total.memBytes += u.memBytes
		app.Pods[i].Usage = formatUsage(u)

		limit, limited := w.podMemoryLimit(app.Namespace, app.Pods[i].Name)
		if limited && limit > 0 {
			percent := int(math.Floor(float64(u.memBytes) * 100 / float64(limit)))
			if !app.HasMemLimit || percent > app.MemPercent {
				app.HasMemLimit = true
				app.MemPercent = percent
			}
		}
	}
	if known {
		app.Usage = formatUsage(total)
	}
}

// podMemoryLimit additionne les limites mémoire des conteneurs ; un seul conteneur sans limite
// suffit pour que le pod n'ait pas de plafond.
func (w *AppsWatcher) podMemoryLimit(namespace, name string) (int64, bool) {
	pod, err := w.pods.Pods(namespace).Get(name)
	if err != nil || len(pod.Spec.Containers) == 0 {
		return 0, false
	}
	var limit int64
	for _, c := range pod.Spec.Containers {
		memory, ok := c.Resources.Limits["memory"]
		if !ok {
			return 0, false
		}
		limit += memory.Value()
	}
	return limit, true
}

func formatUsage(u usage) string {
	return "cpu " + formatCPU(u.cpuMilli) + " · mém. " + formatMemory(u.memBytes)
}

func formatCPU(milli int64) string {
	if milli < 1000 {
		return fmt.Sprintf("%dm", milli)
	}
	return strconv.FormatFloat(math.Round(float64(milli)/10)/100, 'f', -1, 64)
}

func formatMemory(bytes int64) string {
	mi := float64(bytes) / (1 << 20)
	if mi < 1024 {
		return fmt.Sprintf("%.0fMi", mi)
	}
	return strconv.FormatFloat(math.Round(mi/1024*10)/10, 'f', -1, 64) + "Gi"
}
