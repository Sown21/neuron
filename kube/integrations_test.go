package kube

import (
	"fmt"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/tools/cache"
)

type testIntegrations struct{ tools tools }

func newTestIntegrations() *testIntegrations {
	newIndexer := func() cache.Indexer {
		return cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	}
	return &testIntegrations{tools: tools{argo: newIndexer(), cnpg: newIndexer(), certs: newIndexer(), volumes: newIndexer()}}
}

func (i *testIntegrations) add(obj *unstructured.Unstructured) error {
	switch obj.GetKind() {
	case "Application":
		return i.tools.argo.Add(obj)
	case "Cluster":
		return i.tools.cnpg.Add(obj)
	case "Certificate":
		return i.tools.certs.Add(obj)
	case "Volume":
		return i.tools.volumes.Add(obj)
	}
	return fmt.Errorf("type d'intégration inconnu : %s", obj.GetKind())
}

func object(kind, namespace, name string, content map[string]any) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: content}
	u.SetKind(kind)
	u.SetNamespace(namespace)
	u.SetName(name)
	return u
}

func argoApp(name, destination, sync, health string) *unstructured.Unstructured {
	return object("Application", "argocd", name, map[string]any{
		"spec":   map[string]any{"destination": map[string]any{"namespace": destination}},
		"status": map[string]any{"sync": map[string]any{"status": sync}, "health": map[string]any{"status": health}},
	})
}

func cnpgCluster(namespace, name string, instances, ready int64, phase string, lastBackup time.Time) *unstructured.Unstructured {
	status := map[string]any{"currentPrimary": name + "-1", "readyInstances": ready, "phase": phase}
	if !lastBackup.IsZero() {
		status["lastSuccessfulBackup"] = lastBackup.Format(time.RFC3339)
	}
	return object("Cluster", namespace, name, map[string]any{
		"spec":   map[string]any{"instances": instances, "backup": map[string]any{"target": "prefer-standby"}},
		"status": status,
	})
}

func certificate(namespace, name, ready string, notAfter time.Time) *unstructured.Unstructured {
	return object("Certificate", namespace, name, map[string]any{
		"status": map[string]any{
			"notAfter":   notAfter.Format(time.RFC3339),
			"conditions": []any{map[string]any{"type": "Ready", "status": ready, "message": "état du certificat"}},
		},
	})
}

func longhornVolume(name, state, robustness, pvcNamespace, pvc string) *unstructured.Unstructured {
	return object("Volume", "longhorn-system", name, map[string]any{
		"status": map[string]any{
			"state": state, "robustness": robustness,
			"kubernetesStatus": map[string]any{"namespace": pvcNamespace, "pvcName": pvc},
		},
	})
}

func reasons(warnings []Warning) string {
	var r []string
	for _, w := range warnings {
		r = append(r, w.Object+" "+w.Reason)
	}
	return strings.Join(r, " | ")
}

func TestHealthyToolsRaiseNothing(t *testing.T) {
	w := newTestWatcher(t,
		argoApp("calinetic", "calinetic", "Synced", "Healthy"),
		argoApp("prometheus", "monitoring", "Synced", "Progressing"),
		cnpgCluster("calinetic", "calinetic-db", 2, 2, "Cluster in healthy state", now.Add(-11*time.Hour)),
		certificate("traefik", "wildcard-lan", "True", now.Add(50*24*time.Hour)),
		longhornVolume("pvc-1", "attached", "healthy", "calinetic", "calinetic-db-1"),
		longhornVolume("pvc-2", "detached", "unknown", "calinetic", "garmin-tokens"),
	)

	warnings, err := w.Warnings(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Errorf("des outils sains ne doivent rien signaler, obtenu %s", reasons(warnings))
	}
}

func TestToolProblemsBecomeWarnings(t *testing.T) {
	w := newTestWatcher(t,
		argoApp("paperless", "paperless", "OutOfSync", "Healthy"),
		argoApp("zephi", "zephi", "Synced", "Degraded"),
		cnpgCluster("zephi", "zephi-db", 2, 1, "Waiting for the instances to become active", now.Add(-time.Hour)),
		cnpgCluster("paperless", "paperless-db", 2, 2, "Cluster in healthy state", now.Add(-30*time.Hour)),
		certificate("traefik", "wildcard-lan", "True", now.Add(5*24*time.Hour)),
		certificate("web", "front-tls", "False", now.Add(60*24*time.Hour)),
		longhornVolume("pvc-3", "attached", "degraded", "paperless", "paperless-data"),
	)

	warnings, err := w.Warnings(now)
	if err != nil {
		t.Fatal(err)
	}
	got := reasons(warnings)
	for _, want := range []string{
		"application/paperless Argo CD : OutOfSync",
		"application/zephi Argo CD : Degraded",
		"cluster/zephi-db instances prêtes 1/2",
		"cluster/paperless-db backup trop ancien",
		"certificate/wildcard-lan expire dans 5 j",
		"certificate/front-tls certificat pas prêt",
		"pvc/paperless-data volume degraded",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("alerte manquante %q dans %s", want, got)
		}
	}
	for _, warning := range warnings {
		if warning.Age != "en cours" {
			t.Errorf("une alerte d'état n'a pas d'âge d'événement : %+v", warning)
		}
	}
}

func TestDetailDatabaseArgoAndVolumes(t *testing.T) {
	pod := ownedPod("calinetic", "calinetic-db-1", "postgresql.cnpg.io/v1", "Cluster", "calinetic-db", corev1.PodRunning, true)
	pod.Spec.Volumes = []corev1.Volume{{Name: "pgdata", VolumeSource: corev1.VolumeSource{
		PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "calinetic-db-1"},
	}}}
	w := newTestWatcher(t, pod,
		cnpgCluster("calinetic", "calinetic-db", 2, 2, "Cluster in healthy state", now.Add(-11*time.Hour)),
		argoApp("calinetic", "calinetic", "Synced", "Healthy"),
		argoApp("paperless", "paperless", "Synced", "Healthy"),
		longhornVolume("pvc-1", "attached", "healthy", "calinetic", "calinetic-db-1"),
		longhornVolume("pvc-9", "attached", "healthy", "paperless", "paperless-data"),
	)

	detail, ok := w.Detail("Cluster", "calinetic", "calinetic-db", now)
	if !ok {
		t.Fatal("fiche introuvable")
	}
	db := detail.Database
	if db == nil || db.Primary != "calinetic-db-1" || db.Instances != "2/2" || db.LastBackup != "il y a 11 h" || db.BackupOld {
		t.Errorf("infos de la base mal lues : %+v", db)
	}
	if len(detail.ArgoApps) != 1 || detail.ArgoApps[0].Name != "calinetic" || !detail.ArgoApps[0].OK {
		t.Errorf("seule l'application Argo du namespace doit apparaître : %+v", detail.ArgoApps)
	}
	if len(detail.Volumes) != 1 || detail.Volumes[0].PVC != "calinetic-db-1" || detail.Volumes[0].Robustness != "healthy" {
		t.Errorf("seuls les volumes des pods de l'app doivent apparaître : %+v", detail.Volumes)
	}
}

func TestToolsUnavailable(t *testing.T) {
	// Outil absent ou droit manquant : les index sont nil et rien ne doit planter.
	w := newTestWatcher(t, testDeployment("web", "front", 1, 1))
	w.tools = tools{}

	if _, err := w.Warnings(now); err != nil {
		t.Fatal(err)
	}
	if detail, ok := w.Detail("Deployment", "web", "front", now); !ok || detail.Database != nil || len(detail.ArgoApps) != 0 {
		t.Errorf("sans outils, la fiche reste simple : %+v", detail)
	}
}
