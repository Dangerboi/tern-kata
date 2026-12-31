package model

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"
)

var crunchNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// crunchRunAt is a running run with one Issue "a" at stage, none when stage is empty.
func crunchRunAt(stage CrunchStage) *CrunchRun {
	r := &CrunchRun{State: CrunchRunning}
	if stage != "" {
		r.Issues = []CrunchIssue{{UID: "a", Ref: "p#a", Stage: stage}}
	}
	return r
}

func isMoveError(err error) bool {
	var move *CrunchMoveError
	return errors.As(err, &move) && move.Reason != ""
}

func TestEachCrunchMoveLeavesOnlyItsStages(t *testing.T) {
	all := []CrunchStage{"", CrunchPrepared, CrunchClaiming, CrunchWorking, CrunchAside, CrunchClosed, CrunchHanded, CrunchSkipped, CrunchPassed}
	held := []CrunchStage{CrunchClaiming, CrunchWorking, CrunchAside}
	for name, move := range map[string]struct {
		allowed []CrunchStage
		do      func(*CrunchRun) error
		to      CrunchStage
	}{
		"prepare":   {[]CrunchStage{"", CrunchPrepared}, func(r *CrunchRun) error { return r.Prepare("a", "p#a", "t", nil, nil) }, CrunchPrepared},
		"claim":     {[]CrunchStage{CrunchPrepared}, func(r *CrunchRun) error { return r.Claim("a") }, CrunchClaiming},
		"unclaim":   {[]CrunchStage{CrunchClaiming}, func(r *CrunchRun) error { return r.Unclaim("a") }, CrunchPrepared},
		"begin":     {[]CrunchStage{CrunchClaiming, CrunchAside}, func(r *CrunchRun) error { return r.Begin("a", CrunchBegin{}, crunchNow) }, CrunchWorking},
		"close":     {append([]CrunchStage{CrunchPrepared}, held...), func(r *CrunchRun) error { return r.Close("a", "c1", "", crunchNow) }, CrunchClosed},
		"hand over": {held, func(r *CrunchRun) error { return r.HandOver("a", "why", "c1", true, crunchNow) }, CrunchHanded},
		"pass":      {append([]CrunchStage{CrunchPrepared, CrunchClosed}, held...), func(r *CrunchRun) error { return r.Pass("a", crunchNow) }, CrunchPassed},
		"fail":      {held, func(r *CrunchRun) error { _, err := r.Fail("a", "tests", "", crunchNow); return err }, CrunchSkipped},
		"put back": {[]CrunchStage{CrunchClaiming, CrunchWorking}, func(r *CrunchRun) error {
			seen := CrunchIssue{UID: "a"}
			if t := r.Issue("a"); t != nil {
				seen = *t
			}
			return r.PutBack(seen)
		}, CrunchPrepared},
		"reopen": {append([]CrunchStage{CrunchClosed}, held...), func(r *CrunchRun) error { return r.Reopen("a", "why", crunchNow) }, CrunchWorking}, "hold": {[]CrunchStage{CrunchPrepared, CrunchClaiming, CrunchWorking, CrunchAside}, func(r *CrunchRun) error { return r.Hold("a", nil) }, ""},
		"question": {[]CrunchStage{"", CrunchPrepared, CrunchWorking, CrunchAside}, func(r *CrunchRun) error {
			_, err := r.AddQuestion(CrunchQuestion{IssueUID: "a"})
			return err
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			for _, stage := range all {
				r := crunchRunAt(stage)
				before := slices.Clone(r.Issues)
				err := move.do(r)
				if !slices.Contains(move.allowed, stage) {
					if !isMoveError(err) || !reflect.DeepEqual(r.Issues, before) || len(r.Questions) != 0 {
						t.Errorf("from %q: err %v, issues %+v; want a refusal that changes nothing", stage, err, r.Issues)
					}
					continue
				}
				if err != nil {
					t.Errorf("from %q: %v", stage, err)
					continue
				}
				if move.to != "" && r.Issue("a").Stage != move.to {
					t.Errorf("from %q: stage %q, want %q", stage, r.Issue("a").Stage, move.to)
				}
			}
		})
	}
}

func TestClaimingAndGoingOnNeedARunningRun(t *testing.T) {
	for _, state := range []CrunchState{CrunchPaused, CrunchStopping} {
		r := crunchRunAt(CrunchPrepared)
		r.State = state
		if err := r.Claim("a"); !isMoveError(err) {
			t.Errorf("%s: claim: %v", state, err)
		}
		r = crunchRunAt(CrunchAside)
		r.State = state
		if err := r.Begin("a", CrunchBegin{}, crunchNow); !isMoveError(err) {
			t.Errorf("%s: begin from aside: %v", state, err)
		}
		r = crunchRunAt(CrunchClaiming)
		r.State = state
		if err := r.Begin("a", CrunchBegin{}, crunchNow); err != nil {
			t.Errorf("%s: a claim already made is taken: %v", state, err)
		}
	}
}

func TestAWorkingIssueWithoutAWorktreeGetsOneOnce(t *testing.T) {
	r := crunchRunAt(CrunchClaiming)
	if err := r.Begin("a", CrunchBegin{}, crunchNow); err != nil {
		t.Fatal(err)
	}
	if err := r.Begin("a", CrunchBegin{Worktree: "/w"}, crunchNow); err != nil {
		t.Fatal(err)
	}
	if err := r.Begin("a", CrunchBegin{Worktree: "/other"}, crunchNow); !isMoveError(err) {
		t.Fatalf("second worktree: %v", err)
	}
	if r.Started != 1 || r.Issue("a").Worktree != "/w" {
		t.Fatalf("started %d, issue %+v", r.Started, r.Issue("a"))
	}
}

func TestGoingOnAfterAQuestionKeepsTheWorkAndDoesNotCountAgain(t *testing.T) {
	r := crunchRunAt(CrunchClaiming)
	verified, set := false, true
	start := CrunchBegin{Worktree: "/w", Branch: "b", Checkout: "/c", Base: "main", Agent: "A", Closer: CrunchRunCloses, Confirmer: "me", VerifyBefore: &verified}
	if err := r.Begin("a", start, crunchNow); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AddQuestion(CrunchQuestion{IssueUID: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Begin("a", CrunchBegin{Agent: "A-2", VerifyBefore: &set}, crunchNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got := r.Issue("a")
	want := CrunchIssue{
		UID: "a", Ref: "p#a", Stage: CrunchWorking, Worktree: "/w", Branch: "b", Checkout: "/c", Base: "main", Agent: "A-2",
		Closer: CrunchRunCloses, Confirmer: "me", VerifyBefore: &verified, StartedAt: &crunchNow,
	}
	if r.Started != 1 || !reflect.DeepEqual(*got, want) {
		t.Fatalf("started %d, issue %+v", r.Started, *got)
	}
}

func TestPreparingAgainKeepsWhatTheIssueIsHeldFor(t *testing.T) {
	r := &CrunchRun{Questions: []CrunchQuestion{{ID: "Q1", State: CrunchWaiting}, {ID: "Q2", State: CrunchUnanswered}}}
	if err := r.Prepare("a", "p#a", "t", []string{"x"}, []string{"Q1"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Prepare("a", "p#a", "t", []string{"y"}, []string{"Q2"}); err != nil {
		t.Fatal(err)
	}
	got := r.Issue("a")
	if !slices.Equal(got.Files, []string{"y"}) || !slices.Equal(got.HeldFor, []string{"Q1", "Q2"}) {
		t.Fatalf("issue %+v", got)
	}
}

func TestHoldingRefusesQuestionsThatNeedNoWaiting(t *testing.T) {
	for _, q := range []string{"Q1", "Q2", "Q9"} {
		r := crunchRunAt(CrunchPrepared)
		r.Questions = []CrunchQuestion{{ID: "Q1", State: CrunchAnswered}, {ID: "Q2", State: CrunchReplaced}}
		if err := r.Hold("a", []string{q}); !isMoveError(err) || len(r.Issue("a").HeldFor) != 0 {
			t.Errorf("%s: %v, held %v", q, err, r.Issue("a").HeldFor)
		}
		if err := r.Prepare("b", "p#b", "t", nil, []string{q}); !isMoveError(err) || r.Issue("b") != nil {
			t.Errorf("%s: prepare: %v", q, err)
		}
	}
}

func TestAReplacingQuestionTakesOverWhatWasHeld(t *testing.T) {
	r := crunchRunAt(CrunchPrepared)
	first, err := r.AddQuestion(CrunchQuestion{IssueUID: "z"})
	if err != nil || first != "Q1" {
		t.Fatalf("%q, %v", first, err)
	}
	if err := r.Hold("a", []string{"Q1"}); err != nil {
		t.Fatal(err)
	}
	second, err := r.AddQuestion(CrunchQuestion{IssueUID: "z", Replaces: "Q1"})
	if err != nil || second != "Q2" {
		t.Fatalf("%q, %v", second, err)
	}
	if r.Question("Q1").State != CrunchReplaced || !slices.Equal(r.Issue("a").HeldFor, []string{"Q2"}) {
		t.Fatalf("questions %+v, held %v", r.Questions, r.Issue("a").HeldFor)
	}
	for _, id := range []string{"Q1", "Q9"} {
		if _, err := r.AddQuestion(CrunchQuestion{IssueUID: "z", Replaces: id}); !isMoveError(err) || len(r.Questions) != 2 {
			t.Errorf("replacing %s again: %v", id, err)
		}
	}
	if err := r.Answer("Q1", "yes"); !isMoveError(err) {
		t.Errorf("answering a replaced question: %v", err)
	}
}

func TestAQuestionIsOverOnlyAfterTwoFormsTheSecondOneLast(t *testing.T) {
	for name, tc := range map[string]struct {
		last []bool
		want CrunchQuestionState
	}{
		"once, last":             {[]bool{true}, CrunchWaiting},
		"twice during the work":  {[]bool{false, false}, CrunchWaiting},
		"twice, the second last": {[]bool{false, true}, CrunchUnanswered},
	} {
		r := &CrunchRun{Questions: []CrunchQuestion{{ID: "Q1", State: CrunchWaiting}, {ID: "Q2", State: CrunchWaiting}}}
		for _, last := range tc.last {
			r.FormShown([]string{"Q1", "Q1"}, last)
		}
		if q := r.Question("Q1"); q.State != tc.want || q.Asked != len(tc.last) || r.Question("Q2").Asked != 0 {
			t.Errorf("%s: %+v", name, r.Questions)
		}
	}
}

func TestAnAnswerIsTakenOnceAndLetsGoOfTheHeldIssues(t *testing.T) {
	r := crunchRunAt(CrunchPrepared)
	r.Questions = []CrunchQuestion{{ID: "Q1", State: CrunchWaiting}, {ID: "Q2", State: CrunchUnanswered}}
	r.Issues[0].HeldFor = []string{"Q1", "Q2"}
	if err := r.Answer("Q1", "  "); !isMoveError(err) {
		t.Fatalf("empty answer: %v", err)
	}
	if err := r.Answer("Q1", "yes"); err != nil {
		t.Fatal(err)
	}
	if err := r.Answer("Q1", "no"); !isMoveError(err) || r.Question("Q1").Answer != "yes" {
		t.Fatalf("second answer: %v, %+v", err, r.Question("Q1"))
	}
	for _, id := range []string{"Q2", "Q9"} {
		if err := r.Answer(id, "yes"); !isMoveError(err) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if !slices.Equal(r.Issue("a").HeldFor, []string{"Q2"}) {
		t.Fatalf("held %v", r.Issue("a").HeldFor)
	}
}

// failOne takes an Issue through claim and work and fails it.
func failOne(t *testing.T, r *CrunchRun, uid, reason string) bool {
	t.Helper()
	r.Issues = append(r.Issues, CrunchIssue{UID: uid, Ref: "p#" + uid, Stage: CrunchWorking, Worktree: "/w/" + uid})
	paused, err := r.Fail(uid, reason, "details", crunchNow)
	if err != nil {
		t.Fatal(err)
	}
	return paused
}

func stagesOf(r *CrunchRun, uids ...string) (out []CrunchStage) {
	for _, uid := range uids {
		out = append(out, r.Issue(uid).Stage)
	}
	return out
}

func TestThreeEqualFailuresInARowPauseAndAreNotTried(t *testing.T) {
	r := &CrunchRun{State: CrunchRunning}
	failOne(t, r, "old", "tests")
	// A success ends the row, so the Issue that failed before it stays skipped.
	r.Issues = append(r.Issues, CrunchIssue{UID: "ok", Stage: CrunchWorking})
	if err := r.Close("ok", "c", "", crunchNow); err != nil {
		t.Fatal(err)
	}
	if failOne(t, r, "a", "tests") || failOne(t, r, "b", "tests") || !failOne(t, r, "c", "tests") {
		t.Fatal("want the third to pause, and only it")
	}
	if r.State != CrunchPaused || r.Pause != CrunchPauseSameFailure || r.PauseNote == "" || r.FailCount != 0 {
		t.Fatalf("run %+v", r)
	}
	want := []CrunchStage{CrunchSkipped, CrunchPrepared, CrunchPrepared, CrunchPrepared}
	if got := stagesOf(r, "old", "a", "b", "c"); !slices.Equal(got, want) {
		t.Fatalf("stages %v", got)
	}
	if a := r.Issue("a"); a.Tried || a.Reason != "" || a.EndedAt != nil || a.Worktree != "/w/a" {
		t.Fatalf("returned issue %+v", a)
	}
	if old := r.Issue("old"); !old.Tried || old.Reason != "tests: details" {
		t.Fatalf("skipped issue %+v", old)
	}
}

func TestAnotherReasonOrAnotherEndingStartsTheRowAgain(t *testing.T) {
	for name, between := range map[string]func(*CrunchRun) error{
		"another reason": func(r *CrunchRun) error { _, err := r.Fail("x", "build", "", crunchNow); return err },
		"closed":         func(r *CrunchRun) error { return r.Close("x", "c", "", crunchNow) },
		"handed over":    func(r *CrunchRun) error { return r.HandOver("x", "why", "", false, crunchNow) },
		"passed":         func(r *CrunchRun) error { return r.Pass("x", crunchNow) },
	} {
		r := &CrunchRun{State: CrunchRunning, Issues: []CrunchIssue{{UID: "x", Stage: CrunchWorking}}}
		failOne(t, r, "a", "tests")
		failOne(t, r, "b", "tests")
		if err := between(r); err != nil {
			t.Fatal(err)
		}
		if failOne(t, r, "c", "tests") || r.State != CrunchRunning {
			t.Errorf("%s: paused", name)
		}
	}
}

func TestAFullRowOnARunThatDoesNotRun(t *testing.T) {
	for state, want := range map[CrunchState]struct {
		paused bool
		stage  CrunchStage
	}{
		CrunchPaused:   {true, CrunchPrepared},
		CrunchStopping: {false, CrunchSkipped},
	} {
		r := &CrunchRun{State: state, Pause: CrunchPauseAsked}
		failOne(t, r, "a", "tests")
		failOne(t, r, "b", "tests")
		if paused := failOne(t, r, "c", "tests"); paused != want.paused || r.Issue("a").Stage != want.stage {
			t.Errorf("%s: paused %v, stage %s", state, paused, r.Issue("a").Stage)
		}
		if r.State != state || r.Pause != CrunchPauseAsked {
			t.Errorf("%s: run is %s, %s", state, r.State, r.Pause)
		}
	}
}

func TestAFailureNeedsAReason(t *testing.T) {
	r := crunchRunAt(CrunchWorking)
	if _, err := r.Fail("a", "", "text", crunchNow); !isMoveError(err) || r.Issue("a").Stage != CrunchWorking {
		t.Fatalf("%v", err)
	}
}

func TestPausingResumingAndStopping(t *testing.T) {
	r := &CrunchRun{State: CrunchRunning}
	if err := r.Resume(); !isMoveError(err) {
		t.Fatalf("resume while running: %v", err)
	}
	if !r.PauseFor(CrunchPauseAsked, "first") || r.PauseFor(CrunchPauseQuota, "second") {
		t.Fatal("want only the first pause to take")
	}
	if r.Pause != CrunchPauseAsked || r.PauseNote != "first" {
		t.Fatalf("run %+v", r)
	}
	r.FailReason, r.FailCount = "tests", 2
	if err := r.Resume(); err != nil || r.State != CrunchRunning || r.Pause != "" || r.PauseNote != "" || r.FailCount != 0 {
		t.Fatalf("resume: %v, %+v", err, r)
	}
	r.PauseFor(CrunchPauseKata, "gone")
	if err := r.Stop(); err != nil || r.State != CrunchStopping || r.Pause != "" {
		t.Fatalf("stop: %v, %+v", err, r)
	}
	if err := r.Stop(); !isMoveError(err) {
		t.Errorf("stop again: %v", err)
	}
	if err := r.Resume(); !isMoveError(err) || r.State != CrunchStopping {
		t.Errorf("resume while stopping: %v", err)
	}
	if r.PauseFor(CrunchPauseAsked, "") || r.State != CrunchStopping {
		t.Error("a stopping run was paused")
	}
}

func TestAReleasedIssueIsSkippedWithoutCountingAsAFailure(t *testing.T) {
	now := time.Unix(1, 0)
	r := CrunchRun{State: CrunchRunning, FailReason: "tests", FailCount: 2, Issues: []CrunchIssue{{UID: "a", Ref: "p#a", Stage: CrunchPrepared}}}
	if err := r.Release("a", "its question has no answer", now); err != nil {
		t.Fatal(err)
	}
	got := r.Issue("a")
	if got.Stage != CrunchSkipped || got.Tried || got.Reason != "its question has no answer" || r.FailCount != 2 {
		t.Errorf("released issue = %+v with %d failures, want skipped, untried, the failures as they were", got, r.FailCount)
	}
	if err := r.Release("a", "again", now); err == nil {
		t.Error("releasing an ended issue was allowed")
	}
}

func TestAClaimChecksAgainWhatMayHaveBeenRecordedSinceThePlan(t *testing.T) {
	for name, change := range map[string]func(r *CrunchRun){
		"a question about it": func(r *CrunchRun) {
			r.Questions = []CrunchQuestion{{ID: "Q1", IssueUID: "a", State: CrunchWaiting}}
		},
		"held for a question": func(r *CrunchRun) {
			r.Questions = []CrunchQuestion{{ID: "Q1", IssueUID: "b", State: CrunchUnanswered}}
			r.Issues[0].HeldFor = []string{"Q1"}
		},
		"as many at once as allowed": func(r *CrunchRun) {
			r.Flags.Parallel = 1
			r.Issues = append(r.Issues, CrunchIssue{UID: "b", Stage: CrunchWorking})
		},
		"the limit taken by a claim under way": func(r *CrunchRun) {
			r.Flags.Limit = 2
			r.Started = 1
			r.Issues = append(r.Issues, CrunchIssue{UID: "b", Stage: CrunchClaiming})
		},
	} {
		r := crunchRunAt(CrunchPrepared)
		change(r)
		if err := r.Claim("a"); !isMoveError(err) || r.Issue("a").Stage != CrunchPrepared {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPuttingAnUntouchedIssueBackGivesItsPlaceUnderTheLimitBack(t *testing.T) {
	r := crunchRunAt(CrunchClaiming)
	if err := r.Begin("a", CrunchBegin{Worktree: "tree"}, crunchNow); err != nil {
		t.Fatal(err)
	}
	if err := r.PutBack(*r.Issue("a")); err != nil || r.Started != 0 || r.Issue("a").StartedAt != nil || r.Issue("a").Tried {
		t.Fatalf("put back: %v, started %d, %+v", err, r.Started, r.Issue("a"))
	}
}
