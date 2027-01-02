package data

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
)

// openRunIssues counts the open run Issues of the Project.
func (h *driveHost) openRunIssues() (open int) {
	h.t.Helper()
	h.kataCall(func(ctx context.Context, c *Client) error {
		found, err := c.CrunchCandidates(ctx, h.project.ID, nil)
		for _, candidate := range found {
			if candidate.RunIssue {
				open++
			}
		}
		return err
	})
	return open
}

func TestStartingCrunchRecordsTheRunAndItsLead(t *testing.T) {
	h := newDriveHost(t)
	got := h.begin()
	record := h.record()
	if record.LeadBlock != got.Lead.Block || record.LeadAddress != "dana/omp-"+got.Lead.Block || record.LeadTeammate != "omp-"+got.Lead.Block ||
		record.State != model.CrunchRunning || record.IssueUID != got.Lead.IssueUID || record.Checkout != h.workspace || len(got.Runs) != 1 {
		t.Fatalf("record %+v, answer %+v", record, got)
	}
	if h.state(record.IssueUID).Status != "open" {
		t.Fatal("the run's Issue is not open")
	}
	ran := h.runCount()
	stale := h.startCmd()
	stale.Connection = 3
	if got := as[model.CrunchStarted](t, run(t, h.gateway, stale)); got.Err == nil || got.Connection != 3 {
		t.Errorf("a start on a connection left behind: %+v", got)
	}
	again := as[model.CrunchStarted](t, run(t, h.gateway, h.startCmd()))
	if again.Err != nil || again.Existing == nil || again.Existing.IssueUID != record.IssueUID || h.runCount() != ran {
		t.Fatalf("a second run: %+v", again)
	}
	if open := h.openRunIssues(); open != 1 {
		t.Fatalf("%d run Issues", open)
	}
}

func TestCrunchStartRefusals(t *testing.T) {
	h := newDriveHost(t)
	for name, change := range map[string]func(*model.StartCrunch){
		"a split without a Pane": func(c *model.StartCrunch) { c.PaneBlock = "" },
		"no actor":               func(c *model.StartCrunch) { c.Actor = "" },
		"nothing to resume":      func(c *model.StartCrunch) { c.Resume = true },
	} {
		cmd := h.startCmd()
		change(&cmd)
		if got := as[model.CrunchStarted](t, run(t, h.gateway, cmd)); got.Err == nil {
			t.Errorf("%s started: %+v", name, got)
		}
	}
	if _, err := os.Stat(h.runsFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("crunch.json was written: %v", err)
	}
	if open := h.openRunIssues(); open != 0 || h.runCount() != 0 {
		t.Fatalf("%d run Issues, %d blocks", open, h.runCount())
	}
}

func TestAFailedCrunchLeadStartLeavesNoRunBehind(t *testing.T) {
	h := newDriveHost(t)
	inner := h.gateway.runTern
	h.gateway.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "split" {
			return nil, errors.New("tern: no such pane")
		}
		return inner(ctx, args)
	}
	got := as[model.CrunchStarted](t, run(t, h.gateway, h.startCmd()))
	if got.Err == nil || len(got.Runs) != 0 {
		t.Fatalf("start %+v", got)
	}
	if open := h.openRunIssues(); open != 0 {
		t.Fatal("the run's Issue stayed open")
	}
}

func TestResumingCrunchKeepsALivingLeadAndTellsIt(t *testing.T) {
	h := newDriveHost(t)
	first := h.begin()
	record := h.record()
	pause := model.SetCrunchState{Workspace: h.workspace, IssueUID: record.IssueUID, IssueRef: record.IssueRef}
	if got := as[model.CrunchStateSet](t, run(t, h.gateway, pause)); got.Err != nil || h.record().Pause != model.CrunchPauseAsked {
		t.Fatalf("pause %+v", got)
	}
	ran := h.runCount()
	cmd := h.startCmd()
	cmd.Resume = true
	got := as[model.CrunchStarted](t, run(t, h.gateway, cmd))
	if got.Err != nil || !got.Resumed || got.Lead.Block != first.Lead.Block || h.runCount() != ran || h.record().State != model.CrunchRunning {
		t.Fatalf("resume %+v", got)
	}
	if message := h.message(h.record()); !strings.Contains(message, "running again") {
		t.Fatalf("the lead was told %q", message)
	}
}

// The person switches daemons once the run's Issue is made: the start has written something, so it must not read as not sent.
func TestACrunchStartOvertakenByASwitchAfterItsIssueWasMadeFailed(t *testing.T) {
	h := newDriveHost(t)
	h.issue("Work", 1)
	h.gateway.mu.Lock()
	asked := h.gateway.connection
	h.gateway.mu.Unlock()
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/issues") {
			h.gateway.mu.Lock()
			h.gateway.connection = asked + 1
			h.gateway.mu.Unlock()
		}
		return false
	}
	h.kata.intercept.Store(&hook)
	cmd := h.startCmd()
	cmd.Connection = asked
	got := as[model.CrunchStarted](t, run(t, h.gateway, cmd))
	h.kata.intercept.Store(nil)
	if got.Err == nil || got.NotSent || !strings.Contains(got.Err.Error(), "was made, but no run started on it") {
		t.Fatalf("start %+v", got)
	}
}

func TestResumingCrunchStartsANewLeadOnTheSameRun(t *testing.T) {
	h := newDriveHost(t)
	first := h.begin()
	h.edit(func(r *model.CrunchRun) error {
		r.PauseFor(model.CrunchPauseKata, "down")
		return nil
	})
	h.setLs("7")
	cmd := h.startCmd()
	cmd.Resume = true
	got := as[model.CrunchStarted](t, run(t, h.gateway, cmd))
	record := h.record()
	if got.Err != nil || !got.Resumed || got.Lead.Block == first.Lead.Block || record.LeadBlock != got.Lead.Block ||
		record.IssueUID != first.Run.IssueUID || record.State != model.CrunchRunning || record.Pause != "" {
		t.Fatalf("resume %+v, record %+v", got, record)
	}
}

func TestPreviewingCrunchWritesNothing(t *testing.T) {
	h := newDriveHost(t)
	urgent := h.issue("Urgent", 1)
	got := as[model.CrunchPreviewed](t, run(t, h.gateway, model.PreviewCrunch{Workspace: h.workspace, ProjectID: h.project.ID}))
	if got.Err != nil || !slices.ContainsFunc(got.Plan.Prepare, func(c model.CrunchCandidate) bool { return c.UID == urgent }) {
		t.Fatalf("preview %+v", got)
	}
	if _, err := os.Stat(h.runsFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("crunch.json was written: %v", err)
	}
	if open := h.openRunIssues(); open != 0 || h.runCount() != 0 {
		t.Fatalf("%d run Issues, %d blocks", open, h.runCount())
	}
}

// The run records the lead's program and says at the start what that lead works without.
func TestStartingCrunchWithAnotherProgramRecordsItAndSaysWhatIsMissing(t *testing.T) {
	h := newDriveHost(t)
	dirs, err := h.gateway.workerDirs()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirs.Config, AgentConfigFile), []byte("command = [\"claude\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := h.begin()
	if record := h.record(); record.Program() != program.Claude || !strings.Contains(got.Note, program.Claude.Missing(program.TimesQuestions)) {
		t.Errorf("program %q, note %q", record.Program(), got.Note)
	}
}

// Every Crunch command asked on a daemon connection the Pane has left writes nothing, and its answer says so to the model.
func TestCrunchCommandsOfAConnectionLeftBehindAreNotSent(t *testing.T) {
	h := newDriveHost(t)
	run1 := h.begin().Run
	before, ran := h.record(), h.runCount()
	start := h.startCmd()
	start.Connection = 3
	for _, cmd := range []model.Cmd{
		start,
		model.SetCrunchState{Connection: 3, Workspace: h.workspace, IssueUID: run1.IssueUID, IssueRef: run1.IssueRef},
		model.AnswerCrunch{Connection: 3, Workspace: h.workspace, RunUID: run1.IssueUID, Actor: run1.Actor, Kind: model.CrunchAnswerPutOff, QuestionID: "Q1"},
		model.DriveCrunch{Connection: 3, Workspace: h.workspace, Actor: run1.Actor},
	} {
		answer := reflect.ValueOf(run(t, h.gateway, cmd))
		failure, _ := answer.FieldByName("Err").Interface().(error)
		if answer.FieldByName("Connection").Int() != 3 || !answer.FieldByName("NotSent").Bool() || !errors.Is(failure, errStaleConnection) {
			t.Errorf("%T: %+v", cmd, answer.Interface())
		}
	}
	for _, cmd := range []model.Cmd{model.LoadCrunch{Connection: 3, Workspace: h.workspace}, model.PreviewCrunch{Connection: 3, Workspace: h.workspace, ProjectID: h.project.ID}} {
		if answer := reflect.ValueOf(run(t, h.gateway, cmd)); answer.FieldByName("Connection").Int() != 3 {
			t.Errorf("%T: %+v", cmd, answer.Interface())
		}
	}
	if after := h.record(); !reflect.DeepEqual(after, before) || h.runCount() != ran {
		t.Errorf("record %+v, was %+v", after, before)
	}
}

func TestTheEarlierRunsOfAProjectAreReadOnceItHasNoneOn(t *testing.T) {
	h := newDriveHost(t)
	load := func() model.CrunchLoaded {
		return as[model.CrunchLoaded](t, run(t, h.gateway, model.LoadCrunch{Workspace: h.workspace, ProjectID: h.project.ID}))
	}
	if got := load(); got.EarlierOf != h.project.ID || len(got.Earlier) != 0 || got.EarlierErr != nil {
		t.Fatalf("before any run: %+v", got)
	}
	h.issue("Work", 1)
	var uids []string
	for range 2 {
		uids = append([]string{h.begin().Run.IssueUID}, uids...)
		if got := load(); got.EarlierOf != 0 {
			t.Errorf("while a run is on: earlier runs of %d were read", got.EarlierOf)
		}
		record := h.record()
		ended := as[model.CrunchStateSet](t, run(t, h.gateway, model.SetCrunchState{Workspace: h.workspace, IssueUID: record.IssueUID, IssueRef: record.IssueRef, Stop: true}))
		if ended.Err != nil || !ended.Ended {
			t.Fatalf("stop %+v", ended)
		}
		h.later(time.Minute)
	}
	got := load()
	if got.EarlierErr != nil || len(got.Earlier) != 2 || got.Earlier[0].UID != uids[0] || got.Earlier[1].UID != uids[1] || got.Earlier[0].Ended.IsZero() {
		t.Errorf("earlier %+v (%v), want %v", got.Earlier, got.EarlierErr, uids)
	}
}

func TestAPreviewOfAProjectWithNoKnownFolderIsRefusedLikeItsStart(t *testing.T) {
	h := newDriveHost(t)
	h.issue("Work", 1)
	if err := os.Remove(filepath.Join(h.dirs.Config, AgentConfigFile)); err != nil {
		t.Fatal(err)
	}
	previewed := as[model.CrunchPreviewed](t, run(t, h.gateway, model.PreviewCrunch{ProjectID: h.project.ID}))
	cmd := h.startCmd()
	cmd.Workspace = ""
	started := as[model.CrunchStarted](t, run(t, h.gateway, cmd))
	if !errors.Is(previewed.Err, model.ErrNoProjectFolder) || !errors.Is(started.Err, model.ErrNoProjectFolder) {
		t.Errorf("preview %v, start %v", previewed.Err, started.Err)
	}
}
