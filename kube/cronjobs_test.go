package kube

import (
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func testCronJob(namespace, name, schedule string) *batchv1.CronJob {
	return &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec: batchv1.CronJobSpec{
			Schedule: schedule,
			TimeZone: ptr("Europe/Paris"),
			JobTemplate: batchv1.JobTemplateSpec{Spec: batchv1.JobSpec{Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "sync", Image: "ghcr.io/sown21/sync:1.0"}}},
			}}},
		},
		Status: batchv1.CronJobStatus{
			LastScheduleTime:   ptr(metav1.NewTime(now.Add(-10 * time.Hour))),
			LastSuccessfulTime: ptr(metav1.NewTime(now.Add(-10 * time.Hour))),
		},
	}
}

// testJob crée un Job lancé par le CronJob, il y a « ago », terminé avec l'état donné
// (« Complete », « Failed », ou vide s'il tourne encore).
func testJob(namespace, cronJob, name string, ago time.Duration, outcome batchv1.JobConditionType) *batchv1.Job {
	start := now.Add(-ago)
	j := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace, Name: name, CreationTimestamp: metav1.NewTime(start),
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "CronJob", Name: cronJob, Controller: ptr(true)}},
		},
		Status: batchv1.JobStatus{StartTime: ptr(metav1.NewTime(start))},
	}
	if outcome == "" {
		j.Status.Active = 1
		return j
	}
	j.Status.CompletionTime = ptr(metav1.NewTime(start.Add(26 * time.Second)))
	j.Status.Conditions = []batchv1.JobCondition{{Type: outcome, Status: corev1.ConditionTrue, Message: "BackoffLimitExceeded"}}
	if outcome == batchv1.JobFailed {
		j.Status.CompletionTime = nil
	}
	return j
}

func TestCronJobApp(t *testing.T) {
	w := newTestWatcher(t,
		testCronJob("calinetic", "garmin-sync", "30 5 * * *"),
		testJob("calinetic", "garmin-sync", "garmin-sync-2", 10*time.Hour, batchv1.JobComplete),
		testJob("calinetic", "garmin-sync", "garmin-sync-1", 34*time.Hour, batchv1.JobFailed),
	)

	app := findApp(t, w, "CronJob", "calinetic", "garmin-sync")

	if app.State != "ok" || app.CanRestart || app.CanScale {
		t.Errorf("la dernière exécution a réussi : ok, et aucune action ; obtenu %+v", app)
	}
	if app.KindLabel() != "cronjob" {
		t.Errorf("libellé = %q", app.KindLabel())
	}
}

func TestCronJobLastRunFailed(t *testing.T) {
	w := newTestWatcher(t,
		testCronJob("calinetic", "garmin-sync", "30 5 * * *"),
		testJob("calinetic", "garmin-sync", "garmin-sync-2", 10*time.Hour, batchv1.JobFailed),
		testJob("calinetic", "garmin-sync", "garmin-sync-1", 34*time.Hour, batchv1.JobComplete),
	)

	app := findApp(t, w, "CronJob", "calinetic", "garmin-sync")
	if app.State != "warn" || app.StateLabel() != "échec" {
		t.Errorf("dernière exécution ratée : %q (%q)", app.State, app.StateLabel())
	}

	warnings, err := w.Warnings(now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reasons(warnings), "cronjob/garmin-sync dernière exécution ratée") {
		t.Errorf("une alerte doit signaler l'échec : %s", reasons(warnings))
	}
}

func TestCronJobRunningAndSuspended(t *testing.T) {
	suspended := testCronJob("trasher", "trasher", "0 18 * * 0,3")
	suspended.Spec.Suspend = ptr(true)
	pod := ownedPod("calinetic", "garmin-sync-3-abc", "batch/v1", "Job", "garmin-sync-3", corev1.PodRunning, true)
	w := newTestWatcher(t,
		testCronJob("calinetic", "garmin-sync", "30 5 * * *"),
		testJob("calinetic", "garmin-sync", "garmin-sync-3", time.Minute, ""),
		pod,
		suspended,
	)

	running := findApp(t, w, "CronJob", "calinetic", "garmin-sync")
	if running.StateLabel() != "en cours" || len(running.Pods) != 1 {
		t.Errorf("exécution en cours avec son pod : %+v", running)
	}
	if _, ok := w.Find("Job", "calinetic", "garmin-sync-3"); ok {
		t.Error("le pod d'un Job lancé par un CronJob doit être rangé sous le CronJob, pas sous le Job")
	}
	paused := findApp(t, w, "CronJob", "trasher", "trasher")
	if paused.State != "off" || paused.StateLabel() != "suspendu" {
		t.Errorf("CronJob suspendu : %q (%q)", paused.State, paused.StateLabel())
	}
}

func TestCronJobDetail(t *testing.T) {
	w := newTestWatcher(t,
		testCronJob("calinetic", "garmin-sync", "30 5 * * *"),
		testJob("calinetic", "garmin-sync", "garmin-sync-2", 10*time.Hour, batchv1.JobComplete),
		testJob("calinetic", "garmin-sync", "garmin-sync-1", 34*time.Hour, batchv1.JobFailed),
	)

	detail, ok := w.Detail("CronJob", "calinetic", "garmin-sync", now)
	if !ok || detail.Cron == nil {
		t.Fatalf("fiche du CronJob absente : %+v", detail)
	}
	c := detail.Cron
	if c.Schedule != "30 5 * * *" || c.TimeZone != "Europe/Paris" || c.LastSchedule != "il y a 10 h" || c.LastSuccess != "il y a 10 h" {
		t.Errorf("planning mal lu : %+v", c)
	}
	if len(c.Runs) != 2 || c.Runs[0].Name != "garmin-sync-2" || c.Runs[0].Status != "réussi" || c.Runs[0].Duration != "26 s" || c.Runs[1].Status != "échec" {
		t.Errorf("historique mal lu (plus récent d'abord) : %+v", c.Runs)
	}
	if len(detail.Containers) != 1 || detail.Containers[0].Image != "ghcr.io/sown21/sync:1.0" {
		t.Errorf("les conteneurs viennent du modèle de Job : %+v", detail.Containers)
	}
}
