package kube

import (
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
)

type Container struct {
	Name     string
	Image    string
	Init     bool // conteneur d'initialisation, lancé avant les autres
	Requests string
	Limits   string
	Ports    []string
	Probes   []string
}

type PodDetail struct {
	Pod
	Namespace  string
	Node       string
	IP         string
	Age        string
	Containers string // noms des conteneurs, séparés par des virgules, pour le choix des logs
}

// AppDetail est la fiche d'une app : ce que la ligne de la liste résume, en entier.
type AppDetail struct {
	App
	Containers []Container
	PodDetails []PodDetail
	Warnings   []Warning
	Database   *Database // base CloudNativePG, si l'app en est une
	ArgoApps   []ArgoApp // applications Argo CD qui déploient dans ce namespace
	Volumes    []Volume  // volumes Longhorn des pods de l'app
	Cron       *CronInfo // planning et exécutions, pour un CronJob
}

// Detail construit la fiche d'une app à partir des caches, sans appel à l'API.
func (w *AppsWatcher) Detail(kind, namespace, name string, now time.Time) (AppDetail, bool) {
	app, ok := w.Find(kind, namespace, name)
	if !ok {
		return AppDetail{}, false
	}
	detail := AppDetail{App: app}

	// On repart des pods de l'app, qui portent déjà leur état et leur consommation.
	var pods []*corev1.Pod
	for _, p := range app.Pods {
		pod, err := w.pods.Pods(namespace).Get(p.Name)
		if err != nil {
			continue
		}
		pods = append(pods, pod)
		containers, _ := w.PodContainers(namespace, p.Name)
		detail.PodDetails = append(detail.PodDetails, PodDetail{
			Pod:        p,
			Namespace:  namespace,
			Node:       pod.Spec.NodeName,
			IP:         pod.Status.PodIP,
			Age:        age(now.Sub(pod.CreationTimestamp.Time)),
			Containers: strings.Join(containers, ","),
		})
	}

	if spec, found := w.podSpec(kind, namespace, name, pods); found {
		for _, c := range spec.InitContainers {
			detail.Containers = append(detail.Containers, toContainer(c, true))
		}
		for _, c := range spec.Containers {
			detail.Containers = append(detail.Containers, toContainer(c, false))
		}
	}

	warnings, err := w.Warnings(now)
	if err == nil {
		detail.Warnings = appWarnings(app, warnings)
	}
	w.addToolDetails(&detail, now)
	if kind == "CronJob" {
		detail.Cron = w.cronInfo(namespace, name, now)
	}
	return detail, true
}

// podSpec renvoie le modèle de pod du workload, ou à défaut la spec du premier pod
// (apps gérées par un opérateur, qui n'ont pas de template lisible ici).
func (w *AppsWatcher) podSpec(kind, namespace, name string, pods []*corev1.Pod) (corev1.PodSpec, bool) {
	switch kind {
	case "Deployment":
		if d, err := w.deployments.Deployments(namespace).Get(name); err == nil {
			return d.Spec.Template.Spec, true
		}
	case "StatefulSet":
		if s, err := w.statefulSets.StatefulSets(namespace).Get(name); err == nil {
			return s.Spec.Template.Spec, true
		}
	case "DaemonSet":
		if d, err := w.daemonSets.DaemonSets(namespace).Get(name); err == nil {
			return d.Spec.Template.Spec, true
		}
	case "CronJob":
		if c, err := w.cronJobs.CronJobs(namespace).Get(name); err == nil {
			return c.Spec.JobTemplate.Spec.Template.Spec, true
		}
	}
	if len(pods) > 0 {
		return pods[0].Spec, true
	}
	return corev1.PodSpec{}, false
}

// appWarnings garde les avertissements qui concernent l'app : ses pods, l'objet lui-même
// et, pour un Deployment, ses ReplicaSets (nommés « <deployment>-<hash> »).
func appWarnings(app App, warnings []Warning) []Warning {
	objects := map[string]bool{strings.ToLower(app.Kind) + "/" + app.Name: true}
	for _, p := range app.Pods {
		objects["pod/"+p.Name] = true
	}
	var result []Warning
	for _, warning := range warnings {
		if warning.Namespace != app.Namespace {
			continue
		}
		ownReplicaSet := app.Kind == "Deployment" && strings.HasPrefix(warning.Object, "replicaset/"+app.Name+"-")
		ownJob := app.Kind == "CronJob" && strings.HasPrefix(warning.Object, "job/"+app.Name+"-")
		if objects[warning.Object] || ownReplicaSet || ownJob {
			result = append(result, warning)
		}
	}
	return result
}

func toContainer(c corev1.Container, init bool) Container {
	container := Container{
		Name:     c.Name,
		Image:    c.Image,
		Init:     init,
		Requests: resources(c.Resources.Requests),
		Limits:   resources(c.Resources.Limits),
	}
	for _, p := range c.Ports {
		protocol := string(p.Protocol)
		if protocol == "" {
			protocol = "TCP"
		}
		port := fmt.Sprintf("%d/%s", p.ContainerPort, protocol)
		if p.Name != "" {
			port = p.Name + " " + port
		}
		container.Ports = append(container.Ports, port)
	}
	for _, probe := range []struct {
		label string
		probe *corev1.Probe
	}{{"startup", c.StartupProbe}, {"readiness", c.ReadinessProbe}, {"liveness", c.LivenessProbe}} {
		if probe.probe != nil {
			container.Probes = append(container.Probes, probe.label+" : "+describeProbe(probe.probe))
		}
	}
	return container
}

// resources affiche le CPU puis la mémoire, puis les autres ressources par ordre alphabétique.
func resources(list corev1.ResourceList) string {
	var parts []string
	if cpu, ok := list[corev1.ResourceCPU]; ok {
		parts = append(parts, "cpu "+cpu.String())
	}
	if memory, ok := list[corev1.ResourceMemory]; ok {
		parts = append(parts, "mém. "+memory.String())
	}
	var others []string
	for name, quantity := range list {
		if name != corev1.ResourceCPU && name != corev1.ResourceMemory {
			others = append(others, string(name)+" "+quantity.String())
		}
	}
	slices.Sort(others)
	return strings.Join(append(parts, others...), " · ")
}

func describeProbe(p *corev1.Probe) string {
	var how string
	switch {
	case p.HTTPGet != nil:
		path := p.HTTPGet.Path
		if path == "" {
			path = "/"
		}
		how = "HTTP GET " + path + " sur " + p.HTTPGet.Port.String()
	case p.TCPSocket != nil:
		how = "TCP sur " + p.TCPSocket.Port.String()
	case p.GRPC != nil:
		how = fmt.Sprintf("gRPC sur %d", p.GRPC.Port)
	case p.Exec != nil:
		how = "commande « " + strings.Join(p.Exec.Command, " ") + " »"
	default:
		how = "inconnue"
	}
	if p.InitialDelaySeconds > 0 {
		how += fmt.Sprintf(", après %d s", p.InitialDelaySeconds)
	}
	if p.PeriodSeconds > 0 {
		how += fmt.Sprintf(", toutes les %d s", p.PeriodSeconds)
	}
	return how
}
