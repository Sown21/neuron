package kube

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

// maxCronRuns : nombre d'exécutions passées montrées dans la fiche d'un CronJob.
const maxCronRuns = 5

type CronRun struct {
	Name     string
	Status   string // « réussi », « échec » ou « en cours »
	OK       bool
	Started  string
	Duration string
}

type CronInfo struct {
	Schedule     string
	TimeZone     string
	Suspended    bool
	LastSchedule string
	LastSuccess  string
	Runs         []CronRun
}

// jobOutcome lit l'issue d'un Job d'après ses conditions : terminé avec succès, en échec, ou en cours.
func jobOutcome(j *batchv1.Job) (finished, failed bool, message string) {
	for _, c := range j.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case batchv1.JobComplete:
			return true, false, ""
		case batchv1.JobFailed:
			return true, true, c.Message
		}
	}
	return false, false, ""
}

// cronJobsOf renvoie les Jobs lancés par un CronJob, du plus récent au plus ancien.
func (w *AppsWatcher) cronJobsOf(cj *batchv1.CronJob) []*batchv1.Job {
	all, err := w.jobs.Jobs(cj.Namespace).List(labels.Everything())
	if err != nil {
		return nil
	}
	var jobs []*batchv1.Job
	for _, j := range all {
		if owner := metav1.GetControllerOf(j); owner != nil && owner.Kind == "CronJob" && owner.Name == cj.Name {
			jobs = append(jobs, j)
		}
	}
	slices.SortFunc(jobs, func(a, b *batchv1.Job) int {
		return cmp.Or(b.CreationTimestamp.Compare(a.CreationTimestamp.Time), cmp.Compare(b.Name, a.Name))
	})
	return jobs
}

// cronApps fait de chaque CronJob une app, avec les pods encore actifs de ses Jobs.
// Ces pods sont marqués comme réclamés pour ne pas réapparaître sous leur Job.
func (w *AppsWatcher) cronApps(claimed map[string]bool) ([]App, error) {
	cronJobs, err := w.cronJobs.List(labels.Everything())
	if err != nil {
		return nil, fmt.Errorf("lecture du cache des cronjobs : %w", err)
	}
	apps := make([]App, 0, len(cronJobs))
	for _, cj := range cronJobs {
		app := App{Kind: "CronJob", Namespace: cj.Namespace, Name: cj.Name, State: "ok"}
		jobs := w.cronJobsOf(cj)

		running, lastFailed := false, false
		lastFinishedSeen := false
		for _, j := range jobs {
			finished, failed, _ := jobOutcome(j)
			if !finished {
				running = true
			} else if !lastFinishedSeen {
				lastFinishedSeen, lastFailed = true, failed
			}
			pods, err := w.pods.Pods(j.Namespace).List(labels.Everything())
			if err != nil {
				return nil, fmt.Errorf("lecture du cache des pods : %w", err)
			}
			for _, p := range pods {
				owner := metav1.GetControllerOf(p)
				if owner == nil || owner.Kind != "Job" || owner.Name != j.Name {
					continue
				}
				claimed[p.Namespace+"/"+p.Name] = true
				if p.Status.Phase == corev1.PodSucceeded {
					continue
				}
				pod := toPod(p)
				app.Pods = append(app.Pods, pod)
				app.Desired++
				if pod.Kind == "ready" {
					app.Ready++
				}
			}
		}
		slices.SortFunc(app.Pods, func(a, b Pod) int { return cmp.Compare(a.Name, b.Name) })

		switch {
		case cj.Spec.Suspend != nil && *cj.Spec.Suspend:
			app.State, app.stateText = "off", "suspendu"
		case running:
			app.State, app.stateText = "ok", "en cours"
		case lastFailed:
			app.State, app.stateText = "warn", "échec"
		}
		apps = append(apps, app)
	}
	return apps, nil
}

// cronWarnings signale les CronJobs actifs dont la dernière exécution terminée a échoué.
func (w *AppsWatcher) cronWarnings(now time.Time) []Warning {
	cronJobs, err := w.cronJobs.List(labels.Everything())
	if err != nil {
		return nil
	}
	var warnings []Warning
	for _, cj := range cronJobs {
		if cj.Spec.Suspend != nil && *cj.Spec.Suspend {
			continue
		}
		for _, j := range w.cronJobsOf(cj) {
			finished, failed, message := jobOutcome(j)
			if !finished {
				continue
			}
			if failed {
				warnings = append(warnings, Warning{
					Namespace: cj.Namespace, Object: "cronjob/" + cj.Name, Reason: "dernière exécution ratée",
					Message: cmp.Or(message, "le Job "+j.Name+" a échoué") + " (Job " + j.Name + ")",
					Count:   1, Age: "en cours", System: w.system[cj.Namespace], lastSeen: now,
				})
			}
			break // seule la dernière exécution terminée compte
		}
	}
	slices.SortFunc(warnings, func(a, b Warning) int { return cmp.Compare(a.Namespace+a.Object, b.Namespace+b.Object) })
	return warnings
}

// cronInfo construit la partie « planning » de la fiche d'un CronJob.
func (w *AppsWatcher) cronInfo(namespace, name string, now time.Time) *CronInfo {
	cj, err := w.cronJobs.CronJobs(namespace).Get(name)
	if err != nil {
		return nil
	}
	ago := func(t *metav1.Time) string {
		if t == nil {
			return "jamais"
		}
		return "il y a " + age(now.Sub(t.Time))
	}
	info := &CronInfo{
		Schedule:     cj.Spec.Schedule,
		TimeZone:     "fuseau du cluster (UTC)",
		Suspended:    cj.Spec.Suspend != nil && *cj.Spec.Suspend,
		LastSchedule: ago(cj.Status.LastScheduleTime),
		LastSuccess:  ago(cj.Status.LastSuccessfulTime),
	}
	if cj.Spec.TimeZone != nil && *cj.Spec.TimeZone != "" {
		info.TimeZone = *cj.Spec.TimeZone
	}
	for _, j := range w.cronJobsOf(cj) {
		if len(info.Runs) == maxCronRuns {
			break
		}
		finished, failed, _ := jobOutcome(j)
		run := CronRun{Name: j.Name, Status: "en cours", OK: true}
		switch {
		case failed:
			run.Status, run.OK = "échec", false
		case finished:
			run.Status = "réussi"
		}
		if j.Status.StartTime != nil {
			run.Started = "il y a " + age(now.Sub(j.Status.StartTime.Time))
			if j.Status.CompletionTime != nil {
				run.Duration = age(j.Status.CompletionTime.Sub(j.Status.StartTime.Time))
			}
		}
		info.Runs = append(info.Runs, run)
	}
	return info
}
