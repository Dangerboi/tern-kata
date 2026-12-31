package data

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func newCrunchFile(t *testing.T, runs ...model.CrunchRun) string {
	t.Helper()
	path := CrunchFile(t.TempDir())
	for _, run := range runs {
		if err := AddCrunchRun(path, run); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestAMissingCrunchFileIsNoRuns(t *testing.T) {
	path := newCrunchFile(t)
	runs, err := ReadCrunchRuns(path)
	if err != nil || len(runs) != 0 {
		t.Fatalf("%v, %v", runs, err)
	}
	if _, err := UpdateCrunchRun(path, "u", func(*model.CrunchRun) error { return nil }); !errors.Is(err, ErrNoCrunchRun) {
		t.Fatalf("update: %v", err)
	}
	if _, removed, err := RemoveCrunchRun(path, "u"); err != nil || removed {
		t.Fatalf("remove: %v, %v", removed, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("something was written: %v", err)
	}
}

func TestAProjectHasOneCrunchRun(t *testing.T) {
	first := model.CrunchRun{IssueUID: "u1", IssueRef: "p#1", ProjectID: 1, State: model.CrunchRunning, DaemonUID: "d1"}
	for name, tc := range map[string]struct {
		run     model.CrunchRun
		refused bool
	}{
		"same project":            {model.CrunchRun{IssueUID: "u2", ProjectID: 1, DaemonUID: "d1"}, true},
		"same project, no daemon": {model.CrunchRun{IssueUID: "u2", ProjectID: 1}, true},
		"another project":         {model.CrunchRun{IssueUID: "u2", ProjectID: 2, DaemonUID: "d1"}, false},
		"another daemon":          {model.CrunchRun{IssueUID: "u2", ProjectID: 1, DaemonUID: "d2"}, false},
	} {
		path := newCrunchFile(t, first)
		err := AddCrunchRun(path, tc.run)
		var exists *CrunchRunExistsError
		if errors.As(err, &exists) != tc.refused || (tc.refused && exists.Run.IssueRef != "p#1") || (!tc.refused && err != nil) {
			t.Errorf("%s: %v", name, err)
		}
		want := 2
		if tc.refused {
			want = 1
		}
		if runs, _ := ReadCrunchRuns(path); len(runs) != want {
			t.Errorf("%s: %d runs", name, len(runs))
		}
	}
}

func TestAFailingCrunchChangeWritesNothing(t *testing.T) {
	path := newCrunchFile(t, model.CrunchRun{IssueUID: "u", State: model.CrunchRunning})
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = UpdateCrunchRun(path, "u", func(r *model.CrunchRun) error {
		r.Started = 5
		return r.Resume()
	})
	var move *model.CrunchMoveError
	if !errors.As(err, &move) {
		t.Fatalf("err %v", err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatalf("written: %s", after)
	}
}

func TestCrunchFieldsThisBinaryDoesNotKnowSurviveARewrite(t *testing.T) {
	path := newCrunchFile(t)
	written := `{"later":1,"runs":[{"issue_uid":"u","later":2,"state":"running",
		"issues":[{"uid":"a","stage":"prepared","later":3}],"questions":[{"id":"Q1","state":"waiting","later":4}]}]}`
	if err := os.WriteFile(path, []byte(written), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateCrunchRun(path, "u", func(r *model.CrunchRun) error { return r.Claim("a") }); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Later int
		Runs  []struct {
			Later     int
			Issues    []struct{ Later int }
			Questions []struct{ Later int }
		}
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Later != 1 || doc.Runs[0].Later != 2 || doc.Runs[0].Issues[0].Later != 3 || doc.Runs[0].Questions[0].Later != 4 {
		t.Fatalf("%s", raw)
	}
}

func TestConcurrentCrunchUpdatesLoseNothing(t *testing.T) {
	path := newCrunchFile(t, model.CrunchRun{IssueUID: "u"}, model.CrunchRun{IssueUID: "v", ProjectID: 2})
	var wg sync.WaitGroup
	for i := range 8 {
		uid := []string{"u", "v"}[i%2]
		wg.Go(func() {
			_, err := UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
				_, err := r.AddQuestion(model.CrunchQuestion{IssueUID: strconv.Itoa(i)})
				return err
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	runs, err := ReadCrunchRuns(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range runs {
		if len(run.Questions) != 4 || run.Question("Q4") == nil {
			t.Errorf("%s: %+v", run.IssueUID, run.Questions)
		}
	}
}

func TestOneOfSeveralCallersDoesACrunchMove(t *testing.T) {
	path := newCrunchFile(t, model.CrunchRun{
		IssueUID: "u", State: model.CrunchRunning, Issues: []model.CrunchIssue{{UID: "a", Stage: model.CrunchPrepared}},
	})
	var claimed, refused, removed atomic.Int32
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			_, err := UpdateCrunchRun(path, "u", func(r *model.CrunchRun) error { return r.Claim("a") })
			var move *model.CrunchMoveError
			switch {
			case err == nil:
				claimed.Add(1)
			case errors.As(err, &move):
				refused.Add(1)
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for range 6 {
		wg.Go(func() {
			run, ok, err := RemoveCrunchRun(path, "u")
			if err != nil {
				t.Error(err)
			}
			if ok && run.IssueUID == "u" {
				removed.Add(1)
			}
		})
	}
	wg.Wait()
	if claimed.Load() != 1 || refused.Load() != 5 || removed.Load() != 1 {
		t.Fatalf("claimed %d, refused %d, removed %d", claimed.Load(), refused.Load(), removed.Load())
	}
}

func TestCrunchHoldsTheWorktreesOfHeldIssues(t *testing.T) {
	tree := filepath.Join(t.TempDir(), "tree")
	if err := os.Mkdir(tree, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(tree, link); err != nil {
		t.Fatal(err)
	}
	for stage, want := range map[model.CrunchStage]bool{
		model.CrunchPrepared: false, model.CrunchClaiming: true, model.CrunchWorking: true, model.CrunchAside: true,
		model.CrunchClosed: false, model.CrunchHanded: false, model.CrunchSkipped: false, model.CrunchPassed: false,
	} {
		state := t.TempDir()
		run := model.CrunchRun{IssueUID: "u", IssueRef: "p#run", Issues: []model.CrunchIssue{{UID: "a", Stage: stage, Worktree: tree}}}
		if err := AddCrunchRun(CrunchFile(state), run); err != nil {
			t.Fatal(err)
		}
		for _, dir := range []string{tree, tree + "/", link} {
			ref, held := crunchHolds(state, dir)
			if held != want || (want && ref != "p#run") {
				t.Errorf("%s at %s: %q, %v", stage, dir, ref, held)
			}
		}
		if _, held := crunchHolds(state, filepath.Dir(tree)); held {
			t.Errorf("%s: the parent folder is held", stage)
		}
	}
}

func TestAnUnreadableCrunchFileHoldsEveryWorktree(t *testing.T) {
	state := t.TempDir()
	if err := os.WriteFile(CrunchFile(state), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ref, held := crunchHolds(state, "/anywhere"); !held || ref != "" {
		t.Fatalf("%q, %v", ref, held)
	}
}

func TestAWorktreeCleanupUnderAnUnreadableCrunchFileIsKeptForLater(t *testing.T) {
	h := newHeadlessHost(t, 0)
	e := model.AgentEntry{Branch: "work", Worktree: filepath.Join(t.TempDir(), "work")}
	recordLeaving(h.dirs.State, e)
	if err := os.WriteFile(CrunchFile(h.dirs.State), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.gateway.removeFinishedWorktree(t.Context(), h.dirs.State, e, nil)
	if _, err := os.Stat(leavingRecordFile(h.dirs.State, e)); err != nil {
		t.Fatal("the cleanup was dropped, so it is not retried once the file is repaired:", err)
	}
}
