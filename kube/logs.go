package kube

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
)

// maxLogLine tronque une ligne démesurée (dump JSON, binaire) pour protéger la mémoire et la page.
const maxLogLine = 64 * 1024

// tailLines : nombre de lignes déjà écrites renvoyées à l'ouverture, avant le direct.
const tailLines = 200

// PodContainers liste les conteneurs d'un pod connu du cache : principaux d'abord, puis d'init.
// Sert à refuser une demande de logs sur un pod ou un conteneur inventé.
func (w *AppsWatcher) PodContainers(namespace, name string) ([]string, bool) {
	pod, err := w.pods.Pods(namespace).Get(name)
	if err != nil {
		return nil, false
	}
	var names []string
	for _, c := range pod.Spec.Containers {
		names = append(names, c.Name)
	}
	for _, c := range pod.Spec.InitContainers {
		names = append(names, c.Name)
	}
	return names, true
}

// StreamLogs relaie les logs d'un conteneur : les dernières lignes, puis la suite en direct.
// Avec previous, ce sont les logs de l'instance précédente (avant un crash), sans direct.
// Les lignes sont envoyées par paquets pour ne pas inonder le navigateur.
func StreamLogs(ctx context.Context, client kubernetes.Interface, namespace, pod, container string, previous bool, send func([]string) error) error {
	opts := &corev1.PodLogOptions{
		Container: container,
		Follow:    !previous,
		Previous:  previous,
		TailLines: new(int64(tailLines)),
	}
	stream, err := client.CoreV1().Pods(namespace).GetLogs(pod, opts).Stream(ctx)
	if err != nil {
		return err
	}
	defer stream.Close()
	return readLogLines(ctx, stream, 250*time.Millisecond, 200, send)
}

// readLogLines découpe le flux en lignes et les envoie par paquets : dès que maxBatch lignes
// sont prêtes, toutes les flushEvery, et à la fin du flux.
func readLogLines(ctx context.Context, stream io.Reader, flushEvery time.Duration, maxBatch int, send func([]string) error) error {
	lines := make(chan string)
	readErr := make(chan error, 1)
	go func() {
		defer close(lines)
		reader := bufio.NewReaderSize(stream, 32*1024)
		for {
			line, err := readLine(reader)
			if line != "" || err == nil {
				select {
				case lines <- line:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				if !errors.Is(err, io.EOF) {
					readErr <- err
				}
				return
			}
		}
	}()

	ticker := time.NewTicker(flushEvery)
	defer ticker.Stop()
	var batch []string
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := send(batch)
		batch = batch[:0]
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := flush(); err != nil {
				return err
			}
		case line, ok := <-lines:
			if !ok {
				if err := flush(); err != nil {
					return err
				}
				select {
				case err := <-readErr:
					return err
				default:
					return nil
				}
			}
			batch = append(batch, line)
			if len(batch) >= maxBatch {
				if err := flush(); err != nil {
					return err
				}
			}
		}
	}
}

// readLine lit une ligne entière en ne gardant que ses maxLogLine premiers octets.
func readLine(reader *bufio.Reader) (string, error) {
	var b strings.Builder
	for {
		chunk, isPrefix, err := reader.ReadLine()
		if room := maxLogLine - b.Len(); room > 0 {
			b.Write(chunk[:min(len(chunk), room)])
		}
		if err != nil || !isPrefix {
			return strings.TrimSuffix(b.String(), "\r"), err
		}
	}
}
