package kube

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestPodContainers(t *testing.T) {
	p := testPod("web", "front-abc", nil, true)
	p.Spec.InitContainers = []corev1.Container{{Name: "migrate"}}
	p.Spec.Containers = []corev1.Container{{Name: "app"}, {Name: "sidecar"}}
	w := newTestWatcher(t, p)

	containers, ok := w.PodContainers("web", "front-abc")
	if !ok || strings.Join(containers, ",") != "app,sidecar,migrate" {
		t.Errorf("conteneurs = %v (%v), attendu les principaux puis ceux d'init", containers, ok)
	}
	if _, ok := w.PodContainers("web", "inconnu"); ok {
		t.Error("un pod absent du cache ne doit pas être accepté")
	}
}

func TestReadLogLinesBatches(t *testing.T) {
	var batches [][]string
	stream := io.NopCloser(strings.NewReader("ligne 1\nligne 2\r\nligne 3"))

	err := readLogLines(context.Background(), stream, time.Hour, 2, func(lines []string) error {
		batches = append(batches, append([]string(nil), lines...))
		return nil
	})

	if err != nil {
		t.Fatal(err)
	}
	if len(batches) != 2 || strings.Join(batches[0], "|") != "ligne 1|ligne 2" || strings.Join(batches[1], "|") != "ligne 3" {
		t.Errorf("paquets = %q, attendu 2 lignes puis la dernière, sans \\r", batches)
	}
}

func TestReadLogLinesLongLine(t *testing.T) {
	var got []string
	long := strings.Repeat("x", 300*1024)
	stream := io.NopCloser(strings.NewReader(long + "\nfin"))

	err := readLogLines(context.Background(), stream, time.Hour, 100, func(lines []string) error {
		got = append(got, lines...)
		return nil
	})

	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[0]) != maxLogLine || got[1] != "fin" {
		t.Errorf("une ligne trop longue doit être tronquée sans couper le flux : %d lignes", len(got))
	}
}

func TestStreamLogsWithFakeClient(t *testing.T) {
	// Le client factice de client-go renvoie toujours « fake logs » comme contenu.
	client := fake.NewClientset(testPod("web", "front-abc", nil, true))
	var got []string

	err := StreamLogs(context.Background(), client, "web", "front-abc", "app", true, func(lines []string) error {
		got = append(got, lines...)
		return nil
	})

	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "fake logs" {
		t.Errorf("lignes = %q", got)
	}
}
