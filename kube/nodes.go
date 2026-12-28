package kube

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

// Gauge compare deux choses différentes, à ne pas confondre :
//   - Used : ce que la machine consomme vraiment (metrics-server), rapporté à sa capacité totale ;
//   - Reserved : ce que les pods ont réservé (requests), rapporté à l'allouable, c'est-à-dire
//     ce qui reste aux pods une fois retirées les réservations du système et de kubelet.
//
// C'est Reserved qui décide si un nouveau pod peut encore être placé sur le nœud.
type Gauge struct {
	Label           string
	HasUsage        bool
	Used            string
	UsedPercent     int
	Reserved        string
	ReservedPercent int
}

func (g Gauge) UsedBar() int     { return min(g.UsedPercent, 100) }
func (g Gauge) ReservedBar() int { return min(g.ReservedPercent, 100) }

type Node struct {
	Name       string
	State      string // « ok » ou « warn », comme les apps
	StateLabel string
	Cordoned   bool     // plus aucun nouveau pod n'y est placé (kubectl cordon)
	Pressures  []string // « mémoire », « disque », « PID »
	Roles      string
	Kubelet    string
	OS         string
	Kernel     string
	Arch       string
	IP         string
	Age        string
	CPU        Gauge
	Memory     Gauge
	// Réservations mémoire à revoir (pods avec des métriques) : les plus gros écarts d'abord.
	OverReserved  []Reservation // réservent bien plus qu'ils n'utilisent
	UnderReserved []Reservation // utilisent plus qu'ils ne réservent
	Reclaimable   string        // mémoire réservée en trop sur ce nœud, tous pods confondus
	Pods          string
	PodsCount     int
	PodsMax       int64
}

func (n Node) PodsBar() int {
	if n.PodsMax == 0 {
		return 0
	}
	return min(int(int64(n.PodsCount)*100/n.PodsMax), 100)
}

// Reservation est un pod dont la réservation mémoire s'écarte beaucoup de sa consommation.
type Reservation struct {
	Namespace string
	Pod       string
	Detail    string // « réservé 1Gi · utilisé 200Mi »
	Gap       string // « 824Mi de trop » ou « 309Mi au-delà »
	gap       int64
}

// Un écart sous ce seuil n'aide ni à libérer un nœud ni à éviter une expulsion : c'est du bruit.
const reservationMinGap = 64 << 20

// maxReservations limite chaque liste aux cas qui comptent le plus.
const maxReservations = 5

var pressureLabels = map[corev1.NodeConditionType]string{
	corev1.NodeMemoryPressure: "mémoire",
	corev1.NodeDiskPressure:   "disque",
	corev1.NodePIDPressure:    "PID",
}

// SetNodeMetrics remplace la consommation connue des nœuds.
func (w *AppsWatcher) SetNodeMetrics(items []metricsv1beta1.NodeMetrics) {
	usages := make(map[string]usage, len(items))
	for _, item := range items {
		usages[item.Name] = usage{cpuMilli: item.Usage.Cpu().MilliValue(), memBytes: item.Usage.Memory().Value()}
	}
	w.metricsMu.Lock()
	w.nodeUsage = usages
	w.metricsMu.Unlock()
	w.notify()
}

// Nodes décrit chaque nœud du cluster, triés par nom.
func (w *AppsWatcher) Nodes(now time.Time) ([]Node, error) {
	nodes, err := w.nodes.List(labels.Everything())
	if err != nil {
		return nil, fmt.Errorf("lecture du cache des nœuds : %w", err)
	}
	pods, err := w.pods.List(labels.Everything())
	if err != nil {
		return nil, fmt.Errorf("lecture du cache des pods : %w", err)
	}

	type load struct {
		requests usage
		pods     int
		active   []*corev1.Pod
	}
	loads := make(map[string]load)
	for _, p := range pods {
		if p.Spec.NodeName == "" || p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed {
			continue
		}
		l := loads[p.Spec.NodeName]
		r := podRequests(p)
		l.requests.cpuMilli += r.cpuMilli
		l.requests.memBytes += r.memBytes
		l.pods++
		l.active = append(l.active, p)
		loads[p.Spec.NodeName] = l
	}

	w.metricsMu.RLock()
	defer w.metricsMu.RUnlock()

	result := make([]Node, 0, len(nodes))
	for _, n := range nodes {
		node := Node{
			Name:     n.Name,
			Cordoned: n.Spec.Unschedulable,
			Roles:    nodeRoles(n.Labels),
			Kubelet:  n.Status.NodeInfo.KubeletVersion,
			OS:       n.Status.NodeInfo.OSImage,
			Kernel:   n.Status.NodeInfo.KernelVersion,
			Arch:     n.Status.NodeInfo.Architecture,
			Age:      age(now.Sub(n.CreationTimestamp.Time)),
		}
		node.State, node.StateLabel = nodeState(n)
		for _, c := range n.Status.Conditions {
			if label, ok := pressureLabels[c.Type]; ok && c.Status == corev1.ConditionTrue {
				node.Pressures = append(node.Pressures, label)
			}
		}
		slices.Sort(node.Pressures)
		for _, a := range n.Status.Addresses {
			if a.Type == corev1.NodeInternalIP {
				node.IP = a.Address
				break
			}
		}

		capacityCPU, capacityMem := n.Status.Capacity.Cpu().MilliValue(), n.Status.Capacity.Memory().Value()
		allocCPU, allocMem := n.Status.Allocatable.Cpu().MilliValue(), n.Status.Allocatable.Memory().Value()
		l := loads[n.Name]
		node.CPU = Gauge{
			Label:           "CPU",
			Reserved:        formatCPU(l.requests.cpuMilli) + " / " + formatCPU(allocCPU),
			ReservedPercent: percent(l.requests.cpuMilli, allocCPU),
		}
		node.Memory = Gauge{
			Label:           "mémoire",
			Reserved:        formatMemory(l.requests.memBytes) + " / " + formatMemory(allocMem),
			ReservedPercent: percent(l.requests.memBytes, allocMem),
		}
		if u, ok := w.nodeUsage[n.Name]; ok {
			node.CPU.HasUsage, node.CPU.Used, node.CPU.UsedPercent = true, formatCPU(u.cpuMilli)+" / "+formatCPU(capacityCPU), percent(u.cpuMilli, capacityCPU)
			node.Memory.HasUsage, node.Memory.Used, node.Memory.UsedPercent = true, formatMemory(u.memBytes)+" / "+formatMemory(capacityMem), percent(u.memBytes, capacityMem)
		}
		w.reviewReservations(&node, l.active)
		node.PodsCount, node.PodsMax = l.pods, n.Status.Allocatable.Pods().Value()
		node.Pods = fmt.Sprintf("%d / %d", node.PodsCount, node.PodsMax)
		result = append(result, node)
	}
	slices.SortFunc(result, func(a, b Node) int { return cmp.Compare(a.Name, b.Name) })
	return result, nil
}

// reviewReservations compare, pour chaque pod du nœud, sa mémoire réservée à sa consommation.
// À appeler avec metricsMu déjà verrouillé en lecture.
func (w *AppsWatcher) reviewReservations(node *Node, pods []*corev1.Pod) {
	var reclaimable int64
	for _, p := range pods {
		used, ok := w.podUsage[p.Namespace+"/"+p.Name]
		if !ok {
			continue
		}
		reserved := podRequests(p).memBytes
		r := Reservation{
			Namespace: p.Namespace,
			Pod:       p.Name,
			Detail:    "réservé " + formatMemory(reserved) + " · utilisé " + formatMemory(used.memBytes),
		}
		if reserved == 0 {
			r.Detail = "aucune réservation · utilisé " + formatMemory(used.memBytes)
		}
		switch {
		case reserved >= 2*used.memBytes && reserved-used.memBytes >= reservationMinGap:
			r.gap = reserved - used.memBytes
			r.Gap = formatMemory(r.gap) + " de trop"
			reclaimable += r.gap
			node.OverReserved = append(node.OverReserved, r)
		case used.memBytes-reserved >= reservationMinGap:
			r.gap = used.memBytes - reserved
			r.Gap = formatMemory(r.gap) + " au-delà"
			node.UnderReserved = append(node.UnderReserved, r)
		}
	}
	byGap := func(a, b Reservation) int { return cmp.Compare(b.gap, a.gap) }
	slices.SortFunc(node.OverReserved, byGap)
	slices.SortFunc(node.UnderReserved, byGap)
	node.OverReserved = node.OverReserved[:min(len(node.OverReserved), maxReservations)]
	node.UnderReserved = node.UnderReserved[:min(len(node.UnderReserved), maxReservations)]
	if reclaimable > 0 {
		node.Reclaimable = formatMemory(reclaimable)
	}
}

func nodeState(n *corev1.Node) (string, string) {
	for _, c := range n.Status.Conditions {
		if c.Type != corev1.NodeReady {
			continue
		}
		switch c.Status {
		case corev1.ConditionTrue:
			return "ok", "prêt"
		case corev1.ConditionFalse:
			return "warn", "pas prêt"
		}
	}
	return "warn", "injoignable"
}

func nodeRoles(nodeLabels map[string]string) string {
	var roles []string
	for key := range nodeLabels {
		if role, ok := strings.CutPrefix(key, "node-role.kubernetes.io/"); ok && role != "" {
			roles = append(roles, role)
		}
	}
	if len(roles) == 0 {
		return "worker"
	}
	slices.Sort(roles)
	return strings.Join(roles, ", ")
}

// podRequests suit la règle du scheduler : les conteneurs d'init tournent un par un avant les
// autres, donc un pod réserve le plus grand de « somme des conteneurs » et « plus gros init ».
func podRequests(p *corev1.Pod) usage {
	var sum, maxInit usage
	for _, c := range p.Spec.Containers {
		sum.cpuMilli += c.Resources.Requests.Cpu().MilliValue()
		sum.memBytes += c.Resources.Requests.Memory().Value()
	}
	for _, c := range p.Spec.InitContainers {
		maxInit.cpuMilli = max(maxInit.cpuMilli, c.Resources.Requests.Cpu().MilliValue())
		maxInit.memBytes = max(maxInit.memBytes, c.Resources.Requests.Memory().Value())
	}
	return usage{cpuMilli: max(sum.cpuMilli, maxInit.cpuMilli), memBytes: max(sum.memBytes, maxInit.memBytes)}
}

func percent(part, total int64) int {
	if total <= 0 {
		return 0
	}
	return int(math.Floor(float64(part) * 100 / float64(total)))
}
