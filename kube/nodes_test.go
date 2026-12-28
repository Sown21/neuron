package kube

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

func testNode(name string) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:              name,
			CreationTimestamp: metav1.NewTime(now.Add(-74 * 24 * time.Hour)),
			Labels: map[string]string{
				"node-role.kubernetes.io/control-plane": "true",
				"node-role.kubernetes.io/etcd":          "true",
			},
		},
		Status: corev1.NodeStatus{
			Capacity: corev1.ResourceList{
				corev1.ResourceCPU: resource.MustParse("12"), corev1.ResourceMemory: resource.MustParse("8Gi"), corev1.ResourcePods: resource.MustParse("110"),
			},
			Allocatable: corev1.ResourceList{
				corev1.ResourceCPU: resource.MustParse("11"), corev1.ResourceMemory: resource.MustParse("4Gi"), corev1.ResourcePods: resource.MustParse("110"),
			},
			Conditions: []corev1.NodeCondition{
				{Type: corev1.NodeReady, Status: corev1.ConditionTrue},
				{Type: corev1.NodeMemoryPressure, Status: corev1.ConditionFalse},
			},
			NodeInfo:  corev1.NodeSystemInfo{KubeletVersion: "v1.37.4+k3s1", OSImage: "Debian GNU/Linux 13 (trixie)", KernelVersion: "6.12.121", Architecture: "amd64"},
			Addresses: []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: "192.168.2.201"}},
		},
	}
}

func podOnNode(namespace, name, node, cpu, memory string, phase corev1.PodPhase) *corev1.Pod {
	p := testPod(namespace, name, nil, true)
	p.Status.Phase = phase
	p.Spec.NodeName = node
	p.Spec.Containers = []corev1.Container{{Name: "app", Resources: corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(memory)},
	}}}
	return p
}

func nodeMetrics(name, cpu, memory string) metricsv1beta1.NodeMetrics {
	return metricsv1beta1.NodeMetrics{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Usage:      corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(memory)},
	}
}

func TestNodesInfo(t *testing.T) {
	w := newTestWatcher(t, testNode("mini01"))

	nodes, err := w.Nodes(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 {
		t.Fatalf("attendu 1 nœud, obtenu %d", len(nodes))
	}
	n := nodes[0]
	if n.Name != "mini01" || n.State != "ok" || n.Roles != "control-plane, etcd" || n.Age != "74 j" {
		t.Errorf("nœud mal lu : %+v", n)
	}
	if n.Kubelet != "v1.37.4+k3s1" || n.IP != "192.168.2.201" || n.OS != "Debian GNU/Linux 13 (trixie)" {
		t.Errorf("infos système mal lues : %+v", n)
	}
	if len(n.Pressures) != 0 {
		t.Errorf("aucune pression attendue : %v", n.Pressures)
	}
}

func TestNodeRequestsAndPods(t *testing.T) {
	w := newTestWatcher(t,
		testNode("mini01"),
		podOnNode("web", "a", "mini01", "500m", "1Gi", corev1.PodRunning),
		podOnNode("web", "b", "mini01", "1", "1Gi", corev1.PodRunning),
		podOnNode("web", "done", "mini01", "4", "2Gi", corev1.PodSucceeded),
		podOnNode("web", "ailleurs", "mini02", "4", "2Gi", corev1.PodRunning),
	)

	nodes, _ := w.Nodes(now)
	n := nodes[0]

	if n.CPU.Reserved != "1.5 / 11" || n.CPU.ReservedPercent != 13 {
		t.Errorf("CPU réservé = %q (%d %%), attendu les requests des pods actifs du nœud", n.CPU.Reserved, n.CPU.ReservedPercent)
	}
	if n.Memory.Reserved != "2Gi / 4Gi" || n.Memory.ReservedPercent != 50 {
		t.Errorf("mémoire réservée = %q (%d %%)", n.Memory.Reserved, n.Memory.ReservedPercent)
	}
	if n.Pods != "2 / 110" {
		t.Errorf("pods = %q, attendu les pods actifs du nœud sur son maximum", n.Pods)
	}
}

func TestNodeUsageAgainstCapacity(t *testing.T) {
	w := newTestWatcher(t, testNode("mini01"))
	w.SetNodeMetrics([]metricsv1beta1.NodeMetrics{nodeMetrics("mini01", "341m", "5Gi")})

	nodes, _ := w.Nodes(now)
	n := nodes[0]

	// La mémoire utilisée par la machine se compare à sa capacité (8Gi), pas à l'allouable (4Gi) :
	// sinon on afficherait plus de 100 % alors que la machine a encore de la marge.
	if !n.Memory.HasUsage || n.Memory.Used != "5Gi / 8Gi" || n.Memory.UsedPercent != 62 {
		t.Errorf("mémoire utilisée = %q (%d %%)", n.Memory.Used, n.Memory.UsedPercent)
	}
	if n.CPU.Used != "341m / 12" || n.CPU.UsedPercent != 2 {
		t.Errorf("CPU utilisé = %q (%d %%)", n.CPU.Used, n.CPU.UsedPercent)
	}
}

func TestNodeNotReadyCordonedAndPressure(t *testing.T) {
	node := testNode("mini02")
	node.Spec.Unschedulable = true
	node.Status.Conditions = []corev1.NodeCondition{
		{Type: corev1.NodeReady, Status: corev1.ConditionFalse},
		{Type: corev1.NodeDiskPressure, Status: corev1.ConditionTrue},
	}
	w := newTestWatcher(t, node)

	nodes, _ := w.Nodes(now)
	n := nodes[0]

	if n.State != "warn" || n.StateLabel != "pas prêt" || !n.Cordoned {
		t.Errorf("nœud pas prêt et cordonné mal signalé : %+v", n)
	}
	if len(n.Pressures) != 1 || n.Pressures[0] != "disque" {
		t.Errorf("pressions = %v, attendu disque", n.Pressures)
	}
}
