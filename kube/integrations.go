package kube

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/tools/cache"
)

// Les outils du cluster sont lus sous forme générique (unstructured) : pas besoin de leurs
// bibliothèques Go, et un outil absent n'empêche pas neuron de démarrer.
var (
	argoApplications = schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}
	cnpgClusters     = schema.GroupVersionResource{Group: "postgresql.cnpg.io", Version: "v1", Resource: "clusters"}
	certificates     = schema.GroupVersionResource{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}
	longhornVolumes  = schema.GroupVersionResource{Group: "longhorn.io", Version: "v1beta2", Resource: "volumes"}
)

// Seuils des alertes.
const (
	backupMaxAge   = 26 * time.Hour      // backup quotidien, avec une marge
	certRenewAlarm = 14 * 24 * time.Hour // cert-manager renouvelle 30 j avant : à 14 j, il a échoué
)

// tools : un index par outil, nil si l'outil est absent ou illisible.
type tools struct {
	argo, cnpg, certs, volumes cache.Indexer
}

// WatchTools démarre la lecture des outils présents. Un outil absent, ou que neuron n'a pas le
// droit de lire, est ignoré avec un message : son intégration n'apparaît simplement pas.
func (w *AppsWatcher) WatchTools(ctx context.Context, client dynamic.Interface, disco discovery.DiscoveryInterface) {
	factory := dynamicinformer.NewDynamicSharedInformerFactory(client, 0)
	targets := []struct {
		gvr   schema.GroupVersionResource
		label string
		index *cache.Indexer
	}{
		{argoApplications, "Argo CD", &w.tools.argo},
		{cnpgClusters, "CloudNativePG", &w.tools.cnpg},
		{certificates, "cert-manager", &w.tools.certs},
		{longhornVolumes, "Longhorn", &w.tools.volumes},
	}
	handler := cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { w.notify() },
		UpdateFunc: func(any, any) { w.notify() },
		DeleteFunc: func(any) { w.notify() },
	}

	type started struct {
		label    string
		informer cache.SharedIndexInformer
		index    *cache.Indexer
	}
	var informers []started
	for _, t := range targets {
		if !served(disco, t.gvr) {
			log.Printf("intégration %s ignorée : %s absent du cluster", t.label, t.gvr.GroupResource())
			continue
		}
		informer := factory.ForResource(t.gvr).Informer()
		if _, err := informer.AddEventHandler(handler); err != nil {
			log.Printf("intégration %s ignorée : %v", t.label, err)
			continue
		}
		informers = append(informers, started{t.label, informer, t.index})
	}
	factory.Start(ctx.Done())

	syncCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for _, s := range informers {
		if !cache.WaitForCacheSync(syncCtx.Done(), s.informer.HasSynced) {
			log.Printf("intégration %s ignorée : lecture impossible (droits RBAC ?)", s.label)
			continue
		}
		*s.index = s.informer.GetIndexer()
	}
}

func served(disco discovery.DiscoveryInterface, gvr schema.GroupVersionResource) bool {
	resources, err := disco.ServerResourcesForGroupVersion(gvr.GroupVersion().String())
	if err != nil {
		return false
	}
	return slices.ContainsFunc(resources.APIResources, func(r metav1.APIResource) bool { return r.Name == gvr.Resource })
}

func list(index cache.Indexer) []*unstructured.Unstructured {
	if index == nil {
		return nil
	}
	var items []*unstructured.Unstructured
	for _, obj := range index.List() {
		if u, ok := obj.(*unstructured.Unstructured); ok {
			items = append(items, u)
		}
	}
	slices.SortFunc(items, func(a, b *unstructured.Unstructured) int {
		return strings.Compare(a.GetNamespace()+"/"+a.GetName(), b.GetNamespace()+"/"+b.GetName())
	})
	return items
}

func str(u *unstructured.Unstructured, fields ...string) string {
	v, _, _ := unstructured.NestedString(u.Object, fields...)
	return v
}

func num(u *unstructured.Unstructured, fields ...string) int64 {
	v, _, _ := unstructured.NestedInt64(u.Object, fields...)
	return v
}

func when(u *unstructured.Unstructured, fields ...string) time.Time {
	t, _ := time.Parse(time.RFC3339, str(u, fields...))
	return t
}

// toolWarnings transforme l'état des outils en alertes, affichées avec les événements.
// Contrairement aux événements, ce sont des états en cours : elles disparaissent d'elles-mêmes
// quand le problème est réglé.
func (w *AppsWatcher) toolWarnings(now time.Time) []Warning {
	var warnings []Warning
	alert := func(namespace, object, reason, message string) {
		warnings = append(warnings, Warning{
			Namespace: namespace, Object: object, Reason: reason, Message: message,
			Count: 1, Age: "en cours", System: w.system[namespace], lastSeen: now,
		})
	}

	for _, app := range list(w.tools.argo) {
		namespace := cmp.Or(str(app, "spec", "destination", "namespace"), app.GetNamespace())
		if sync := str(app, "status", "sync", "status"); sync != "" && sync != "Synced" {
			alert(namespace, "application/"+app.GetName(), "Argo CD : "+sync, "l'application ne correspond plus au dépôt Git")
		}
		if health := str(app, "status", "health", "status"); slices.Contains([]string{"Degraded", "Missing", "Unknown"}, health) {
			alert(namespace, "application/"+app.GetName(), "Argo CD : "+health,
				cmp.Or(str(app, "status", "health", "message"), "Argo CD signale un problème de santé"))
		}
	}

	for _, c := range list(w.tools.cnpg) {
		object := "cluster/" + c.GetName()
		instances, ready := num(c, "spec", "instances"), num(c, "status", "readyInstances")
		if ready < instances {
			alert(c.GetNamespace(), object, fmt.Sprintf("instances prêtes %d/%d", ready, instances), cmp.Or(str(c, "status", "phase"), "base incomplète"))
		} else if phase := str(c, "status", "phase"); phase != "" && phase != "Cluster in healthy state" {
			alert(c.GetNamespace(), object, "base pas saine", phase)
		}
		if _, configured, _ := unstructured.NestedMap(c.Object, "spec", "backup"); configured {
			last := when(c, "status", "lastSuccessfulBackup")
			switch {
			case last.IsZero():
				alert(c.GetNamespace(), object, "backup trop ancien", "aucun backup réussi pour cette base")
			case now.Sub(last) > backupMaxAge:
				alert(c.GetNamespace(), object, "backup trop ancien", "dernier backup réussi il y a "+age(now.Sub(last)))
			}
		}
	}

	for _, cert := range list(w.tools.certs) {
		object := "certificate/" + cert.GetName()
		ready, message := certificateReady(cert)
		if !ready {
			alert(cert.GetNamespace(), object, "certificat pas prêt", cmp.Or(message, "cert-manager n'a pas pu émettre le certificat"))
		}
		if expiry := when(cert, "status", "notAfter"); !expiry.IsZero() && expiry.Sub(now) < certRenewAlarm {
			alert(cert.GetNamespace(), object, "expire dans "+age(expiry.Sub(now)), "cert-manager aurait dû le renouveler : vérifie l'émetteur")
		}
	}

	for _, v := range list(w.tools.volumes) {
		robustness := str(v, "status", "robustness")
		if str(v, "status", "state") == "attached" && (robustness == "degraded" || robustness == "faulted") {
			namespace := str(v, "status", "kubernetesStatus", "namespace")
			pvc := cmp.Or(str(v, "status", "kubernetesStatus", "pvcName"), v.GetName())
			alert(namespace, "pvc/"+pvc, "volume "+robustness, "volume Longhorn "+v.GetName()+" : réplicas manquants ou en erreur")
		}
	}
	return warnings
}

func certificateReady(cert *unstructured.Unstructured) (bool, string) {
	conditions, _, _ := unstructured.NestedSlice(cert.Object, "status", "conditions")
	for _, c := range conditions {
		condition, ok := c.(map[string]any)
		if ok && condition["type"] == "Ready" {
			message, _ := condition["message"].(string)
			return condition["status"] == "True", message
		}
	}
	return false, ""
}

// Fiche d'une app : ce que les outils savent d'elle.

type Database struct {
	Primary    string
	Instances  string
	Phase      string
	LastBackup string
	BackupOld  bool
}

type ArgoApp struct {
	Name   string
	Sync   string
	Health string
	OK     bool
}

type Volume struct {
	PVC        string
	State      string
	Robustness string
	OK         bool
}

func (w *AppsWatcher) addToolDetails(detail *AppDetail, now time.Time) {
	if detail.Kind == "Cluster" && w.tools.cnpg != nil {
		if obj, found, _ := w.tools.cnpg.GetByKey(detail.Namespace + "/" + detail.Name); found {
			if c, ok := obj.(*unstructured.Unstructured); ok {
				db := &Database{
					Primary:   str(c, "status", "currentPrimary"),
					Instances: fmt.Sprintf("%d/%d", num(c, "status", "readyInstances"), num(c, "spec", "instances")),
					Phase:     str(c, "status", "phase"),
				}
				if last := when(c, "status", "lastSuccessfulBackup"); last.IsZero() {
					db.LastBackup, db.BackupOld = "jamais", true
				} else {
					db.LastBackup, db.BackupOld = "il y a "+age(now.Sub(last)), now.Sub(last) > backupMaxAge
				}
				detail.Database = db
			}
		}
	}

	for _, app := range list(w.tools.argo) {
		if cmp.Or(str(app, "spec", "destination", "namespace"), app.GetNamespace()) != detail.Namespace {
			continue
		}
		sync, health := str(app, "status", "sync", "status"), str(app, "status", "health", "status")
		detail.ArgoApps = append(detail.ArgoApps, ArgoApp{
			Name: app.GetName(), Sync: sync, Health: health,
			OK: sync == "Synced" && (health == "Healthy" || health == "Progressing" || health == "Suspended"),
		})
	}

	claims := make(map[string]bool)
	for _, p := range detail.PodDetails {
		if pod, err := w.pods.Pods(detail.Namespace).Get(p.Name); err == nil {
			for _, v := range pod.Spec.Volumes {
				if v.PersistentVolumeClaim != nil {
					claims[v.PersistentVolumeClaim.ClaimName] = true
				}
			}
		}
	}
	for _, v := range list(w.tools.volumes) {
		if str(v, "status", "kubernetesStatus", "namespace") != detail.Namespace || !claims[str(v, "status", "kubernetesStatus", "pvcName")] {
			continue
		}
		robustness := str(v, "status", "robustness")
		detail.Volumes = append(detail.Volumes, Volume{
			PVC: str(v, "status", "kubernetesStatus", "pvcName"), State: str(v, "status", "state"),
			Robustness: robustness, OK: robustness == "healthy",
		})
	}
}
