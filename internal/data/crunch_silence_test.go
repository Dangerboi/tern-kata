package data

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"
)

func TestASleepDoesNotCountTowardACrunchLeadsSilence(t *testing.T) {
	for name, tt := range map[string]struct {
		address bool
		pause   model.CrunchPause
	}{
		"no command":            {true, model.CrunchPauseLeadSilent},
		"no message gets there": {false, model.CrunchPauseLeadUnreached},
	} {
		t.Run(name, func(t *testing.T) {
			h := newDriveHost(t)
			uid := h.issue("Worked", 1)
			h.begin()
			h.take(uid, model.CrunchBegin{})
			if !tt.address {
				h.edit(func(r *model.CrunchRun) error { r.LeadAddress = ""; return nil })
			}
			// A message that cannot be sent is said as a failure of the drive.
			drive := func() {
				run(t, h.gateway, model.DriveCrunch{Workspace: h.workspace, Headless: true, HostLoadedAt: time.Unix(1, 0)})
			}
			h.idle()
			drive()
			h.slept(2 * time.Hour)
			drive()
			if got := h.record(); got.State != model.CrunchRunning {
				t.Fatalf("after the sleep: %s %s", got.State, got.Pause)
			}
			h.later(31 * time.Minute)
			drive()
			if got := h.record(); got.Pause != tt.pause {
				t.Fatalf("half an hour awake later: %s %s", got.State, got.Pause)
			}
			const note = "No message could be delivered to it for 30 minutes: the lead has no address to be told at: close its terminal."
			if got := h.record().PauseNote; !tt.address && got != note {
				t.Errorf("note %q", got)
			}
		})
	}
}

// pausedForSilence is a run with one Issue being worked whose lead left a message unanswered.
func pausedForSilence(t *testing.T) *driveHost {
	t.Helper()
	h := newDriveHost(t)
	uid := h.issue("Worked", 1)
	h.begin()
	h.take(uid, model.CrunchBegin{})
	h.silent()
	h.drive(h.gateway)
	if got := h.record(); got.Pause != model.CrunchPauseLeadSilent {
		t.Fatalf("record %+v", got)
	}
	return h
}

func TestASilentCrunchLeadThatGoesAwayIsShownAsGone(t *testing.T) {
	h := pausedForSilence(t)
	h.setLs("7")
	h.drive(h.gateway)
	h.later(2 * time.Minute)
	h.drive(h.gateway)
	if got := h.record(); got.State != model.CrunchPaused || got.Pause != model.CrunchPauseLeadGone {
		t.Fatalf("record %s %s", got.State, got.Pause)
	}
}

func TestAKataOutageReplacesTheCrunchPauseForASilentLead(t *testing.T) {
	h := pausedForSilence(t)
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	c, err := client.New(dead.URL)
	if err != nil {
		t.Fatal(err)
	}
	g := newGateway(t, newLocator(Target{Client: c}))
	g.workerDirs = h.gateway.workerDirs
	h.fakeTern(g)
	h.serve(g)
	h.drive(g)
	if got := h.record(); got.State != model.CrunchPaused || got.Pause != model.CrunchPauseKata {
		t.Fatalf("record %s %s", got.State, got.Pause)
	}
}

func TestTheEndOfACrunchRunReadsAClosedIssueOnce(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Read", 1)
	h.begin()
	h.take(uid, model.CrunchBegin{})
	h.kataCall(func(ctx context.Context, c *Client) error {
		return c.CloseCrunchIssue(ctx, uid, "dana", []model.CloseEvidence{{Kind: model.EvidenceExternal, Value: "done by hand"}})
	})
	h.drive(h.gateway)
	reads := 0
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/issues/"+uid) {
			reads++
		}
		return false
	}
	h.kata.intercept.Store(&hook)
	h.leadSays(model.CrunchLeadNext, "")
	h.kata.intercept.Store(nil)
	if !h.ended() || reads != 1 {
		t.Errorf("ended %v, read %d times", h.ended(), reads)
	}
}

func TestACrunchVerdictIsDroppedOnceItNoLongerHolds(t *testing.T) {
	for name, tt := range map[string]struct {
		tests      []string
		meanwhile  func(f leadFixture, uid string)
		wantStatus string
	}{
		"accepted, and the Issue was reopened meanwhile": {[]string{"go test"}, func(f leadFixture, uid string) { f.reopen(uid) }, "open"},
		"refused, and `finish --test` was accepted meanwhile": {nil, func(f leadFixture, uid string) {
			f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: f.ref(uid), Tests: []string{"go test"}})
		}, "closed"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLeadFixture(t, model.CrunchFlags{})
			uid, _, entry := f.started("One", model.CrunchAgentCloses)
			f.closeUntested(uid, f.work(entry, "one.txt"))
			before := f.record()
			v, err := f.gateway.judgeCrunchClose(f.ctx, before, entry, f.state(uid), tt.tests)
			f.must(err)
			if v.Accepted != (tt.tests != nil) {
				t.Fatalf("verdict %+v", v)
			}
			tt.meanwhile(f, uid)
			stage := f.entry(uid).Stage
			_, stale, err := f.gateway.applyCrunchClose(f.ctx, before, entry, v)
			f.must(err)
			if got, now := f.state(uid).Status, f.entry(uid).Stage; !stale || got != tt.wantStatus || now != stage {
				t.Errorf("stale %v, Issue %s, entry %s after %s", stale, got, now, stage)
			}
		})
	}
}

func TestACrunchMachineThatSleepsInTheMiddleOfADriveWakesToARunningRun(t *testing.T) {
	for name, tt := range map[string]struct {
		address bool
		stop    bool
	}{
		"no command":            {address: true},
		"no message gets there": {},
		"stopping":              {address: true, stop: true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newDriveHost(t)
			uid := h.issue("Worked", 1)
			h.begin()
			h.take(uid, model.CrunchBegin{})
			if !tt.address {
				h.edit(func(r *model.CrunchRun) error { r.LeadAddress = ""; return nil })
			}
			drive := func() {
				run(t, h.gateway, model.DriveCrunch{Workspace: h.workspace, Headless: true, HostLoadedAt: time.Unix(1, 0)})
			}
			// A close that waits to be accepted keeps a stopping run for as long as its lead is heard.
			if tt.stop {
				h.agentClose(uid)
				drive()
				h.edit(func(r *model.CrunchRun) error { return r.Stop() })
			}
			h.idle()
			drive()
			h.later(3 * time.Minute)
			var asleep sync.Once
			// The first read of an Issue comes after the drive has begun.
			hook := func(_ http.ResponseWriter, r *http.Request) bool {
				if strings.Contains(r.URL.Path, "/issues/") {
					asleep.Do(func() { h.slept(2 * time.Hour) })
				}
				return false
			}
			h.kata.intercept.Store(&hook)
			drive()
			h.kata.intercept.Store(nil)
			if h.ended() {
				t.Fatal("ended")
			}
			want := model.CrunchRunning
			if tt.stop {
				want = model.CrunchStopping
			}
			if got := h.record(); got.State != want || got.Unheard != "" {
				t.Fatalf("after the drive slept: %s %s %q", got.State, got.Pause, got.Unheard)
			}
		})
	}
}

func TestACrunchCloseThatChangedWhileTheEndJudgedItKeepsTheRun(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref, entry := f.started("One", model.CrunchAgentCloses)
	f.closeUntested(uid, f.work(entry, "one.txt"))
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref, Tests: []string{"go test"}})
	f.reopen(uid)
	f.closeUntested(uid, f.work(entry, "two.txt"))
	// Closed a third time once the second close has been read.
	var read atomic.Bool
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/issues/"+uid) {
			read.Store(true)
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	var once sync.Once
	now := f.gateway.now
	f.gateway.now = func() time.Time {
		if read.Load() {
			once.Do(func() {
				f.kata.intercept.Store(nil)
				f.reopen(uid)
				f.closeByPerson(uid)
			})
		}
		return now()
	}
	_, ended, err := f.gateway.endCrunch(f.ctx, f.run, crunchEnd{})
	f.must(err)
	if ended {
		t.Fatal("ended with the last close not judged")
	}
}

func TestACrunchLeadIsToldThatAnotherLookAcceptedTheCloseItJudged(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref, entry := f.started("One", model.CrunchAgentCloses)
	f.closeUntested(uid, f.work(entry, "one.txt"))
	closed := f.state(uid).ClosedAt
	var once sync.Once
	hook := func(_ http.ResponseWriter, _ *http.Request) bool {
		once.Do(func() {
			f.change(func(r *model.CrunchRun) {
				f.must(r.Close(uid, "", "", closed))
				r.SawClose(uid, closed)
			})
		})
		return false
	}
	f.kata.intercept.Store(&hook)
	f.refused(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref},
		ref+" had its close accepted by another look while this one judged it, so nothing was done: run the command again")
	f.kata.intercept.Store(nil)
}

func TestACrunchDependentSaysWhyABlockerOfAnotherProjectCannotBeChecked(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{})
	f.change(func(r *model.CrunchRun) { r.Flags.PR = false })
	git(t, f.repo, "checkout", "-q", "-b", "elsewhere")
	git(t, f.repo, "commit", "-q", "--allow-empty", "-m", "work")
	sha := gitOutput(t, f.repo, "rev-parse", "HEAD")
	git(t, f.repo, "checkout", "-q", f.base)
	dependent := f.add("Dependent")
	workspace, other := project(t, f.gateway, "other")
	blocker := createIssue(t, f.gateway, workspace, other, "Foreign blocker")
	f.link(other.ID, blocker, g.CreateLinkRequestBodyTypeBlocks, dependent)
	f.must(f.client.MarkCrunchFinished(f.ctx, blocker, "tester", CrunchMark{Commit: sha, Branch: "elsewhere", Checkout: f.repo, At: time.Now(), Closed: true}))
	f.must(f.client.patchCrunch(f.ctx, blocker, "tester", map[string]any{model.WorkPRURLKey: "https://github.com/o/r/pull/3"}))
	f.must(f.client.CloseCrunchIssue(f.ctx, blocker, "tester", []model.CloseEvidence{{Kind: model.EvidenceCommit, Value: sha}}))
	f.gh.loggedOut = true

	// Its wait is said once it is prepared and could be started.
	f.change(func(r *model.CrunchRun) { f.must(r.Prepare(dependent, "demo#d", "Dependent", []string{"a"}, nil)) })
	runs, err := ReadCrunchRuns(f.file)
	f.must(err)
	issues, err := f.gateway.crunchIssues(f.ctx, runs[0])
	f.must(err)
	plan := model.PlanCrunch(runs[0], issues)
	var why string
	for _, w := range plan.Waiting {
		if w.UID == dependent {
			why = w.Why
		}
	}
	if !strings.Contains(why, "to be merged (`gh` cannot tell whether it is: ") || !strings.Contains(why, "gh auth login") {
		t.Errorf("why %q, plan %+v", why, plan)
	}
}

// The note of a silent lead outlives a sleep; a wait the lead begins while the end is under way takes it back.
func TestACrunchWaitBegunWhileAStoppedRunEndsKeepsIt(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Read", 1)
	h.begin()
	h.take(uid, model.CrunchBegin{})
	h.agentDrops(uid, "crunch-read")
	h.drive(h.gateway)
	h.edit(func(r *model.CrunchRun) error {
		if err := r.Stop(); err != nil {
			return err
		}
		r.Unheard = "It ran no command for 30 minutes after a message reached it."
		return nil
	})
	// The wait arrives once the drive has read the record, while it asks about the run's own Issue.
	own := "/issues/" + h.record().IssueUID
	var once sync.Once
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, own) {
			once.Do(func() {
				h.edit(func(r *model.CrunchRun) error { r.Waits(h.clock(), true); return nil })
			})
		}
		return false
	}
	h.kata.intercept.Store(&hook)
	h.drive(h.gateway)
	h.kata.intercept.Store(nil)
	if h.ended() {
		t.Fatal("ended while its lead waits on a form")
	}
}
