package kube

import (
	"context"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

func Restart(ctx context.Context, client *kubernetes.Clientset, namespace, name string) error {
	patch := fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":%q}}}}}`, time.Now().Format(time.RFC3339))
	_, err := client.AppsV1().Deployments(namespace).Patch(ctx, name, types.StrategicMergePatchType, []byte(patch), metav1.PatchOptions{FieldManager: "neuron"})
	return err
}

func Scale(ctx context.Context, client *kubernetes.Clientset, namespace, name string, replicas int32) error {
	patch := fmt.Sprintf(`{"spec":{"replicas":%d}}`, replicas)
	_, err := client.AppsV1().Deployments(namespace).Patch(ctx, name, types.MergePatchType, []byte(patch), metav1.PatchOptions{FieldManager: "neuron"}, "scale")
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
