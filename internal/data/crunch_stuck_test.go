package data

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// stuckFixture is a led run with one started Issue and a clock the test moves.
type stuckFixture struct {
	leadFixture
	uid, ref string
	issue    model.CrunchIssue
	clock    time.Time
}

func newStuckFixture(t *testing.T) *stuckFixture {
	t.Helper()
	f := &stuckFixture{leadFixture: newLeadFixture(t, model.CrunchFlags{}), clock: time.Now().UTC().Truncate(time.Second)}
	f.gateway.now = func() time.Time { return f.clock }
	f.uid, f.ref, f.issue = f.started("work", model.CrunchRunCloses)
	return f
}

func (f *stuckFixture) record() model.CrunchRun {
	f.t.Helper()
	runs, err := ReadCrunchRuns(f.file)
	f.must(err)
	return runs[0]
}

// look moves the clock on by after and lets the drive look; it returns how many looks in a row found nothing new.
func (f *stuckFixture) look(after time.Duration) int {
	f.t.Helper()
	f.clock = f.clock.Add(after)
	_, err := f.gateway.lookAtCrunch(f.ctx, f.file, f.record())
	f.must(err)
	return f.entry(f.uid).Progress.Still
}

func (f *stuckFixture) stuck() {
	f.t.Helper()
	f.look(0)
	f.look(model.CrunchLookEvery)
	if still := f.look(model.CrunchLookEvery); still != 2 {
		f.t.Fatalf("still %d after two looks without progress", still)
	}
}

func TestEachSignOfWorkKeepsACrunchAgentUnstuck(t *testing.T) {
	f := newStuckFixture(t)
	write := func(body string) {
		f.must(os.WriteFile(filepath.Join(f.issue.Worktree, "draft.txt"), []byte(body), 0o600))
	}
	signs := []struct {
		name string
		do   func()
	}{
		{"a new file", func() { write("one") }},
		{"a change to a changed file", func() { write("one and two") }},
		{"a commit", func() { f.work(f.issue, "draft.txt") }},
		{"a comment", func() {
			_, err := f.client.CommentCrunch(f.ctx, "run", f.uid, "tester", "half way")
			f.must(err)
		}},
		{"activity", func() { f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadActivity, Agent: f.issue.Agent}) }},
	}
	f.look(0)
	for _, sign := range signs {
		f.look(model.CrunchLookEvery)
		sign.do()
		if still := f.look(model.CrunchLookEvery); still != 0 {
			t.Errorf("%s: still %d", sign.name, still)
		}
	}
}

func TestAStuckCrunchAgentIsRecoveredOnceAndThenHandedOver(t *testing.T) {
	// The extension reports nothing here: commits, files and comments alone judge the agent.
	f := newStuckFixture(t)
	f.stuck()
	recoverCall := model.CrunchLeadCall{Verb: model.CrunchLeadRecover, Ref: f.ref}
	next := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if !strings.Contains(next, "history://"+f.issue.Agent) || !strings.Contains(next, "crunch-lead recover "+f.ref) {
		t.Fatalf("next:\n%s", next)
	}
	text := f.ok(recoverCall)
	if !strings.Contains(text, "agent://"+f.issue.Agent) || !strings.Contains(text, f.issue.Branch) {
		t.Fatalf("recover:\n%s", text)
	}
	f.stuck()
	next = f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if !strings.Contains(next, "crunch-lead hand-over "+f.ref) || strings.Contains(next, "crunch-lead recover") {
		t.Fatalf("next after the recovery:\n%s", next)
	}
	f.refused(recoverCall, "one recovery")
}

func TestACrunchToolCallOf40MinutesIsNotStuck(t *testing.T) {
	f := newStuckFixture(t)
	f.look(0)
	for minute := 1; minute <= 40; minute++ {
		f.clock = f.clock.Add(time.Minute)
		f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadActivity, Agent: f.issue.Agent, Running: true})
		if still := f.look(0); still != 0 {
			t.Fatalf("minute %d: still %d", minute, still)
		}
	}
}

func TestCrunchActivityIsNotTheLeadBeingThere(t *testing.T) {
	f := newStuckFixture(t)
	seen := *f.record().LeadSeen
	f.clock = f.clock.Add(time.Hour)
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadActivity, Agent: f.issue.Agent})
	first := f.clock
	f.clock = f.clock.Add(30 * time.Second)
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadActivity, Agent: f.issue.Agent})
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadActivity, Agent: "Crunch-none"})
	if got := f.entry(f.uid).Progress.ActiveAt; got == nil || !got.Equal(first) || !f.record().LeadSeen.Equal(seen) {
		t.Fatalf("active at %v, lead seen %v", got, f.record().LeadSeen)
	}
}

func TestAPausedCrunchRunIsNotLookedAtAndASleepDoesNotCount(t *testing.T) {
	f := newStuckFixture(t)
	f.stuck()
	f.change(func(r *model.CrunchRun) { r.PauseFor(model.CrunchPauseAsked, "") })
	looked := *f.entry(f.uid).Progress.LookedAt
	f.look(model.CrunchLookEvery)
	if got := f.entry(f.uid).Progress.LookedAt; !got.Equal(looked) {
		t.Fatalf("looked at a paused run at %v", got)
	}
	f.change(func(r *model.CrunchRun) {
		if err := r.Resume(); err != nil {
			t.Fatal(err)
		}
	})
	if f.look(0) != 0 || f.look(model.CrunchLookEvery) != 1 {
		t.Fatal("the marks were not taken anew")
	}
	if still := f.look(model.CrunchLookGap + time.Minute); still != 0 {
		t.Fatalf("still %d after a sleep", still)
	}
}

func TestCrunchStateTellsACompactedLeadToCheckItsSubagents(t *testing.T) {
	f := newStuckFixture(t)
	state := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadState})
	if !strings.Contains(state, "history://") || !strings.Contains(state, f.issue.Agent) || !strings.Contains(state, f.issue.Worktree) {
		t.Fatalf("state:\n%s", state)
	}
	f.change(func(r *model.CrunchRun) { r.LeadBlock = "9" })
	state = f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadState})
	if !strings.Contains(state, "earlier lead stopped") {
		t.Fatalf("state for a new lead:\n%s", state)
	}
}

func TestOnlyAStuckCrunchAgentIsRecovered(t *testing.T) {
	f := newStuckFixture(t)
	f.look(0)
	f.refused(model.CrunchLeadCall{Verb: model.CrunchLeadRecover, Ref: f.ref}, "not stuck")
	if kept := f.entry(f.uid); kept.Recovered() {
		t.Fatal("the one recovery was used up")
	}
}
