package kube

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

type App struct {
	Namespace string
	Name      string
	Ready     int32
	Desired   int32
}

func ListApps(ctx context.Context, client *kubernetes.Clientset) ([]App, error) {
	deployments, err := client.AppsV1().Deployments("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("liste des deployments: %w", err)
	}

	var apps []App
	for _, d := range deployments.Items {
		desired := int32(1)
		if d.Spec.Replicas != nil {
			desired = *d.Spec.Replicas
		}
		apps = append(apps, App{
			Namespace: d.Namespace,
			Name:      d.Name,
			Ready:     d.Status.ReadyReplicas,
			Desired:   desired,
		})
	}

	return apps, nil
}
