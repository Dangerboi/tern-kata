package data

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.kenn.io/kata/pkg/client"
	gen "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// driveHost is a headless host with a Crunch run to drive: its Tern lists the blocks the test names.
type driveHost struct{ *headlessHost }

func newDriveHost(t *testing.T) *driveHost {
	t.Helper()
	h := &driveHost{newHeadlessHost(t, 0)}
	h.setLs("7")
	return h
}

func (h *driveHost) runsFile() string { return CrunchFile(h.dirs.State) }

func (h *driveHost) issue(title string, priority int64) string {
	h.t.Helper()
	created := as[model.IssueCreated](h.t, run(h.t, h.gateway, model.CreateIssueCmd{Workspace: h.workspace, Actor: "tester", ProjectID: h.project.ID,
		Title: title, Body: "body", Priority: &priority}))
	if created.Err != nil {
		h.t.Fatal(created.Err)
	}
	return created.UID
}

// begin starts a run by its lead, whose block the listing shows from then on. A start needs something to work on, so a
// Project without an open Issue gets one for the start alone.
func (h *driveHost) begin() model.CrunchStarted {
	h.t.Helper()
	start := func() model.CrunchStarted { return as[model.CrunchStarted](h.t, run(h.t, h.gateway, h.startCmd())) }
	got := start()
	if _, none := errors.AsType[*model.CrunchNoWorkError](got.Err); none {
		opener := h.issue("Opener", 1)
		got = start()
		h.kataCall(func(ctx context.Context, c *Client) error {
			_, err := c.closeRaw(ctx, model.CloseIssueCmd{UID: opener, ProjectID: h.project.ID, Actor: "tester", Reason: model.ReasonWontfix,
				Message: "Opened for the start of the run alone, as the test needs none.", Key: "opener-" + opener})
			return closeError(err)
		})
	}
	if got.Err != nil || got.Existing != nil {
		h.t.Fatalf("start %+v", got)
	}
	h.setLs("7", got.Lead.Block)
	return got
}

func (h *driveHost) startCmd() model.StartCrunch {
	return model.StartCrunch{Placement: model.AgentSplit, Workspace: h.workspace, PaneBlock: "7", Actor: "dana",
		ProjectID: h.project.ID, ProjectName: "demo"}
}

func (h *driveHost) drive(g *Gateway) model.CrunchDriven {
	h.t.Helper()
	got := as[model.CrunchDriven](h.t, run(h.t, g, model.DriveCrunch{Workspace: h.workspace, Headless: true, HostLoadedAt: time.Unix(1, 0)}))
	if got.Err != nil || len(got.Failures) != 0 {
		h.t.Fatalf("drive %+v", got)
	}
	return got
}

// next is the lead's `next`, which ends a run that is done.
func (h *driveHost) next() string {
	h.t.Helper()
	got := h.gateway.crunchLead(context.Background(), model.CrunchLeadCall{Verb: model.CrunchLeadNext, RunUID: h.record().IssueUID, Workspace: h.workspace})
	if got.Err != nil {
		h.t.Fatal(got.Err)
	}
	return got.Text
}

func (h *driveHost) record() *model.CrunchRun {
	h.t.Helper()
	runs, err := ReadCrunchRuns(h.runsFile())
	if err != nil || len(runs) != 1 {
		h.t.Fatalf("crunch.json %+v, %v", runs, err)
	}
	return &runs[0]
}

func (h *driveHost) edit(change func(*model.CrunchRun) error) {
	h.t.Helper()
	if _, err := UpdateCrunchRun(h.runsFile(), h.record().IssueUID, change); err != nil {
		h.t.Fatal(err)
	}
}

// later lets d pass with drives looking all along; slept lets it pass without one, as while the machine sleeps.
func (h *driveHost) later(d time.Duration) {
	h.t.Helper()
	h.slept(d)
	runs, err := ReadCrunchRuns(h.runsFile())
	if err != nil {
		h.t.Fatal(err)
	}
	now := h.clock()
	for _, run := range runs {
		if _, err := UpdateCrunchRun(h.runsFile(), run.IssueUID, func(r *model.CrunchRun) error {
			r.DroveAt = &now
			return nil
		}); err != nil {
			h.t.Fatal(err)
		}
	}
}

func (h *driveHost) slept(d time.Duration) { h.headlessHost.later(d) }

func (h *driveHost) kataCall(fn func(context.Context, *Client) error) {
	h.t.Helper()
	if err := h.gateway.onCrunchDaemon(context.Background(), h.workspace, fn); err != nil {
		h.t.Fatal(err)
	}
}

func (h *driveHost) state(uid string) (state CrunchIssueState) {
	h.t.Helper()
	h.kataCall(func(ctx context.Context, c *Client) (err error) {
		state, err = c.ReadCrunchIssue(ctx, uid)
		return err
	})
	return state
}

func (h *driveHost) comments(uid string) (bodies []string) {
	h.t.Helper()
	h.kataCall(func(ctx context.Context, c *Client) error {
		shown, err := c.crunchShow(ctx, uid)
		if err != nil {
			return err
		}
		for _, comment := range shown.Comments {
			bodies = append(bodies, comment.Body)
		}
		return nil
	})
	return bodies
}

func (h *driveHost) claim(uid string) {
	h.t.Helper()
	h.kataCall(func(ctx context.Context, c *Client) error {
		claimed, owner, err := c.ClaimCrunchIssue(ctx, uid, h.record().Claimant())
		if err == nil && !claimed {
			err = errors.New("owned by " + owner)
		}
		if err != nil {
			return err
		}
		// As a start does: the claim says which lead holds it.
		return c.SetCrunchTeammate(ctx, uid, h.record().Claimant(), h.record().LeadTeammate)
	})
}

// take records the run as working on the claimed Issue uid, in the worktree start names.
func (h *driveHost) take(uid string, start model.CrunchBegin) {
	h.t.Helper()
	h.claim(uid)
	h.edit(func(r *model.CrunchRun) error {
		if err := r.Prepare(uid, "demo#"+uid, "work", nil, nil); err != nil {
			return err
		}
		if err := r.Claim(uid); err != nil {
			return err
		}
		return r.Begin(uid, start, h.clock())
	})
}

// message is the text held for the lead on the run's Issue, "" for none.
func (h *driveHost) message(record *model.CrunchRun) string {
	h.t.Helper()
	var held string
	h.kataCall(func(ctx context.Context, c *Client) error {
		shown, err := c.crunchShow(ctx, record.IssueUID)
		if err != nil {
			return err
		}
		if value, ok := shown.Issue.Metadata[model.NotificationKey(record.LeadAddress)]; ok {
			raw, err := json.Marshal(value)
			held = string(raw)
			return err
		}
		return nil
	})
	return held
}

// agentClose closes uid as an agent does, under a teammate name.
func (h *driveHost) agentClose(uid string) {
	h.t.Helper()
	h.kataCall(func(ctx context.Context, c *Client) error {
		shown, err := c.crunchShow(ctx, uid)
		if err != nil {
			return err
		}
		body := closeBody(model.CloseIssueCmd{Actor: "dana", Reason: model.ReasonDone, Message: "Done by the subagent that the lead briefed for this Issue.",
			Evidence: []model.CloseEvidence{{Kind: model.EvidenceExternal, Value: "nothing to show"}}})
		_, err = c.CloseIssueWithResponse(ctx, &gen.CloseIssueRequestOptions{
			PathParams: &gen.CloseIssuePath{ProjectID: shown.Issue.ProjectID, Ref: uid}, Body: &body},
			func(_ context.Context, r *http.Request) error {
				r.Header.Set("X-Kata-Teammate", "worker-1")
				return nil
			})
		return err
	})
}

// clearMessage is the lead reading what is held for it.
func (h *driveHost) clearMessage(record *model.CrunchRun) {
	h.t.Helper()
	h.kataCall(func(ctx context.Context, c *Client) error {
		return c.patchCrunch(ctx, record.IssueUID, "dana", map[string]any{model.NotificationKey(record.LeadAddress): nil})
	})
}

// idle makes the lead long absent from crunch-lead.
func (h *driveHost) idle() { h.later(3 * time.Minute) }

func (h *driveHost) ended() bool {
	h.t.Helper()
	runs, err := ReadCrunchRuns(h.runsFile())
	if err != nil {
		h.t.Fatal(err)
	}
	return len(runs) == 0
}

func TestACrunchRunWithNothingLeftIsEndedByItsLeadAndNotByTheDrive(t *testing.T) {
	h := newDriveHost(t)
	record := h.begin().Run
	h.idle()
	if h.drive(h.gateway); h.ended() || h.message(h.record()) == "" {
		t.Fatal("the drive ended a running run, or did not tell its lead")
	}
	if text := h.next(); !h.ended() || h.state(record.IssueUID).Status != "closed" {
		t.Fatalf("next: %s", text)
	}
	// A second caller of the same end finds nothing to write.
	if _, ended, err := h.gateway.endCrunch(context.Background(), record.IssueUID, crunchEnd{}); err != nil || ended {
		t.Fatalf("second end: ended %v, %v", ended, err)
	}
	if got := h.comments(record.IssueUID); len(got) != 1 || !strings.HasPrefix(got[0], "Crunch run ended.") {
		t.Fatalf("comments %q", got)
	}
}

func TestACrunchRunIssueClosedByHandEndsTheRunWithoutClosingItAgain(t *testing.T) {
	h := newDriveHost(t)
	h.issue("Urgent", 1)
	record := h.begin().Run
	h.close(record.IssueUID)
	h.drive(h.gateway)
	if !h.ended() {
		t.Fatal("the record stayed")
	}
	if got := h.comments(record.IssueUID); slices.ContainsFunc(got, func(b string) bool { return strings.HasPrefix(b, "Crunch run ended.") }) {
		t.Fatalf("a summary was written on a closed Issue: %q", got)
	}
}

func TestACrunchRunLeftToOthersByTheDrive(t *testing.T) {
	cases := map[string]func(h *driveHost) model.DriveCrunch{
		"another actor's Pane": func(h *driveHost) model.DriveCrunch {
			return model.DriveCrunch{Workspace: h.workspace, Actor: "erin"}
		},
		"another daemon's run": func(h *driveHost) model.DriveCrunch {
			h.edit(func(r *model.CrunchRun) error { r.DaemonUID = "another"; return nil })
			return model.DriveCrunch{Workspace: h.workspace, Headless: true, HostLoadedAt: time.Unix(1, 0)}
		},
		"a read-only connection": func(h *driveHost) model.DriveCrunch {
			hook := func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/api/v1/instance" {
					return false
				}
				recorder := httptest.NewRecorder()
				h.kata.handler.ServeHTTP(recorder, r)
				var body map[string]any
				if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
					h.t.Error(err)
				}
				body["auth"] = map[string]any{"kind": "insecure_readonly"}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(body)
				return true
			}
			h.kata.intercept.Store(&hook)
			return model.DriveCrunch{Workspace: h.workspace, Headless: true, HostLoadedAt: time.Unix(1, 0)}
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			h := newDriveHost(t)
			record := h.begin().Run
			cmd := prepare(h)
			got := as[model.CrunchDriven](t, run(t, h.gateway, cmd))
			h.kata.intercept.Store(nil)
			if got.Err != nil || len(got.Failures) != 0 || h.ended() || h.record().State != model.CrunchRunning || h.state(record.IssueUID).Status != "open" {
				t.Fatalf("drive %+v", got)
			}
		})
	}
}

func TestACrunchDriveWithNoRunAsksNobody(t *testing.T) {
	h := newDriveHost(t)
	refuse := func(w http.ResponseWriter, _ *http.Request) bool {
		t.Error("kata was asked")
		w.WriteHeader(http.StatusInternalServerError)
		return true
	}
	h.kata.intercept.Store(&refuse)
	if got := h.drive(h.gateway); len(got.Runs) != 0 {
		t.Fatalf("drive %+v", got)
	}
}

func TestACrunchLeadMissingForAMinutePausesTheRun(t *testing.T) {
	h := newDriveHost(t)
	h.issue("Urgent", 1)
	h.begin()
	h.setLs("7")
	// Right after a host half loaded, and on the first drive that misses it, the lead is not gone.
	got := as[model.CrunchDriven](t, run(t, h.gateway, model.DriveCrunch{Workspace: h.workspace, Headless: true, HostLoadedAt: h.clock()}))
	if got.Err != nil || h.record().State != model.CrunchRunning {
		t.Fatalf("after a load: %+v, %+v", got, h.record())
	}
	h.drive(h.gateway)
	if h.record().State != model.CrunchRunning {
		t.Fatalf("missing for less than a minute: %+v", h.record())
	}
	h.later(2 * time.Minute)
	h.drive(h.gateway)
	if r := h.record(); r.State != model.CrunchPaused || r.Pause != model.CrunchPauseLeadGone {
		t.Fatalf("record %+v", r)
	}
}

func TestACrunchStartThatDiedIsAdoptedOrPaused(t *testing.T) {
	h := newDriveHost(t)
	h.issue("Urgent", 1)
	lead := h.begin().Lead
	// The start died after the lead was started and before its block was recorded.
	h.edit(func(r *model.CrunchRun) error { r.LeadBlock, r.LeadAddress, r.LeadTeammate = "", "", ""; return nil })
	h.drive(h.gateway)
	if h.record().LeadBlock != "" {
		t.Fatalf("a start under way was touched: %+v", h.record())
	}
	h.later(model.TeamPendingMaxAge + time.Second)
	h.drive(h.gateway)
	if r := h.record(); r.LeadBlock != lead.Block || r.LeadAddress != lead.Address || r.State != model.CrunchRunning {
		t.Fatalf("record %+v", r)
	}
	// It died before the lead was started: nothing to adopt.
	h.edit(func(r *model.CrunchRun) error { r.LeadBlock = ""; return nil })
	if _, err := UpdateAgents(h.agentsFile(), func([]model.AgentEntry) []model.AgentEntry { return nil }); err != nil {
		t.Fatal(err)
	}
	h.later(model.TeamPendingMaxAge + time.Second)
	h.drive(h.gateway)
	if r := h.record(); r.Pause != model.CrunchPauseLeadGone {
		t.Fatalf("record %+v", r)
	}
}

func TestACrunchLeadIsNudgedOnceAndOnlyWithSomethingToDo(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Urgent", 1)
	h.begin()
	h.drive(h.gateway)
	if got := h.message(h.record()); got != "" {
		t.Fatalf("a lead just started was nudged: %s", got)
	}
	h.idle()
	h.drive(h.gateway)
	first := h.record()
	if first.NudgedAt == nil || !strings.Contains(h.message(first), "crunch-lead next") {
		t.Fatalf("no nudge: %+v", first)
	}
	h.drive(h.gateway)
	if second := h.record(); !second.NudgedAt.Equal(*first.NudgedAt) {
		t.Fatalf("nudged twice for one plan: %+v", second)
	}
	// The same plan is told again once the lead has stayed idle for ten minutes.
	h.clearMessage(first)
	h.later(11 * time.Minute)
	h.drive(h.gateway)
	if again := h.record(); !again.NudgedAt.After(*first.NudgedAt) || h.message(again) == "" {
		t.Fatalf("an idle lead was not told again: %+v", again)
	}
	// Only waiting: the Issue is being worked and nothing else is left. That is told of only when nothing changed for long.
	h.clearMessage(first)
	h.take(uid, model.CrunchBegin{Worktree: t.TempDir()})
	h.edit(func(r *model.CrunchRun) error { r.Nudged, r.NudgedAt, r.LeadSeen = "", nil, nil; return nil })
	h.later(3 * time.Minute)
	h.drive(h.gateway)
	if r := h.record(); r.NudgedAt != nil {
		t.Fatalf("nudged while waiting: %+v", r)
	}
	h.later(8 * time.Minute)
	h.drive(h.gateway)
	if r := h.record(); r.NudgedAt == nil {
		t.Fatalf("work that never moved was not told of: %+v", r)
	}
}

func TestACrunchLeadsNextClearsTheRunsOwnMessageAndNoOther(t *testing.T) {
	h := newDriveHost(t)
	h.issue("Urgent", 1)
	h.begin()
	h.idle()
	h.drive(h.gateway)
	told := h.record()
	if h.message(told) == "" {
		t.Fatalf("no message to clear: %+v", told)
	}
	if text := h.next(); !strings.HasPrefix(text, "The run's message to you is cleared") {
		t.Fatalf("next does not say the message is cleared: %s", text)
	}
	if held := h.message(told); held != "" {
		t.Fatalf("the run's message is still held: %s", held)
	}

	// An agent's report lands now. It is the lead's to clear.
	h.kataCall(func(ctx context.Context, c *Client) error {
		sent, err := c.SendAgentMessage(ctx, model.SendAgentMessage{ProjectID: told.ProjectID, UID: told.IssueUID, Actor: "worker",
			Teammate: "omp-9", Address: told.LeadAddress, Message: "Done with it."})
		if err == nil && sent.Held != "" {
			t.Errorf("the report was refused: %s", sent.Held)
		}
		return err
	})
	text := h.next()
	if want := "kata notify " + told.IssueRef + " --to " + told.LeadAddress + " --clear"; !strings.Contains(text, "/omp-9\", and no other") || strings.Contains(text, "Done with it.") || !strings.Contains(text, want) {
		t.Fatalf("next does not name the report and %q: %s", want, text)
	}
	if held := h.message(told); !strings.Contains(held, "Done with it.") {
		t.Fatalf("the report is gone: %q", held)
	}

	h.clearMessage(told)
	h.later(11 * time.Minute)
	h.drive(h.gateway)
	if h.message(h.record()) == "" {
		t.Fatal("the lead was not told again")
	}
	h.next()
	h.later(11 * time.Minute)
	h.drive(h.gateway)
	if h.message(h.record()) == "" {
		t.Fatal("after a next the lead was not told again")
	}
}

func TestACrunchLeadIsToldAtOnceOfAnIssueOnlyItCanMoveOn(t *testing.T) {
	for name, prepare := range map[string]func(r *model.CrunchRun, uid string) error{
		"no worktree": func(*model.CrunchRun, string) error { return nil },
		"reopened": func(r *model.CrunchRun, uid string) error {
			r.Issue(uid).Worktree = "somewhere"
			return r.Reopen(uid, "no test", time.Unix(1, 0))
		},
		"reopened while stopping": func(r *model.CrunchRun, uid string) error {
			r.Issue(uid).Worktree = "somewhere"
			if err := r.Stop(); err != nil {
				return err
			}
			return r.Reopen(uid, "no test", time.Unix(1, 0))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newDriveHost(t)
			uid := h.issue("Urgent", 1)
			h.begin()
			h.take(uid, model.CrunchBegin{})
			h.edit(func(r *model.CrunchRun) error { return prepare(r, uid) })
			h.idle()
			h.drive(h.gateway)
			if r := h.record(); r.NudgedAt == nil || h.message(r) == "" {
				t.Fatalf("no nudge: %+v", r)
			}
		})
	}
}

func TestACrunchRunPausesWhenKataCannotBeReached(t *testing.T) {
	h := newDriveHost(t)
	h.issue("Urgent", 1)
	h.begin()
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

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	g.driveCrunch(cancelled, model.DriveCrunch{Workspace: h.workspace, Headless: true})
	if h.record().State != model.CrunchRunning {
		t.Fatalf("a cancelled drive is no outage: %+v", h.record())
	}
	h.drive(g)
	if r := h.record(); r.State != model.CrunchPaused || r.Pause != model.CrunchPauseKata {
		t.Fatalf("record %+v", r)
	}
}

func TestStoppingACrunchRunWaitsForTheIssuesBeingWorked(t *testing.T) {
	h := newDriveHost(t)
	worked, prepared := h.issue("Worked", 1), h.issue("Prepared", 1)
	record := h.begin().Run
	h.take(worked, model.CrunchBegin{})
	h.edit(func(r *model.CrunchRun) error { return r.Prepare(prepared, "demo#p", "Prepared", nil, nil) })
	stop := model.SetCrunchState{Workspace: h.workspace, IssueUID: record.IssueUID, IssueRef: record.IssueRef, Stop: true}
	got := as[model.CrunchStateSet](t, run(t, h.gateway, stop))
	if got.Err != nil || got.Ended || h.record().State != model.CrunchStopping {
		t.Fatalf("stop %+v", got)
	}
	h.drive(h.gateway)
	if h.ended() {
		t.Fatal("ended with an Issue being worked")
	}
	h.close(worked)
	h.edit(func(r *model.CrunchRun) error {
		err := r.Close(worked, "", "", h.clock())
		return err
	})
	h.drive(h.gateway)
	if !h.ended() || h.state(record.IssueUID).Status != "closed" || h.state(prepared).Status != "open" {
		t.Fatal("the run did not end, or touched the prepared Issue")
	}
}

func TestStoppingACrunchRunWithNothingWorkedEndsItAtOnce(t *testing.T) {
	h := newDriveHost(t)
	h.issue("Urgent", 1)
	record := h.begin().Run
	got := as[model.CrunchStateSet](t, run(t, h.gateway, model.SetCrunchState{Workspace: h.workspace, IssueUID: record.IssueUID, IssueRef: record.IssueRef, Stop: true}))
	if got.Err != nil || !got.Ended || got.Summary == "" || !h.ended() || h.state(record.IssueUID).Status != "closed" {
		t.Fatalf("stop %+v", got)
	}
}

func TestStoppingACrunchRunWhoseLeadIsGoneHandsOverWorkAndReleasesTheRest(t *testing.T) {
	h := newDriveHost(t)
	committed, idle := h.issue("Committed", 1), h.issue("Idle", 1)
	h.begin()
	repo := t.TempDir()
	gitRepoAt(t, repo)
	gitOutput(t, repo, "branch", "work")
	gitOutput(t, repo, "branch", "quiet")
	tree := filepath.Join(t.TempDir(), "work")
	gitOutput(t, repo, "worktree", "add", "-q", tree, "work")
	if err := os.WriteFile(filepath.Join(tree, "new.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitOutput(t, tree, "add", "new.txt")
	gitOutput(t, tree, "commit", "-q", "-m", "work")
	still := filepath.Join(t.TempDir(), "quiet")
	gitOutput(t, repo, "worktree", "add", "-q", still, "quiet")
	// The claims are the lead's, under the actor agent.toml gives it.
	h.edit(func(r *model.CrunchRun) error { r.LeadActor = "agent"; return nil })
	h.take(committed, model.CrunchBegin{Worktree: tree, Branch: "work", Base: "main"})
	h.take(idle, model.CrunchBegin{Worktree: still, Branch: "quiet", Base: "main"})
	h.edit(func(r *model.CrunchRun) error { return r.Stop() })
	if _, err := UpdateAgents(h.agentsFile(), func([]model.AgentEntry) []model.AgentEntry { return nil }); err != nil {
		t.Fatal(err)
	}
	h.later(model.TeamPendingMaxAge + time.Second)
	record := h.record()
	h.drive(h.gateway)

	if !h.ended() {
		t.Fatal("the run did not end")
	}
	handed, released := h.state(committed), h.state(idle)
	if handed.Owner != "" || !slices.Contains(handed.Labels, needsReviewLabel) || !strings.Contains(handed.AttentionMsg, "work") {
		t.Fatalf("committed work %+v", handed)
	}
	if released.Owner != "" || slices.Contains(released.Labels, needsReviewLabel) {
		t.Fatalf("untouched work %+v", released)
	}
	if got := h.comments(record.IssueUID); len(got) != 1 || !strings.Contains(got[0], "Needs you") {
		t.Fatalf("summary %q", got)
	}
}

func TestACrunchDriveSettlesWhatOthersDidToHeldIssues(t *testing.T) {
	h := newDriveHost(t)
	closed, taken, claimed, unclaimed := h.issue("Closed", 1), h.issue("Taken", 1), h.issue("Claimed", 1), h.issue("Unclaimed", 1)
	h.begin()
	h.take(closed, model.CrunchBegin{Closer: model.CrunchRunCloses})
	h.take(taken, model.CrunchBegin{})
	h.claim(claimed)
	h.edit(func(r *model.CrunchRun) error {
		for _, uid := range []string{claimed, unclaimed} {
			if err := r.Prepare(uid, "demo#x", "x", nil, nil); err != nil {
				return err
			}
			if err := r.Claim(uid); err != nil {
				return err
			}
		}
		return nil
	})
	h.close(closed)
	h.kataCall(func(ctx context.Context, c *Client) error {
		if err := c.ReleaseCrunchIssue(ctx, taken, "dana"); err != nil {
			return err
		}
		_, _, err := c.ClaimCrunchIssue(ctx, taken, "erin")
		return err
	})
	// A lead just at work may be between its record of a claim and the claim.
	h.drive(h.gateway)
	if r := h.record(); r.Issue(unclaimed).Stage != model.CrunchClaiming {
		t.Fatalf("a claim under way was settled: %+v", r.Issues)
	}
	h.idle()
	h.drive(h.gateway)
	r := h.record()
	want := map[string]model.CrunchStage{closed: model.CrunchClosed, taken: model.CrunchPassed, claimed: model.CrunchWorking, unclaimed: model.CrunchPrepared}
	for uid, stage := range want {
		if got := r.Issue(uid).Stage; got != stage {
			t.Errorf("%s: stage %s, want %s", r.Issue(uid).Ref, got, stage)
		}
	}
}

func TestACrunchDriveJudgesACloseByTheIssuesOwnAgent(t *testing.T) {
	for _, closer := range []model.CrunchCloser{model.CrunchAgentCloses, model.CrunchRunCloses} {
		t.Run(string(closer), func(t *testing.T) {
			h := newDriveHost(t)
			uid := h.issue("Work", 1)
			h.begin()
			h.take(uid, model.CrunchBegin{Closer: closer})
			h.agentClose(uid)
			h.drive(h.gateway)
			// A close that names no commit is refused, whoever was to close the Issue.
			entry := h.record().Issue(uid)
			if got := h.state(uid); entry.Stage != model.CrunchWorking || entry.Reopened == "" || got.Status != "open" || got.Owner != "dana" {
				t.Fatalf("entry %+v, issue %+v", entry, got)
			}
		})
	}
}

func TestACrunchClaimIsSettledOnlyOnceItsStartStoppedShowingLife(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Work", 1)
	record := h.begin().Run
	h.claim(uid)
	h.edit(func(r *model.CrunchRun) error {
		if err := r.Prepare(uid, "demo#x", "x", nil, nil); err != nil {
			return err
		}
		return r.Claim(uid)
	})
	// A start that takes long, such as making its worktree, renews the sign while the lead is away from crunch-lead.
	h.later(5 * time.Minute)
	sign := h.clock()
	h.edit(func(r *model.CrunchRun) error { r.Issue(uid).StartSign = &sign; return nil })
	got, err := h.gateway.settleCrunch(context.Background(), record.IssueUID)
	if err != nil || got.Issue(uid).Stage != model.CrunchClaiming || got.Started != 0 {
		t.Fatalf("a start under way was settled: %+v, %v", got.Issue(uid), err)
	}
	h.later(model.TeamPendingMaxAge + time.Second)
	got, err = h.gateway.settleCrunch(context.Background(), record.IssueUID)
	if err != nil || got.Issue(uid).Stage != model.CrunchWorking || got.Issue(uid).StartSign != nil {
		t.Fatalf("a start that died was left: %+v, %v", got.Issue(uid), err)
	}
}

func TestACrunchEndLeavesAloneAnUnheldIssueSomebodyOwns(t *testing.T) {
	for _, owner := range []string{"dana", "erin"} {
		t.Run(owner, func(t *testing.T) {
			h := newDriveHost(t)
			uid := h.issue("Asked", 1)
			h.begin()
			h.edit(func(r *model.CrunchRun) error {
				id, err := r.AddQuestion(model.CrunchQuestion{IssueUID: uid, IssueRef: "demo#a", Text: "Which way?"})
				if err != nil {
					return err
				}
				r.FormShown([]string{id}, false)
				r.FormShown([]string{id}, true)
				return nil
			})
			h.kataCall(func(ctx context.Context, c *Client) error {
				_, _, err := c.ClaimCrunchIssue(ctx, uid, owner)
				return err
			})
			h.idle()
			h.next()
			if got := h.state(uid); !h.ended() || got.Owner != owner || slices.Contains(got.Labels, needsReviewLabel) || got.AttentionMsg != "" {
				t.Fatalf("issue %+v", got)
			}
		})
	}
}

func TestACrunchEndIsNotTakenFromAPausedRunOrOneWithWorkLeft(t *testing.T) {
	h := newDriveHost(t)
	record := h.begin().Run
	// A pause recorded after a drive or `next` saw the plan done.
	h.edit(func(r *model.CrunchRun) error { r.PauseFor(model.CrunchPauseAsked, ""); return nil })
	if _, ended, err := h.gateway.endCrunch(context.Background(), record.IssueUID, crunchEnd{}); err != nil || ended || h.record().State != model.CrunchPaused {
		t.Fatalf("a paused run: ended %v, %v", ended, err)
	}
	h.edit(func(r *model.CrunchRun) error { return r.Resume() })
	// An Issue created since that plan.
	h.issue("New", 1)
	if _, ended, err := h.gateway.endCrunch(context.Background(), record.IssueUID, crunchEnd{}); err != nil || ended || h.record().State != model.CrunchRunning {
		t.Fatalf("a run with work left: ended %v, %v", ended, err)
	}
}

func TestClosingACrunchRunIssueByHandStopsTheRunAndKeepsWorkGoing(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Work", 1)
	record := h.begin().Run
	h.take(uid, model.CrunchBegin{Worktree: t.TempDir()})
	h.close(record.IssueUID)
	h.drive(h.gateway)
	r := h.record()
	if r.State != model.CrunchStopping || !r.Stopped || r.Issue(uid).Stage != model.CrunchWorking || h.state(uid).Owner != "dana" {
		t.Fatalf("record %+v", r)
	}
}

func TestACrunchRunIssueSaysWhereTheRunStands(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Work", 1)
	record := h.begin().Run
	h.edit(func(r *model.CrunchRun) error { return r.Prepare(uid, "demo#w", "Work", nil, nil) })
	progress := func() string {
		var raw []byte
		h.kataCall(func(ctx context.Context, c *Client) error {
			shown, err := c.crunchShow(ctx, record.IssueUID)
			if err != nil {
				return err
			}
			raw, err = json.Marshal(shown.Issue.Metadata[crunchRunKey])
			return err
		})
		return string(raw)
	}
	h.drive(h.gateway)
	if got := progress(); !strings.Contains(got, `"prepared":1`) {
		t.Fatalf("progress %s", got)
	}
	// A change of counts waits for the minute; a pause does not.
	h.edit(func(r *model.CrunchRun) error { return r.Claim(uid) })
	h.drive(h.gateway)
	if got := progress(); !strings.Contains(got, `"prepared":1`) {
		t.Fatalf("written again at once: %s", got)
	}
	h.edit(func(r *model.CrunchRun) error { r.PauseFor(model.CrunchPauseQuota, "no quota left"); return nil })
	h.drive(h.gateway)
	if got := progress(); !strings.Contains(got, `"state":"paused"`) || !strings.Contains(got, "no quota left") {
		t.Fatalf("progress after a pause %s", got)
	}
}

func TestResumingACrunchRunWhileItsLeadIsStillStartingStartsNoOther(t *testing.T) {
	h := newDriveHost(t)
	record := h.begin().Run
	now := h.clock()
	h.edit(func(r *model.CrunchRun) error {
		r.LeadBlock, r.LeadAddress, r.LeadTeammate, r.LeadStarting = "", "", "", &now
		old := now.Add(-time.Hour)
		r.LeadSeen = &old
		r.PauseFor(model.CrunchPauseAsked, "")
		return nil
	})
	cmd := h.startCmd()
	cmd.Resume = true
	got := as[model.CrunchStarted](t, run(t, h.gateway, cmd))
	if got.Err != nil || !got.Resumed || got.Lead.Block != "" || h.record().LeadBlock != "" || h.record().State != model.CrunchRunning {
		t.Fatalf("resume of %s: %+v", record.IssueRef, got)
	}
	// The lead gets its two minutes to read what it is told before it is nudged.
	if seen := h.record().LeadSeen; seen == nil || seen.Before(now.Add(-time.Second)) {
		t.Fatalf("lead seen %v", seen)
	}
}

func TestAnotherProjectsBlockerOnlyHasToBeMergedWhereItWasMade(t *testing.T) {
	here, there := t.TempDir(), t.TempDir()
	gitRepoAt(t, here)
	gitRepoAt(t, there)
	gitOutput(t, there, "commit", "-q", "--allow-empty", "-m", "work")
	closed := crunchBlocker{Ref: "other#x", Commit: gitOutput(t, there, "rev-parse", "HEAD"), Checkout: there}
	if has, _ := (&Gateway{}).crunchHasCode(context.Background(), model.CrunchRun{Project: "demo", Checkout: here}, closed); !has {
		t.Fatal("looked for in the run's own checkout")
	}
}

func TestACrunchDependentWaitsUntilItsBlockersCommitIsInTheCheckedOutBranch(t *testing.T) {
	h := newDriveHost(t)
	blocker, dependent := h.issue("Blocker", 1), h.issue("Dependent", 1)
	record := h.begin().Run
	repo := record.Checkout
	gitRepoAt(t, repo)
	gitOutput(t, repo, "checkout", "-q", "-b", "work")
	gitOutput(t, repo, "commit", "-q", "--allow-empty", "-m", "work")
	commit := gitOutput(t, repo, "rev-parse", "HEAD")
	gitOutput(t, repo, "checkout", "-q", "main")
	// Merged on the server and fetched, not pulled.
	gitOutput(t, repo, "remote", "add", "origin", t.TempDir())
	gitOutput(t, repo, "update-ref", "refs/remotes/origin/main", commit)
	h.kataCall(func(ctx context.Context, c *Client) error {
		if _, err := c.CreateLinkWithResponse(ctx, &gen.CreateLinkRequestOptions{
			PathParams: &gen.CreateLinkPath{ProjectID: h.project.ID, Ref: blocker},
			Body:       &gen.CreateLinkBody{Actor: new("tester"), Type: gen.CreateLinkRequestBodyTypeBlocks, ToRef: dependent}}); err != nil {
			return err
		}
		if err := c.MarkCrunchFinished(ctx, blocker, "dana", CrunchMark{Commit: commit, Branch: "work", At: time.Now(), Closed: true}); err != nil {
			return err
		}
		return c.CloseCrunchIssue(ctx, blocker, "dana", []model.CloseEvidence{{Kind: model.EvidenceCommit, Value: commit}})
	})
	h.take(dependent, model.CrunchBegin{})
	unmerged := func() int {
		issues, err := h.gateway.crunchIssues(context.Background(), *h.record())
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(issues, func(c model.CrunchCandidate) bool { return c.UID == dependent })
		return len(issues[i].Unmerged)
	}
	if unmerged() != 1 {
		t.Fatal("a commit only on the remote counted as there")
	}
	gitOutput(t, repo, "merge", "-q", "--ff-only", commit)
	if unmerged() != 0 {
		t.Fatal("pulled, and still waiting")
	}
}

func TestACrunchEndSkipsTheIssuesOfQuestionsNobodyAnswered(t *testing.T) {
	h := newDriveHost(t)
	asked, waiting := h.issue("Asked", 1), h.issue("Waiting", 1)
	record := h.begin().Run
	h.edit(func(r *model.CrunchRun) error {
		id, err := r.AddQuestion(model.CrunchQuestion{IssueUID: asked, IssueRef: "demo#a", Text: "Which way?"})
		if err != nil {
			return err
		}
		if err := r.Prepare(waiting, "demo#w", "Waiting", nil, []string{id}); err != nil {
			return err
		}
		r.FormShown([]string{id}, false)
		r.FormShown([]string{id}, true)
		return nil
	})
	h.idle()
	h.next()
	if !h.ended() {
		t.Fatalf("the run did not end: %+v", h.record())
	}
	got := h.state(asked)
	if !slices.Contains(got.Labels, needsReviewLabel) || !strings.Contains(got.AttentionMsg, "Which way?") {
		t.Fatalf("the question's Issue %+v", got)
	}
	if other := h.state(waiting); slices.Contains(other.Labels, needsReviewLabel) || other.Status != "open" {
		t.Fatalf("the held Issue changed in kata: %+v", other)
	}
	if summary := h.comments(record.IssueUID); len(summary) != 1 || !strings.Contains(summary[0], "Skipped") {
		t.Fatalf("summary %q", summary)
	}
}

func TestCrunchMergedLooksWhereTheRepositoryCountsWorkAsDone(t *testing.T) {
	repo := t.TempDir()
	gitRepoAt(t, repo)
	gitOutput(t, repo, "checkout", "-q", "-b", "work")
	gitOutput(t, repo, "commit", "-q", "--allow-empty", "-m", "work")
	commit := gitOutput(t, repo, "rev-parse", "HEAD")
	gitOutput(t, repo, "checkout", "-q", "main")
	ctx := context.Background()
	if crunchMerged(ctx, repo, commit) || crunchMerged(ctx, repo, "HEAD") {
		t.Fatal("unmerged work, or a revision that is no object name, counted as merged")
	}
	gitOutput(t, repo, "merge", "-q", "--ff-only", "work")
	if !crunchMerged(ctx, repo, commit) {
		t.Fatal("merged into the checked-out branch, without a remote")
	}
	gitOutput(t, repo, "remote", "add", "origin", t.TempDir())
	gitOutput(t, repo, "update-ref", "refs/remotes/origin/main", commit+"~1")
	if crunchMerged(ctx, repo, commit) {
		t.Fatal("a local merge counted although the remote's branch lacks it")
	}
	gitOutput(t, repo, "update-ref", "refs/remotes/origin/main", commit)
	if !crunchMerged(ctx, repo, commit) {
		t.Fatal("merged in the remote's default branch as last fetched")
	}
}

func TestSettlingClearsAMergedCommitSoThatDependentsMayStart(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Done", 1)
	record := h.begin().Run
	repo := record.Checkout
	gitRepoAt(t, repo)
	commit := gitOutput(t, repo, "rev-parse", "HEAD")
	h.take(uid, model.CrunchBegin{})
	h.edit(func(r *model.CrunchRun) error { return r.Close(uid, commit, model.CrunchOwesAccept, h.clock()) })
	got, err := h.gateway.settleCrunch(context.Background(), record.IssueUID)
	if err != nil || got.Issue(uid).Commit != "" || got.Issue(uid).Stage != model.CrunchClosed {
		t.Fatalf("settled %+v, %v", got.Issue(uid), err)
	}
}

func TestEndingACrunchRunIsClaimedByOneCaller(t *testing.T) {
	h := newDriveHost(t)
	record := h.begin().Run
	now := h.clock()
	h.edit(func(r *model.CrunchRun) error { r.EndingAt = &now; return nil })
	if _, ended, err := h.gateway.endCrunch(context.Background(), record.IssueUID, crunchEnd{}); err != nil || ended || h.ended() {
		t.Fatalf("an end under way was taken: ended %v, %v", ended, err)
	}
	// The caller that claimed it wrote the summary and closed the Issue, then died.
	h.kataCall(func(ctx context.Context, c *Client) error {
		return c.CloseCrunchIssue(ctx, record.IssueUID, "dana", []model.CloseEvidence{{Kind: model.EvidenceExternal, Value: "Closed by the caller that died."}})
	})
	h.later(model.TeamPendingMaxAge + time.Second)
	if _, ended, err := h.gateway.endCrunch(context.Background(), record.IssueUID, crunchEnd{}); err != nil || !ended || !h.ended() {
		t.Fatalf("ended %v, %v", ended, err)
	}
	if got := h.comments(record.IssueUID); len(got) != 0 {
		t.Fatalf("a second summary %q", got)
	}
}

// handFinished records uid as work the run finished at commit and handed to the person.
func (h *driveHost) handFinished(uid, commit string) {
	h.t.Helper()
	h.take(uid, model.CrunchBegin{})
	h.kataCall(func(ctx context.Context, c *Client) error {
		// A minute back, so that any later reply counts as one since the work was finished.
		if err := c.MarkCrunchFinished(ctx, uid, "dana", CrunchMark{Commit: commit, Branch: "work", At: time.Now().Add(-time.Minute)}); err != nil {
			return err
		}
		return c.HandOverCrunchIssue(ctx, uid, "dana", "Finished, waiting to be merged.")
	})
	h.edit(func(r *model.CrunchRun) error { return r.HandOver(uid, "finished", commit, true, h.clock()) })
}

func TestSettlingClosesHandedWorkThatWasMergedDuringTheRun(t *testing.T) {
	h := newDriveHost(t)
	merged, replied := h.issue("Merged", 1), h.issue("Replied", 1)
	record := h.begin().Run
	gitRepoAt(t, record.Checkout)
	commit := gitOutput(t, record.Checkout, "rev-parse", "HEAD")
	h.handFinished(merged, commit)
	h.handFinished(replied, commit)
	h.kataCall(func(ctx context.Context, c *Client) error {
		actor := "tester"
		_, err := c.CreateCommentWithResponse(ctx, &gen.CreateCommentRequestOptions{
			PathParams: &gen.CreateCommentPath{ProjectID: strconv.FormatInt(h.project.ID, 10), Ref: replied},
			Body:       &gen.CreateCommentBody{Actor: &actor, Body: "Please change it."}})
		return err
	})

	// Two drives at once close it once and both succeed.
	other := h.another()
	var wg sync.WaitGroup
	for _, g := range []*Gateway{h.gateway, other} {
		wg.Go(func() {
			if _, err := g.settleCrunch(context.Background(), record.IssueUID); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	got := h.record()
	if entry := got.Issue(merged); entry.Stage != model.CrunchClosed || entry.Commit != "" || entry.Finished {
		t.Fatalf("entry %+v", entry)
	}
	state := h.state(merged)
	if state.Status != "closed" || state.ClosedReason != "done" || state.Mark == nil || !state.Mark.Closed || state.Attention != "" || slices.Contains(state.Labels, needsReviewLabel) ||
		!slices.ContainsFunc(state.Evidence, func(e model.CloseEvidence) bool { return e.Value == commit }) {
		t.Fatalf("closed as %+v", state)
	}
	if entry := got.Issue(replied); entry.Stage != model.CrunchHanded || h.state(replied).Status != "open" {
		t.Fatalf("work the person asked to change was closed: %+v", entry)
	}
}

func TestACrunchDependentOfWorkAnEarlierRunClosedWaitsForTheMerge(t *testing.T) {
	h := newDriveHost(t)
	blocker, dependent := h.issue("Blocker", 1), h.issue("Dependent", 1)
	checkout := h.workspace
	gitRepoAt(t, checkout)
	gitOutput(t, checkout, "checkout", "-q", "-b", "work")
	gitOutput(t, checkout, "commit", "-q", "--allow-empty", "-m", "work")
	commit := gitOutput(t, checkout, "rev-parse", "HEAD")
	gitOutput(t, checkout, "checkout", "-q", "main")
	h.kataCall(func(ctx context.Context, c *Client) error {
		actor := "tester"
		if _, err := c.CreateLinkWithResponse(ctx, &gen.CreateLinkRequestOptions{
			PathParams: &gen.CreateLinkPath{ProjectID: h.project.ID, Ref: blocker},
			Body:       &gen.CreateLinkBody{Actor: &actor, Type: gen.CreateLinkRequestBodyTypeBlocks, ToRef: dependent}}); err != nil {
			return err
		}
		if err := c.MarkCrunchFinished(ctx, blocker, "dana", CrunchMark{Commit: commit, Branch: "work", At: time.Now(), Closed: true}); err != nil {
			return err
		}
		return c.CloseCrunchIssue(ctx, blocker, "dana", []model.CloseEvidence{{Kind: model.EvidenceCommit, Value: commit}})
	})
	later := model.CrunchRun{ProjectID: h.project.ID, State: model.CrunchRunning, Checkout: checkout,
		Issues: []model.CrunchIssue{{UID: dependent, Stage: model.CrunchPrepared}}}
	plan := func() (model.CrunchPlan, []model.CrunchCandidate) {
		issues, err := h.gateway.crunchIssues(context.Background(), later)
		if err != nil {
			t.Fatal(err)
		}
		return model.PlanCrunch(later, issues), issues
	}
	before, issues := plan()
	if slices.ContainsFunc(issues, func(c model.CrunchCandidate) bool { return c.UID == blocker }) || len(before.Start) != 0 ||
		!slices.ContainsFunc(before.Waiting, func(w model.CrunchLeft) bool { return w.UID == dependent && strings.HasSuffix(w.Why, "to be merged") }) {
		t.Fatalf("before the merge: %+v", before)
	}
	gitOutput(t, checkout, "merge", "-q", "--ff-only", "work")
	if after, _ := plan(); len(after.Start) != 1 || after.Start[0].UID != dependent {
		t.Fatalf("after the merge: %+v", after)
	}
}

func TestACrunchMarkFromBeforeAReopenHoldsNothingBack(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Reopened", 1)
	h.kataCall(func(ctx context.Context, c *Client) error {
		return c.MarkCrunchFinished(ctx, uid, "dana", CrunchMark{Commit: "0123456789abcdef", At: time.Now(), Closed: true})
	})
	issues, err := h.gateway.crunchIssues(context.Background(), model.CrunchRun{ProjectID: h.project.ID, Checkout: h.workspace})
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(issues, func(c model.CrunchCandidate) bool { return c.UID == uid }); i < 0 || issues[i].Finished {
		t.Fatalf("candidates %+v", issues)
	}
}

func TestACrunchEndHandsBackAnIssueReopenedAfterItsClose(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Work", 1)
	record := h.begin().Run
	h.take(uid, model.CrunchBegin{Closer: model.CrunchAgentCloses})
	h.edit(func(r *model.CrunchRun) error {
		err := r.Close(uid, "", "", h.clock())
		return err
	})
	// Open and claimed, as a lead leaves it that reopens what its repository does not count as done.
	h.idle()
	h.next()
	if !h.ended() {
		t.Fatalf("the run did not end: %+v", h.record())
	}
	if got := h.state(uid); got.Status != "open" || got.Owner != "" || got.Attention != model.WorkAttentionNeedsHuman {
		t.Errorf("the reopened Issue: %+v", got)
	}
	if got := h.comments(record.IssueUID); len(got) != 1 || !strings.Contains(got[0], "Needs you:\n- demo#"+uid) || strings.Contains(got[0], "Closed:") {
		t.Errorf("summary %q", got)
	}
}

func TestAStartWithNothingToWorkOnMakesNoRun(t *testing.T) {
	h := newDriveHost(t)
	h.issue("Ready", 1)
	count := func() (n int) {
		h.kataCall(func(ctx context.Context, c *Client) error {
			_, open, err := c.crunchCandidates(ctx, h.project.ID, nil)
			n = len(open)
			return err
		})
		return n
	}
	before := count()
	cmd := h.startCmd()
	cmd.Flags.Label = "crunch-trail"
	got := as[model.CrunchStarted](t, run(t, h.gateway, cmd))
	none, ok := errors.AsType[*model.CrunchNoWorkError](got.Err)
	if !ok || !none.Unlabelled || !strings.Contains(none.Why, `"crunch-trail"`) {
		t.Fatalf("start %+v", got)
	}
	if runs, err := ReadCrunchRuns(h.runsFile()); err != nil || len(runs) != 0 || len(got.Runs) != 0 {
		t.Errorf("runs %+v, %v", runs, err)
	}
	if after := count(); after != before {
		t.Errorf("%d open Issues, %d before the start", after, before)
	}
	h.begin()
}
