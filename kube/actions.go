package kube

import (
	"context"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

// Restart fait l'équivalent de « kubectl rollout restart » : une annotation datée sur le template des pods
// suffit pour que le contrôleur recrée les pods un par un. Seul le type ciblé est patché.
func Restart(ctx context.Context, client kubernetes.Interface, kind, namespace, name string) error {
	patch := []byte(fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":%q}}}}}`, time.Now().Format(time.RFC3339)))
	opts := metav1.PatchOptions{FieldManager: "neuron"}
	var err error
	switch kind {
	case "Deployment":
		_, err = client.AppsV1().Deployments(namespace).Patch(ctx, name, types.StrategicMergePatchType, patch, opts)
	case "StatefulSet":
		_, err = client.AppsV1().StatefulSets(namespace).Patch(ctx, name, types.StrategicMergePatchType, patch, opts)
	case "DaemonSet":
		_, err = client.AppsV1().DaemonSets(namespace).Patch(ctx, name, types.StrategicMergePatchType, patch, opts)
	default:
		return fmt.Errorf("redémarrage impossible sur le type %s", kind)
	}
	return err
}

// Scale passe par la sous-ressource « scale », qui ne permet de changer que le nombre de replicas.
// Un DaemonSet n'en a pas : il place un pod par nœud.
func Scale(ctx context.Context, client kubernetes.Interface, kind, namespace, name string, replicas int32) error {
	patch := []byte(fmt.Sprintf(`{"spec":{"replicas":%d}}`, replicas))
	opts := metav1.PatchOptions{FieldManager: "neuron"}
	var err error
	switch kind {
	case "Deployment":
		_, err = client.AppsV1().Deployments(namespace).Patch(ctx, name, types.MergePatchType, patch, opts, "scale")
	case "StatefulSet":
		_, err = client.AppsV1().StatefulSets(namespace).Patch(ctx, name, types.MergePatchType, patch, opts, "scale")
	default:
		return fmt.Errorf("scale impossible sur le type %s", kind)
	}
	return err
}

// Find retrouve une app à partir de son type, son namespace et son nom, tels qu'affichés dans l'interface.
func (w *AppsWatcher) Find(kind, namespace, name string) (App, bool) {
	groups, err := w.Groups()
	if err != nil {
		return App{}, false
	}
	for _, g := range groups {
		if g.Namespace != namespace {
			continue
		}
		for _, app := range g.Apps {
			if app.Kind == kind && app.Name == name {
				return app, true
			}
		}
	}
	return App{}, false
}
