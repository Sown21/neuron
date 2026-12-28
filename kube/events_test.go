package kube

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var now = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

func testEvent(namespace, name, kind, object, reason string, lastSeen time.Time) *corev1.Event {
	return &corev1.Event{
		ObjectMeta:     metav1.ObjectMeta{Namespace: namespace, Name: name},
		Type:           corev1.EventTypeWarning,
		InvolvedObject: corev1.ObjectReference{Kind: kind, Name: object, Namespace: namespace},
		Reason:         reason,
		Message:        reason + " sur " + object,
		Count:          2,
		LastTimestamp:  metav1.NewTime(lastSeen),
	}
}

func TestWarningsRecentFirst(t *testing.T) {
	normal := testEvent("web", "e3", "Pod", "front-abc", "Pulled", now.Add(-time.Minute))
	normal.Type = corev1.EventTypeNormal
	w := newTestWatcher(t,
		testEvent("web", "e1", "Pod", "front-abc", "BackOff", now.Add(-10*time.Minute)),
		testEvent("monitoring", "e2", "Pod", "alertmanager-0", "Unhealthy", now.Add(-2*time.Minute)),
		normal,
		testEvent("web", "e4", "Pod", "front-old", "BackOff", now.Add(-2*time.Hour)),
		testPod("web", "front-abc", nil, false),
		testPod("web", "front-old", nil, false),
		testPod("monitoring", "alertmanager-0", nil, false),
	)

	warnings, err := w.Warnings(now)
	if err != nil {
		t.Fatal(err)
	}

	if len(warnings) != 2 {
		t.Fatalf("attendu 2 avertissements de la dernière heure, obtenu %+v", warnings)
	}
	if warnings[0].Reason != "Unhealthy" || warnings[1].Reason != "BackOff" {
		t.Errorf("les plus récents d'abord : %+v", warnings)
	}
	if warnings[0].Object != "pod/alertmanager-0" || warnings[0].Age != "2 min" || warnings[0].Count != 2 {
		t.Errorf("avertissement mal rempli : %+v", warnings[0])
	}
}

func TestWarningLastSeenFromEventTime(t *testing.T) {
	e := testEvent("web", "e1", "Pod", "front-abc", "FailedMount", time.Time{})
	e.LastTimestamp = metav1.Time{}
	e.EventTime = metav1.NewMicroTime(now.Add(-30 * time.Second))
	w := newTestWatcher(t, e, testPod("web", "front-abc", nil, false))

	warnings, err := w.Warnings(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || warnings[0].Age != "30 s" {
		t.Errorf("la date doit venir de eventTime quand lastTimestamp est vide : %+v", warnings)
	}
}

func TestWarningsMarkSystemNamespaces(t *testing.T) {
	w := newTestWatcher(t,
		testEvent("kube-system", "e1", "Pod", "coredns-x", "Unhealthy", now.Add(-time.Minute)),
		testPod("kube-system", "coredns-x", nil, false),
	)
	w.system["kube-system"] = true

	warnings, err := w.Warnings(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !warnings[0].System {
		t.Errorf("un avertissement d'un namespace système doit être marqué : %+v", warnings)
	}
}

func TestWarningsHideDeletedPods(t *testing.T) {
	alive := testPod("web", "front-new", nil, true)
	alive.UID = "uid-new"
	aliveEvent := testEvent("web", "e1", "Pod", "front-new", "BackOff", now.Add(-time.Minute))
	aliveEvent.InvolvedObject.UID = "uid-new"
	goneEvent := testEvent("web", "e2", "Pod", "front-old", "Unhealthy", now.Add(-time.Minute))
	goneEvent.InvolvedObject.UID = "uid-old"
	w := newTestWatcher(t, alive, aliveEvent, goneEvent)

	warnings, err := w.Warnings(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || warnings[0].Object != "pod/front-new" {
		t.Errorf("seul l'avertissement du pod encore présent doit rester, obtenu %+v", warnings)
	}
}

func TestWarningsHideRecreatedPodWithSameName(t *testing.T) {
	// Un pod de StatefulSet recréé garde son nom : seul l'UID distingue l'ancien du nouveau.
	pod := testPod("monitoring", "alertmanager-0", nil, true)
	pod.UID = "uid-new"
	old := testEvent("monitoring", "e1", "Pod", "alertmanager-0", "Unhealthy", now.Add(-time.Minute))
	old.InvolvedObject.UID = "uid-old"
	w := newTestWatcher(t, pod, old)

	warnings, err := w.Warnings(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Errorf("l'avertissement de l'ancien pod du même nom doit disparaître, obtenu %+v", warnings)
	}
}

func TestWarningsKeepOtherKinds(t *testing.T) {
	// Les avertissements qui ne concernent pas un pod (nœud, PVC…) ne dépendent pas du cache des pods.
	w := newTestWatcher(t, testEvent("data", "e1", "PersistentVolumeClaim", "db-data", "FailedBinding", now.Add(-time.Minute)))

	warnings, err := w.Warnings(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 {
		t.Errorf("un avertissement sur un PVC doit rester, obtenu %+v", warnings)
	}
}
