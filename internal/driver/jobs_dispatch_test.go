package driver_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
)

func askedDispatches(cmds []model.Cmd) (asked []model.LoadDispatch) {
	for _, cmd := range cmds {
		if load, ok := cmd.(model.LoadDispatch); ok {
			asked = append(asked, load)
		}
	}
	return asked
}

// onlyDispatchReads says cmds hold no write: a landed write asks nothing about why the job dispatches; the next read of the jobs does.
func onlyDispatchReads(cmds []model.Cmd) bool {
	for _, cmd := range cmds {
		if _, ok := cmd.(model.LoadDispatch); !ok {
			return false
		}
	}
	return true
}

func withDelivery(job model.CronJob, d cronjob.Delivery) model.CronJob {
	job.Delivery = &d
	return job
}

// reread is the Jobs Page reading its jobs again (ctrl+r) and the daemon answering with jobs.
func reread(t *testing.T, s driver.State, jobs ...model.CronJob) driver.Output {
	t.Helper()
	out := step(t, s, key("ctrl+r"))
	load, ok := askedJobs(out.Cmds)
	if !ok {
		t.Fatalf("no jobs read asked for: %#v", out.Cmds)
	}
	return step(t, out.State, model.JobsLoaded{Request: load.Request, Jobs: jobs})
}

// asking is the Jobs Page after a read of jobs, with the one explanation it asked kata for.
func asking(t *testing.T, jobs ...model.CronJob) (driver.State, model.LoadDispatch) {
	t.Helper()
	out := reread(t, jobsPane(t, 160, jobs...), jobs...)
	asked := askedDispatches(out.Cmds)
	if len(asked) != 1 {
		t.Fatalf("asked %+v, want one explanation", asked)
	}
	return out.State, asked[0]
}

func why(t *testing.T, s driver.State, asked model.LoadDispatch, d cronjob.Dispatch) driver.State {
	t.Helper()
	return step(t, s, model.DispatchLoaded{Request: asked.Request, JobUID: asked.JobUID, Dispatch: &d}).State
}

func TestJobsPageAsksWhyOnlyForTheSelectedNativeJobAndAgainAfterEveryRead(t *testing.T) {
	a, b, c := nativeJob("job-a", "Report", jobParent("open", false)), nativeJob("job-b", "Other", jobParent("open", false)), promptJob("job-c", "Triage")
	out := step(t, projectPane(t, 160, boardCard("parent-a")), key("2"))
	load, _ := askedJobs(out.Cmds)
	read := step(t, out.State, model.JobsLoaded{Request: load.Request, Jobs: []model.CronJob{a, b, c}})
	asked := askedDispatches(read.Cmds)
	if len(asked) != 1 || asked[0].JobUID != "job-a" || asked[0].ProjectID != 7 || asked[0].Workspace != "/repo" {
		t.Fatalf("asked %+v, want one explanation, of the selected native job", asked)
	}
	if answered := step(t, read.State, model.DispatchLoaded{Request: asked[0].Request, JobUID: "job-a"}); len(askedDispatches(answered.Cmds)) != 0 {
		t.Errorf("an answer asked %v", askedDispatches(answered.Cmds))
	}

	moved := step(t, read.State, key("j"))
	if next := askedDispatches(moved.Cmds); len(next) != 1 || next[0].JobUID != "job-b" || next[0].Request == asked[0].Request {
		t.Errorf("moving to the next native job asked %+v", next)
	}
	onAdapter := step(t, moved.State, key("j"))
	if next := askedDispatches(onAdapter.Cmds); len(next) != 0 {
		t.Errorf("an adapter job is asked about: %+v", next)
	}

	again := reread(t, read.State, a, b, c)
	if next := askedDispatches(again.Cmds); len(next) != 1 || next[0].JobUID != "job-a" {
		t.Errorf("a reload asked %+v, want the selected job again", next)
	}
}

func TestJobsPageAsksWhyOfNoArchivedJob(t *testing.T) {
	gone := nativeJob("job-a", "Report", jobParent("open", false))
	deleted := jobAnchor
	gone.DeletedAt = &deleted
	out := step(t, projectPane(t, 160, boardCard("parent-a")), key("2"))
	load, _ := askedJobs(out.Cmds)
	shown := step(t, out.State, model.JobsLoaded{Request: load.Request, Jobs: []model.CronJob{gone}})
	archived := step(t, shown.State, key("a"))
	load, _ = askedJobs(archived.Cmds)
	read := step(t, archived.State, model.JobsLoaded{Request: load.Request, Jobs: []model.CronJob{gone}})
	if asked := askedDispatches(append(shown.Cmds, read.Cmds...)); len(asked) != 0 {
		t.Errorf("asked %+v for an archived job", asked)
	}
}

func TestJobsPageDropsAnExplanationForAJobNoLongerSelected(t *testing.T) {
	a, b := nativeJob("job-a", "Report", jobParent("open", false)), nativeJob("job-b", "Other", jobParent("open", false))
	out := step(t, projectPane(t, 160, boardCard("parent-a")), key("2"))
	load, _ := askedJobs(out.Cmds)
	read := step(t, out.State, model.JobsLoaded{Request: load.Request, Jobs: []model.CronJob{a, b}})
	first := askedDispatches(read.Cmds)[0]
	moved := step(t, read.State, key("j"))
	second := askedDispatches(moved.Cmds)[0]

	late := why(t, moved.State, first, cronjob.Dispatch{Reason: "disabled"})
	if text := inspectorText(t, late); strings.Contains(text, "disabled") || strings.Contains(text, "Why") {
		t.Errorf("the second job's inspector shows the first job's explanation: %s", text)
	}
	wantText(t, "inspector", inspectorText(t, why(t, late, second, cronjob.Dispatch{Reason: "idle"})), "Why", "idle", "The gate was open and no occurrence was due.")
}

func TestJobsPageShowsKatasDetailInPlaceOfItsMeaningAndTheLastSweep(t *testing.T) {
	a := nativeJob("job-a", "Report", jobParent("open", false))
	s, asked := asking(t, a)
	s = why(t, s, asked, cronjob.Dispatch{Reason: "schedule_invalid", Detail: "The recurring definition or schedule is invalid."})
	wantText(t, "inspector", inspectorText(t, s), "Why", "schedule_invalid", "The recurring definition or schedule is invalid.")
	if text := inspectorText(t, s); strings.Contains(text, "Delivery failed closed") || strings.Contains(text, "Last sweep") {
		t.Errorf("inspector %s: kata's detail is shown verbatim, and no sweep is recorded", text)
	}

	s, asked = asking(t, a)
	sweep := jobAnchor.Add(10 * time.Hour)
	s = why(t, s, asked, cronjob.Dispatch{
		Reason: "idle", ObservingSince: sweep.Add(-time.Hour),
		LastNonIdle: &cronjob.DispatchDecision{At: sweep, Reason: "delivered", Delivered: 3, More: true},
	})
	wantText(t, "inspector", inspectorText(t, s), "Last sweep", "delivered 3", "more to come")
	s, asked = asking(t, a)
	s = why(t, s, asked, cronjob.Dispatch{Reason: "idle", LastNonIdle: &cronjob.DispatchDecision{At: sweep, Reason: "delivered", Delivered: 3}})
	wantNoText(t, "a daemon that records no sweeps", inspectorText(t, s), "Last sweep")
}

func TestJobsPageReadsTheLastSweepAgainOnADaemonEvent(t *testing.T) {
	a := withDelivery(nativeJob("job-a", "Report", jobParent("open", false)), cronjob.Delivery{State: cronjob.DeliveryBehind, NextDue: now.Add(-time.Hour), Pending: 2})
	sweep := func(at time.Time, delivered int64) cronjob.Dispatch {
		return cronjob.Dispatch{Reason: "idle", ObservingSince: at.Add(-time.Hour), LastNonIdle: &cronjob.DispatchDecision{At: at, Reason: "delivered", Delivered: delivered}}
	}
	s, asked := asking(t, a)
	s = why(t, s, asked, sweep(now.Add(-time.Hour), 2))
	wantText(t, "inspector before the event", inspectorText(t, s), "Last sweep", "delivered 2")

	event := step(t, s, model.StreamEvent{Generation: s.Model.StreamGeneration, ID: 1, Type: "issue.created"})
	load, ok := askedJobs(event.Cmds)
	if !ok {
		t.Fatalf("the daemon event asked for no jobs read: %#v", event.Cmds)
	}
	read := step(t, event.State, model.JobsLoaded{Request: load.Request, Jobs: []model.CronJob{a}})
	again := askedDispatches(read.Cmds)
	if len(again) != 1 {
		t.Fatalf("the read after the event asked %+v, want the explanation once", again)
	}
	text := inspectorText(t, why(t, read.State, again[0], sweep(now.Add(-time.Minute), 5)))
	wantText(t, "inspector after the event", text, "Last sweep", "delivered 5")
	wantNoText(t, "inspector after the event", text, "delivered 2")
}

func TestJobsPageShowsNoWhyForAnEmptyOrFailedAnswer(t *testing.T) {
	a := nativeJob("job-a", "Report", jobParent("open", false))
	for name, answer := range map[string]model.DispatchLoaded{
		"no explanation": {JobUID: "job-a"},
		"an error":       {JobUID: "job-a", Err: errors.New("boom")},
	} {
		s, asked := asking(t, a)
		answer.Request = asked.Request
		done := step(t, s, answer)
		wantNoText(t, name, inspectorText(t, done.State), "Why")
		if done.State.Model.Jobs.Err != nil {
			t.Errorf("%s: the Page shows an error %v", name, done.State.Model.Jobs.Err)
		}
	}
}

func TestJobsPageShowsTheDeliveryProgressOfANativeJob(t *testing.T) {
	late := now.Add(-14 * time.Minute)
	a := withDelivery(nativeJob("job-a", "Report", jobParent("open", false)), cronjob.Delivery{
		State: cronjob.DeliveryBehind, Authority: "local", Through: now.Add(-time.Hour), NextDue: late, Pending: 3, PendingMore: true,
		LastChild: &cronjob.DeliveryChild{UID: "child-1", ScheduledAt: now.Add(-2 * time.Hour)},
	})
	s := jobsPane(t, 160, a)
	text := inspectorText(t, s)
	wantText(t, "inspector", text, "Delivery", "behind", "Next due", "11:46", "Pending", "3 (more)", "Last child", "child-1", "Delivered through")
	wantText(t, "row", jobCardText(t, s, "job-a"), "behind")
	wantNoText(t, "row", jobCardText(t, s, "job-a"), "active")
}

func TestJobsPageRowFlagsAnErrorAndThePausesTheClientCannotDerive(t *testing.T) {
	for _, c := range []struct {
		name string
		d    cronjob.Delivery
		want string
	}{
		{"error", cronjob.Delivery{State: cronjob.DeliveryError, Error: "bad progress"}, "error"},
		{"hub binding", cronjob.Delivery{State: cronjob.DeliveryPaused, Reason: "not_owning_hub", Authority: "hub_disabled"}, "paused: hub binding disabled"},
	} {
		s := jobsPane(t, 160, withDelivery(nativeJob("job-a", "Report", jobParent("open", false)), c.d))
		wantText(t, c.name+" row", jobCardText(t, s, "job-a"), c.want)
		wantText(t, c.name+" inspector", inspectorText(t, s), "Delivery")
	}
	purged := nativeJob("job-a", "Report", &model.CronJobParent{UID: "parent-a", Deleted: true})
	missing := jobsPane(t, 160, withDelivery(purged, cronjob.Delivery{State: cronjob.DeliveryPaused, Reason: "parent_missing"}))
	wantText(t, "parent missing row", jobCardText(t, missing, "job-a"), "paused: parent missing")
	pausedProject := step(t, projectPane(t, 160, boardCard("parent-a")), key("2"))
	load, _ := askedJobs(pausedProject.Cmds)
	adapter := step(t, pausedProject.State, model.JobsLoaded{Request: load.Request, Jobs: []model.CronJob{promptJob("job-c", "Triage")}, CronPause: &model.CronPause{Reason: "maintenance"}})
	wantText(t, "adapter row in a Project with its cron paused", jobCardText(t, adapter.State, "job-c"), "paused: Project cron paused")
	s := jobsPane(t, 160, withDelivery(nativeJob("job-a", "Report", jobParent("open", false)), cronjob.Delivery{State: cronjob.DeliveryError, Error: "bad progress"}))
	wantText(t, "error inspector", inspectorText(t, s), "bad progress")
}

func TestJobsPageWithoutDeliveryKeepsTheClientDerivedStateAndMissed(t *testing.T) {
	a := nativeJob("job-a", "Report", jobParent("closed", false))
	s := jobsPane(t, 160, a)
	wantText(t, "row", jobCardText(t, s, "job-a"), "paused: parent closed")
	text := inspectorText(t, s)
	wantText(t, "inspector", text, "paused: parent closed", "Delivered through")
	wantNoText(t, "inspector", text, "Delivery", "Why", "Next due", "Pending", "Last child")
}

func wantNoText(t *testing.T, what, text string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(text, u) {
			t.Errorf("%s has %q: %s", what, u, text)
		}
	}
}

func TestJobsPageDropsTheWhyOfAJobThatTurnsArchivedAndOfAnArchivedProject(t *testing.T) {
	deliveryJob := withDelivery(nativeJob("job-a", "Report", jobParent("open", false)), cronjob.Delivery{State: cronjob.DeliveryBehind, NextDue: now.Add(-time.Hour), Pending: 2})
	s, asked := asking(t, deliveryJob)
	s = why(t, s, asked, cronjob.Dispatch{Reason: "idle"})
	wantText(t, "inspector", inspectorText(t, s), "Why", "Next due")

	shown := step(t, s, key("a"))
	load, _ := askedJobs(shown.Cmds)
	gone := deliveryJob
	deleted := jobAnchor
	gone.DeletedAt = &deleted
	archived := step(t, shown.State, model.JobsLoaded{Request: load.Request, Jobs: []model.CronJob{gone}})
	wantNoText(t, "an archived job", inspectorText(t, archived.State), "Why", "Next due")

	read := step(t, s, key("ctrl+r"))
	load, _ = askedJobs(read.Cmds)
	paused := step(t, read.State, model.JobsLoaded{Request: load.Request, ProjectArchived: true})
	wantNoText(t, "an archived Project", inspectorText(t, paused.State), "Why", "Next due", "Pending")
}

func TestJobsPageAfterAWriteKeepsOnlyWhatAWriteCannotChangeAndAsksWhyOnTheNextRead(t *testing.T) {
	a := withDelivery(nativeJob("job-a", "Report", jobParent("open", false)), cronjob.Delivery{
		State: cronjob.DeliveryError, Error: "bad schedule", Authority: "local", Through: now.Add(-time.Hour), NextDue: now.Add(-time.Minute), Pending: 4,
		LastChild: &cronjob.DeliveryChild{UID: "child-1", ScheduledAt: now.Add(-2 * time.Hour)},
	})
	s, asked := asking(t, a)
	wantText(t, "row before", jobCardText(t, s, "job-a"), "error")

	fixed := a
	fixed.Delivery = nil // kata's write answer carries none
	fixed.DefinitionEventUID = "event-2"
	out := step(t, s, model.JobWritten{ProjectID: 7, UID: "job-a", Op: model.JobReplaced, Job: &fixed})
	text := inspectorText(t, out.State)
	wantText(t, "inspector after a write", text, "Delivered through", "Last child", "child-1")
	wantNoText(t, "inspector after a write", text, "Next due", "Pending", "bad schedule", "Why", "Delivery ")
	wantNoText(t, "row after a write", jobCardText(t, out.State, "job-a"), "error")
	if again := askedDispatches(out.Cmds); len(again) != 0 {
		t.Fatalf("the write asked %+v, want the next read of the jobs to ask", again)
	}
	// An answer to the explanation asked before the write is for the old definition.
	late := why(t, out.State, asked, cronjob.Dispatch{Reason: "idle"})
	wantNoText(t, "inspector after a late answer", inspectorText(t, late), "Why")
	read := reread(t, out.State, fixed)
	again := askedDispatches(read.Cmds)
	if len(again) != 1 || again[0].JobUID != "job-a" {
		t.Fatalf("the read asked %+v, want the explanation once", again)
	}
	wantText(t, "inspector", inspectorText(t, why(t, read.State, again[0], cronjob.Dispatch{Reason: "idle"})), "Why", "idle")
}

func TestJobsPageKeepsTheViewAndTheWhyWhenAWriteAnswersWithTheDefinitionItHolds(t *testing.T) {
	held := withDelivery(nativeJob("job-a", "Report", jobParent("open", false)), cronjob.Delivery{
		State: cronjob.DeliveryError, Error: "bad schedule", Authority: "local", Through: now.Add(-time.Hour), Pending: 4,
		LastChild: &cronjob.DeliveryChild{UID: "child-1", ScheduledAt: now.Add(-2 * time.Hour)},
	})
	held.DefinitionEventUID = "event-2"
	s, asked := asking(t, held)
	s = why(t, s, asked, cronjob.Dispatch{Reason: "idle"})
	// Another client's edit reloaded the page; this client's write on the old guard is refused with the same definition.
	newer := held
	newer.Delivery = nil
	for name, msg := range map[string]model.JobWritten{
		"a refused write":   {ProjectID: 7, UID: "job-a", Changed: &newer},
		"a reload that won": {ProjectID: 7, UID: "job-a", Op: model.JobReplaced, Job: &newer},
	} {
		out := step(t, s, msg)
		text := inspectorText(t, out.State)
		wantText(t, name+": inspector", text, "Delivered through", "Pending", "bad schedule", "Why", "idle")
		wantText(t, name+": row", jobCardText(t, out.State, "job-a"), "error")
		if again := askedDispatches(out.Cmds); len(again) != 0 {
			t.Errorf("%s asked %+v, want the held explanation kept", name, again)
		}
		// The answer to the ask still out is the current one.
		late := why(t, out.State, asked, cronjob.Dispatch{Reason: "schedule_invalid"})
		wantText(t, name+": late answer", inspectorText(t, late), "schedule_invalid")
	}
}

func TestJobsPageAfterAWriteStillReadsAHubBindingDisabledAndAParentMissing(t *testing.T) {
	hub := withDelivery(nativeJob("job-a", "Report", jobParent("open", false)), cronjob.Delivery{State: cronjob.DeliveryPaused, Reason: "not_owning_hub", Authority: "hub_disabled"})
	purged := withDelivery(nativeJob("job-b", "Other", &model.CronJobParent{UID: "parent-a", Deleted: true}), cronjob.Delivery{State: cronjob.DeliveryPaused, Reason: "parent_missing"})
	s := jobsPane(t, 160, hub, purged)
	for uid, want := range map[string]string{"job-a": "paused: hub binding disabled", "job-b": "paused: parent missing"} {
		written := map[string]model.CronJob{"job-a": hub, "job-b": purged}[uid]
		written.Delivery = nil // kata's write answer carries none
		written.DefinitionEventUID = "event-2"
		out := step(t, s, model.JobWritten{ProjectID: 7, UID: uid, Op: model.JobReplaced, Job: &written})
		wantText(t, uid+" row", jobCardText(t, out.State, uid), want)
		if !strings.Contains(out.State.Model.Notice, want) {
			t.Errorf("%s: notice %q, want it to say %q", uid, out.State.Model.Notice, want)
		}
		out.State.Model.Jobs.Selected = uid
		if runs := out.State.Model.JobFacts(now); !strings.Contains(factsText(runs), "Next runs") || !strings.Contains(factsText(runs), want) {
			t.Errorf("%s: facts %q, want the state and no runs", uid, factsText(runs))
		}
	}
}

func factsText(facts []model.JobFact) string {
	var text string
	for _, f := range facts {
		text += f.Label + " " + f.Value + "\n"
	}
	return text
}

func TestJobsPageAfterAWriteShowsTheProgressItsAnswerCarriesNotTheHeldOne(t *testing.T) {
	held := now.Add(-72 * time.Hour)
	a := withDelivery(nativeJob("job-a", "Report", jobParent("open", false)), cronjob.Delivery{State: cronjob.DeliveryActive, Authority: "local", Through: held})
	s := jobsPane(t, 160, a)
	fresh := nativeJob("job-a", "Report", jobParent("open", false)) // Progress.Through is now
	fresh.DefinitionEventUID = "event-2"
	out := step(t, s, model.JobWritten{ProjectID: 7, UID: "job-a", Op: model.JobReplaced, Job: &fresh})
	m := out.State.Model
	text := factsText(m.JobFacts(now))
	wantText(t, "facts", text, "Delivered through "+m.Calendar.Stamp(now))
	wantNoText(t, "facts", text, m.Calendar.Stamp(held))
}

func TestJobsPageKeepsAnotherJobsPendingWhyThroughAWriteToTheOneBefore(t *testing.T) {
	a, b := nativeJob("job-a", "Report", jobParent("open", false)), nativeJob("job-b", "Other", jobParent("open", false))
	s, first := asking(t, a, b)
	s = why(t, s, first, cronjob.Dispatch{Reason: "idle"})
	moved := step(t, s, key("j"))
	second := askedDispatches(moved.Cmds)
	if len(second) != 1 || second[0].JobUID != "job-b" {
		t.Fatalf("moving asked %+v", second)
	}
	written := a
	written.DefinitionEventUID = "event-2"
	out := step(t, moved.State, model.JobWritten{ProjectID: 7, UID: "job-a", Op: model.JobReplaced, Job: &written})
	if got := askedDispatches(out.Cmds); len(got) != 0 {
		t.Fatalf("a write to job-a asked %+v", got)
	}
	wantText(t, "inspector", inspectorText(t, why(t, out.State, second[0], cronjob.Dispatch{Reason: "schedule_invalid"})), "Why", "schedule_invalid")
}

func TestJobsPageDropsTheHeldWhyOfTheJobAWriteChanged(t *testing.T) {
	a := nativeJob("job-a", "Report", jobParent("open", false))
	s, asked := asking(t, a)
	s = why(t, s, asked, cronjob.Dispatch{Reason: "idle"})
	wantText(t, "inspector before", inspectorText(t, s), "Why")
	written := a
	written.DefinitionEventUID = "event-2"
	out := step(t, s, model.JobWritten{ProjectID: 7, UID: "job-a", Op: model.JobReplaced, Job: &written})
	wantNoText(t, "inspector after a write", inspectorText(t, out.State), "Why")
}

func TestJobsPageAsksAfterAMovedWriteOnlyOnTheNextReadAndShowsOnlyAWhyForTheDefinitionItHolds(t *testing.T) {
	a := nativeJob("job-a", "Report", jobParent("open", false))
	a.DefinitionEventUID = "event-1"
	s, first := asking(t, a)
	written := a
	written.DefinitionEventUID = "event-2"
	out := step(t, s, model.JobWritten{ProjectID: 7, UID: "job-a", Op: model.JobReplaced, Job: &written})
	if got := askedDispatches(out.Cmds); len(got) != 0 {
		t.Fatalf("a write with a moved uid asked %+v", got)
	}
	// The answer to the ask made before the write describes the old definition.
	late := why(t, out.State, first, cronjob.Dispatch{Reason: "idle"})
	wantNoText(t, "inspector beside the new definition", inspectorText(t, late), "Why")
	// The next read holds the new uid: it asks, and that answer is shown.
	read := reread(t, late, written)
	asked := askedDispatches(read.Cmds)
	if len(asked) != 1 {
		t.Fatalf("the read asked %+v", asked)
	}
	shown := why(t, read.State, asked[0], cronjob.Dispatch{Reason: "schedule_invalid"})
	wantText(t, "inspector after the read", inspectorText(t, shown), "Why", "schedule_invalid")
	// A read that keeps the uid keeps the held Why shown while it asks again.
	kept := reread(t, shown, written)
	wantText(t, "inspector after a read keeping the uid", inspectorText(t, kept.State), "Why", "schedule_invalid")
}

func TestJobsPageHidesTheHeldWhyOfAnOlderDefinitionWhileTheReloadsAnswerIsOut(t *testing.T) {
	a := nativeJob("job-a", "Report", jobParent("open", false))
	a.DefinitionEventUID = "event-1"
	s, asked := asking(t, a)
	s = why(t, s, asked, cronjob.Dispatch{Reason: "idle", ObservingSince: now.Add(-time.Hour), LastNonIdle: &cronjob.DispatchDecision{Reason: "delivered", Delivered: 2, At: now.Add(-time.Minute)}})
	wantText(t, "inspector before", inspectorText(t, s), "Last sweep")
	moved := a
	moved.DefinitionEventUID = "event-2"
	read := reread(t, s, moved)
	wantNoText(t, "inspector beside the new definition", inspectorText(t, read.State), "Why", "Last sweep")
}
