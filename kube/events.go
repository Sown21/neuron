package kube

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
)

// warningWindow : au-delà, un avertissement est considéré comme du passé et n'est plus affiché.
const warningWindow = time.Hour

// maxWarnings borne la carte pour qu'une avalanche d'événements ne noie pas la page.
const maxWarnings = 30

type Warning struct {
	Namespace string
	Object    string // « pod/alertmanager-0 »
	Reason    string
	Message   string
	Count     int32
	Age       string
	System    bool
	lastSeen  time.Time
}

// Warnings renvoie les événements Warning de la dernière heure, les plus récents d'abord.
// Kubernetes regroupe déjà les répétitions d'un même problème dans un seul événement (Count).
func (w *AppsWatcher) Warnings(now time.Time) ([]Warning, error) {
	events, err := w.events.List(labels.Everything())
	if err != nil {
		return nil, fmt.Errorf("lecture du cache des événements : %w", err)
	}

	warnings := make([]Warning, 0)
	for _, e := range events {
		if e.Type != corev1.EventTypeWarning {
			continue
		}
		seen := lastSeen(e)
		if seen.IsZero() || now.Sub(seen) > warningWindow {
			continue
		}
		warnings = append(warnings, Warning{
			Namespace: e.Namespace,
			Object:    strings.ToLower(e.InvolvedObject.Kind) + "/" + e.InvolvedObject.Name,
			Reason:    e.Reason,
			Message:   e.Message,
			Count:     max(e.Count, 1),
			Age:       age(now.Sub(seen)),
			System:    w.system[e.Namespace],
			lastSeen:  seen,
		})
	}
	slices.SortFunc(warnings, func(a, b Warning) int {
		return cmp.Or(b.lastSeen.Compare(a.lastSeen), cmp.Compare(a.Object, b.Object))
	})
	if len(warnings) > maxWarnings {
		warnings = warnings[:maxWarnings]
	}
	return warnings, nil
}

// lastSeen : selon le composant qui l'émet, la date d'un événement est dans series,
// lastTimestamp ou eventTime.
func lastSeen(e *corev1.Event) time.Time {
	seen := e.LastTimestamp.Time
	if e.Series != nil && e.Series.LastObservedTime.After(seen) {
		seen = e.Series.LastObservedTime.Time
	}
	if e.EventTime.After(seen) {
		seen = e.EventTime.Time
	}
	return seen
}

func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(max(d, 0).Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	default:
		return fmt.Sprintf("%d h", int(d.Hours()))
	}
}
