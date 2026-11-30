package model_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// worktreeCard is an Agent card on Issue a whose worktree was just read.
func worktreeCard(w model.IssueWorktree, entries ...model.AgentEntry) model.Model {
	m := cardModel(entries...)
	m.Issues[0].Metadata = map[string]any{model.WorkBranchKey: "omp/ab12-a"}
	opened, cmds := press(m, "w")
	ask, _ := agentCmd[model.ReadIssueWorktree](cmds)
	opened, _ = model.Update(opened, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a", Worktree: w})
	return opened
}

var gitWorktree = model.IssueWorktree{Found: true, Backend: "git", Path: "/r-worktrees/omp-ab12-a", Branch: "omp/ab12-a", Ahead: 3, Uncommitted: true}

func TestOpeningTheCardAsksForTheIssueWorktreeWithTheIssuesBranch(t *testing.T) {
	m := cardModel()
	m.Issues[0].Metadata = map[string]any{model.WorkBranchKey: "omp/ab12-a"}
	m.Issues[0].ProjectName = "work"
	_, cmds := press(m, "w")
	ask, ok := agentCmd[model.ReadIssueWorktree](cmds)
	if !ok || ask.IssueUID != "a" || ask.WorkBranch != "omp/ab12-a" || ask.ProjectName != "work" {
		t.Errorf("cmds %#v, want a status ask for a on omp/ab12-a", cmds)
	}
}

func TestTheCardsWorktreeLineNamesTheBranchBackendAheadAndUncommittedChanges(t *testing.T) {
	for name, tt := range map[string]struct {
		w    model.IssueWorktree
		want string
	}{
		"everything": {gitWorktree, "worktree omp/ab12-a · git · 3 ahead · uncommitted changes"},
		"clean":      {model.IssueWorktree{Found: true, Backend: "git", Branch: "omp/ab12-a"}, "worktree omp/ab12-a · git"},
		"dirty only": {model.IssueWorktree{Found: true, Backend: "git", Branch: "omp/ab12-a", Uncommitted: true}, "worktree omp/ab12-a · git · uncommitted changes"},
	} {
		if got := model.IssueWorktreeText(tt.w); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}

func TestAnAnswerForAnOlderAskIsDropped(t *testing.T) {
	m := cardModel()
	opened, first := press(m, "w")
	older, _ := agentCmd[model.ReadIssueWorktree](first)
	opened, again := model.Update(opened, model.AgentsRefreshed{})
	_ = again
	// A start on the Issue asks again, which makes the open ask older.
	started, cmds := model.Update(opened, model.AgentStarted{Placement: model.AgentSplit, IssueRef: "work#a", Entry: model.AgentEntry{IssueUID: "a", Block: "5", Branch: "omp/ab12-a"}})
	newer, ok := agentCmd[model.ReadIssueWorktree](cmds)
	if !ok || newer.Request == older.Request || newer.WorkBranch != "omp/ab12-a" {
		t.Fatalf("a start sent %#v, want a newer ask on the branch it made", cmds)
	}
	started, _ = model.Update(started, model.IssueWorktreeRead{Request: older.Request, IssueUID: "a", Worktree: model.IssueWorktree{Found: true, Branch: "stale"}})
	if _, shown := started.AgentCardWorktree(); shown {
		t.Error("the answer of the older ask was shown")
	}
	started, _ = model.Update(started, model.IssueWorktreeRead{Request: newer.Request, IssueUID: "a", Worktree: gitWorktree})
	if w, shown := started.AgentCardWorktree(); shown && w.Branch != "omp/ab12-a" {
		t.Errorf("worktree %+v", w)
	}
}

func TestAStopAndARemovalAskAgainForTheirIssue(t *testing.T) {
	m := worktreeCard(gitWorktree, model.AgentEntry{IssueUID: "a", Block: "5", Worktree: gitWorktree.Path})
	_, cmds := model.Update(m, model.AgentStopped{Block: "5"})
	if _, ok := agentCmd[model.ReadIssueWorktree](cmds); !ok {
		t.Errorf("a stop sent %#v, want a status ask", cmds)
	}
	_, cmds = model.Update(m, model.IssueWorktreeRemoved{IssueUID: "a", IssueRef: "work#a", Branch: "omp/ab12-a"})
	if _, ok := agentCmd[model.ReadIssueWorktree](cmds); !ok {
		t.Errorf("a removal sent %#v, want a status ask", cmds)
	}
}

func TestShiftWAsksBeforeRemovingAndYRemovesWhileNAndEscKeep(t *testing.T) {
	m := worktreeCard(gitWorktree)
	asking, cmds := press(m, "shift+w")
	if len(cmds) != 0 || asking.CurrentMode() != model.ModeAgentCardWorktreeRemove {
		t.Fatalf("shift+w: mode %s, cmds %#v; want the question and no command", asking.CurrentMode(), cmds)
	}
	for _, keep := range []string{"n", "escape"} {
		kept, cmds := press(asking, keep)
		if len(cmds) != 0 || kept.CurrentMode() != model.ModeAgentCard || !kept.AgentCard.Open {
			t.Errorf("%s: mode %s, cmds %#v; want the list back and nothing sent", keep, kept.CurrentMode(), cmds)
		}
	}
	after, cmds := press(asking, "y")
	want := []model.Cmd{model.RemoveIssueWorktree{IssueUID: "a", IssueRef: "work#a", Path: gitWorktree.Path, WorktreeSite: model.WorktreeSite{WorkBranch: "omp/ab12-a"}}}
	if !reflect.DeepEqual(cmds, want) || after.AgentCard.Open {
		t.Errorf("y: cmds %#v, card open %v; want %v and the card closed", cmds, after.AgentCard.Open, want)
	}
}

func TestShiftWIsRefusedWithoutAWorktreeAndWhileAnAgentRunsInIt(t *testing.T) {
	none := worktreeCard(model.IssueWorktree{})
	after, cmds := press(none, "shift+w")
	if len(cmds) != 0 || after.Notice != model.Refused("remove", "the worktree", model.Clause(model.NoWorktreeReason)) {
		t.Errorf("no worktree: cmds %#v, notice %q", cmds, after.Notice)
	}
	running := worktreeCard(gitWorktree, model.AgentEntry{IssueUID: "a", Block: "5", Worktree: gitWorktree.Path})
	running.Agents.States = []model.AgentState{st("5", model.AgentWorking, "")}
	after, cmds = press(running, "shift+w")
	if len(cmds) != 0 || after.CurrentMode() == model.ModeAgentCardWorktreeRemove || after.Notice != model.Refused("remove", "the worktree", model.Clause(model.WorktreeRunningReason)) {
		t.Errorf("an agent runs: cmds %#v, mode %s, notice %q", cmds, after.CurrentMode(), after.Notice)
	}
	other := worktreeCard(gitWorktree, model.AgentEntry{IssueUID: "a", Block: "5"})
	if asking, _ := press(other, "shift+w"); asking.CurrentMode() != model.ModeAgentCardWorktreeRemove {
		t.Error("an agent of the shared checkout blocked the removal")
	}
}

func TestTheRemovalsNoticesSayWhatWentAndWhatStayed(t *testing.T) {
	for name, tt := range map[string]struct {
		msg  model.IssueWorktreeRemoved
		want string
	}{
		"gone":        {model.IssueWorktreeRemoved{IssueUID: "a", Branch: "omp/ab12-a"}, "Removed worktree omp/ab12-a and its branch."},
		"unmerged":    {model.IssueWorktreeRemoved{IssueUID: "a", Branch: "omp/ab12-a", BranchKept: true}, "Removed worktree omp/ab12-a; branch omp/ab12-a kept: not merged."},
		"git refused": {model.IssueWorktreeRemoved{IssueUID: "a", Branch: "omp/ab12-a", Err: errors.New("fatal: contains modified or untracked files")}, "Cannot remove worktree omp/ab12-a: fatal: contains modified or untracked files."},
	} {
		after, _ := model.Update(worktreeCard(gitWorktree), tt.msg)
		if after.Notice != tt.want {
			t.Errorf("%s: %q, want %q", name, after.Notice, tt.want)
		}
	}
}

func closedModel() model.Model {
	m := cardModel(entry("a", "1", 1))
	m.Issues[0].Status = "closed"
	m.Issues[0].Metadata = map[string]any{model.WorkBranchKey: "omp/ab12-a"}
	return m
}

// closedCard is the Agent card opened with `w` on a closed Issue whose worktree the answer found.
func closedCard(t *testing.T) model.Model {
	t.Helper()
	asked, cmds := press(closedModel(), "w")
	ask, ok := agentCmd[model.ReadIssueWorktree](cmds)
	if !ok || asked.TopCard() == model.CardAgent {
		t.Fatalf("cmds %#v, card %v; want an ask and no card yet", cmds, asked.TopCard())
	}
	opened, _ := model.Update(asked, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a", Worktree: gitWorktree})
	if opened.TopCard() != model.CardAgent || opened.AgentCard.IssueUID != "a" {
		t.Fatalf("card %v; want the Agent card", opened.TopCard())
	}
	return opened
}

func TestWOnAClosedIssueOpensTheCardOnlyWhenItStillHasAWorktree(t *testing.T) {
	opened := closedCard(t)
	if w, shown := opened.AgentCardWorktree(); !shown || w.Branch != "omp/ab12-a" {
		t.Errorf("the card shows %+v, %v; want the worktree the answer found", w, shown)
	}
	for _, chord := range []string{"s", "t", "g", "shift+s", "shift+t", "shift+g", "c"} {
		after, cmds := press(closedCard(t), chord)
		if _, started := agentCmd[model.StartAgent](cmds); started || after.Notice == "" {
			t.Errorf("%s on a closed Issue: cmds %#v, notice %q; want a refusal", chord, cmds, after.Notice)
		}
	}
	for _, action := range []model.Action{model.AgentCardSplit, model.AgentCardWorktreeBackground, model.AgentCardTeam} {
		if got := opened.AgentCardUnavailable(action); got != model.ClosedIssueRefusal {
			t.Errorf("%s on a closed Issue: %q, want the closed refusal", action, got)
		}
	}
	if got := opened.AgentCardUnavailable(model.AgentCardWorktreeRemove); got != "" {
		t.Errorf("the removal is refused on a closed Issue with a worktree: %q", got)
	}
	if asking, _ := press(opened, "shift+w"); asking.CurrentMode() != model.ModeAgentCardWorktreeRemove {
		t.Error("shift+w does not ask on a closed Issue with a worktree")
	}
}

func TestWOnAClosedIssueWithoutAWorktreeIsRefusedAsBefore(t *testing.T) {
	asked, cmds := press(closedModel(), "w")
	ask, _ := agentCmd[model.ReadIssueWorktree](cmds)
	after, _ := model.Update(asked, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a"})
	if after.TopCard() == model.CardAgent || after.Toast == nil || after.Toast.Text != model.Refused("start", "an agent on work#a", model.Clause(model.ClosedIssueRefusal)) {
		t.Errorf("card %v, toast %+v", after.TopCard(), after.Toast)
	}
}

func TestAClosedIssuesStaleAnswerNeverOpensTheCard(t *testing.T) {
	asked, cmds := press(closedModel(), "w")
	ask, _ := agentCmd[model.ReadIssueWorktree](cmds)
	asked, _ = press(asked, "w")
	after, _ := model.Update(asked, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a", Worktree: gitWorktree})
	if after.TopCard() == model.CardAgent {
		t.Error("the answer of a superseded ask opened the card")
	}
}

func TestTheSelectedAgentsFactsShowItsWorktree(t *testing.T) {
	m := worktreeCard(model.IssueWorktree{}, model.AgentEntry{IssueUID: "a", Block: "5", Backend: "git", Worktree: "/r-worktrees/omp-ab12-a"})
	facts := m.AgentCardFacts("5")
	want := model.AgentCardFact{Label: "Worktree", Text: "git · /r-worktrees/omp-ab12-a"}
	if len(facts) == 0 || facts[0] != want {
		t.Errorf("facts %+v, want %+v first", facts, want)
	}
	plain := worktreeCard(model.IssueWorktree{}, model.AgentEntry{IssueUID: "a", Block: "5"})
	for _, f := range plain.AgentCardFacts("5") {
		if f.Label == "Worktree" {
			t.Errorf("an agent in the shared checkout has a Worktree fact: %+v", f)
		}
	}
}

func TestAnAgentThatStillRunsOnAClosedIssueCanBeMessagedAsOnAnOpenOne(t *testing.T) {
	closed := closedCard(t)
	open := closedModel()
	open.Issues[0].Status = "open"
	opened, _ := press(open, "w")
	for _, action := range []model.Action{model.AgentCardMessage, model.AgentCardQuickReply} {
		if got, want := closed.AgentCardUnavailable(action), opened.AgentCardUnavailable(action); got != want || got == model.ClosedIssueRefusal {
			t.Errorf("%s on a closed Issue: %q, on an open one %q", action, got, want)
		}
	}
}

func TestAStartsWorktreeReadDoesNotCancelAPendingWOnAClosedIssue(t *testing.T) {
	asked, cmds := press(closedModel(), "w")
	ask, _ := agentCmd[model.ReadIssueWorktree](cmds)
	// A start's own read of the Issue worktree supersedes the one the shared numbering holds.
	asked, _ = model.Update(asked, model.AgentStarted{Entry: model.AgentEntry{IssueUID: "a", Block: "2", Branch: "omp/ab12-a"}})
	after, _ := model.Update(asked, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a", Worktree: gitWorktree})
	if after.TopCard() != model.CardAgent {
		t.Errorf("w ended with card %v, toast %+v; want the card", after.TopCard(), after.Toast)
	}
	none, cmds := press(closedModel(), "w")
	ask, _ = agentCmd[model.ReadIssueWorktree](cmds)
	none, _ = model.Update(none, model.AgentStarted{Entry: model.AgentEntry{IssueUID: "a", Block: "2", Branch: "omp/ab12-a"}})
	none, _ = model.Update(none, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a"})
	if none.TopCard() == model.CardAgent || none.Toast == nil {
		t.Errorf("w on a closed Issue with no worktree ended with card %v, toast %+v; want the toast", none.TopCard(), none.Toast)
	}
}

func TestALateAnswerToWOpensTheCardOfAReopenedIssueAndIsDroppedWhenAnotherCardIsOpen(t *testing.T) {
	asked, cmds := press(closedModel(), "w")
	ask, _ := agentCmd[model.ReadIssueWorktree](cmds)
	reopened := asked
	reopened.Issues = append([]model.Issue(nil), asked.Issues...)
	reopened.Issues[0].Status = "open"
	after, _ := model.Update(reopened, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a"})
	if after.TopCard() != model.CardAgent || after.Toast != nil {
		t.Errorf("a reopened Issue: card %v, toast %+v; want the card and no toast", after.TopCard(), after.Toast)
	}
	busy := asked
	busy.AgentCard.Open, busy.AgentCard.IssueUID = true, "b"
	dropped, _ := model.Update(busy, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a", Worktree: gitWorktree})
	if dropped.AgentCard.IssueUID != "b" || dropped.Toast != nil {
		t.Errorf("another card open: card on %q, toast %+v; want the answer dropped", dropped.AgentCard.IssueUID, dropped.Toast)
	}
}

func TestTheRemovalAsksAgainWhetherAnAgentRunsInTheWorktreeWhenYIsPressed(t *testing.T) {
	m := worktreeCard(gitWorktree)
	asking, _ := press(m, "shift+w")
	if asking.CurrentMode() != model.ModeAgentCardWorktreeRemove {
		t.Fatal("shift+w did not ask")
	}
	asking.AgentMapping = []model.AgentEntry{{IssueUID: "a", Block: "5", Worktree: gitWorktree.Path, Branch: gitWorktree.Branch, Backend: "git"}}
	after, cmds := press(asking, "y")
	if _, removed := agentCmd[model.RemoveIssueWorktree](cmds); removed || after.Notice == "" {
		t.Errorf("cmds %#v, notice %q; want a refusal, no removal", cmds, after.Notice)
	}
}

func TestTheCardAsksForTheWorktreeAgainWhenAnAgentOfItsIssueGoes(t *testing.T) {
	m := worktreeCard(gitWorktree, model.AgentEntry{IssueUID: "a", Block: "5", Worktree: gitWorktree.Path, Branch: gitWorktree.Branch, Backend: "git"})
	_, cmds := model.Update(m, model.AgentsRefreshed{Agents: nil})
	if _, asked := agentCmd[model.ReadIssueWorktree](cmds); !asked {
		t.Errorf("a refresh that lost the agent: cmds %#v, want a worktree read", cmds)
	}
	_, cmds = model.Update(m, model.AgentClosed{Block: "5", Agents: nil})
	if _, asked := agentCmd[model.ReadIssueWorktree](cmds); !asked {
		t.Errorf("a close: cmds %#v, want a worktree read", cmds)
	}
}

func TestTheWorktreeLineNamesARebaseInProgress(t *testing.T) {
	w := model.IssueWorktree{Found: true, Backend: "git", Branch: "omp/ab12-a", State: "rebasing", Uncommitted: true}
	if got := model.IssueWorktreeText(w); got != "worktree omp/ab12-a · git · rebasing · uncommitted changes" {
		t.Errorf("line %q", got)
	}
}

func TestALateAnswerToWIsDroppedWhenAnyCardOrTheHelpSheetCoversThePane(t *testing.T) {
	asked, cmds := press(closedModel(), "w")
	ask, _ := agentCmd[model.ReadIssueWorktree](cmds)
	covered := asked
	covered.HelpOpen = true
	dropped, _ := model.Update(covered, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a", Worktree: gitWorktree})
	if dropped.AgentCard.Open || dropped.Toast != nil {
		t.Errorf("the help sheet open: card open %v, toast %+v; want the answer dropped", dropped.AgentCard.Open, dropped.Toast)
	}
}

func TestYAfterTheWorktreeWentSaysThereIsNoWorktreeInsteadOfClosingSilently(t *testing.T) {
	asking, _ := press(worktreeCard(gitWorktree), "shift+w")
	if asking.CurrentMode() != model.ModeAgentCardWorktreeRemove {
		t.Fatal("shift+w did not ask")
	}
	// Another start's cleanup removed it while the question was open, and the card's read said so.
	asking.IssueWorktrees.Worktree = model.IssueWorktree{}
	after, cmds := press(asking, "y")
	if _, removed := agentCmd[model.RemoveIssueWorktree](cmds); removed || after.AgentCard.Open ||
		after.Notice != model.Refused("remove", "the worktree", model.Clause(model.NoWorktreeReason)) {
		t.Errorf("cmds %#v, card open %v, notice %q; want the no-worktree refusal", cmds, after.AgentCard.Open, after.Notice)
	}
}

func TestYWhenTheIssueIsNotLoadedSaysSoInsteadOfClosingSilently(t *testing.T) {
	asking, _ := press(worktreeCard(gitWorktree), "shift+w")
	if asking.CurrentMode() != model.ModeAgentCardWorktreeRemove {
		t.Fatal("shift+w did not ask")
	}
	asking.Issues = nil
	after, cmds := press(asking, "y")
	want := model.Refused("remove", "the worktree", model.Clause(model.IssueNotLoadedReason))
	if _, removed := agentCmd[model.RemoveIssueWorktree](cmds); removed || after.AgentCard.Open || after.Notice != want {
		t.Errorf("cmds %#v, card open %v, notice %q; want %q", cmds, after.AgentCard.Open, after.Notice, want)
	}
}

func TestASupersededBusyAnswerToWOnAClosedIssueRefusesAndReadsAgain(t *testing.T) {
	asked, cmds := press(closedModel(), "w")
	ask, _ := agentCmd[model.ReadIssueWorktree](cmds)
	// A start's own read supersedes the one `w` waits for, so the answer to `w` is no longer the newest.
	asked, _ = model.Update(asked, model.AgentStarted{Entry: model.AgentEntry{IssueUID: "a", Block: "2", Branch: "omp/ab12-a"}})
	after, cmds := model.Update(asked, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a", Busy: true})
	want := model.Refused("start", "an agent on work#a", model.Clause(model.WorktreeBusyReason))
	if after.TopCard() == model.CardAgent || after.Notice != want {
		t.Errorf("card %v, notice %q; want the busy refusal %q and no card", after.TopCard(), after.Notice, want)
	}
	if !isWaitingRead(cmds) {
		t.Errorf("cmds %#v; want one read that waits for the lock", cmds)
	}
}

// supersededOpening is closedModel after `w`, with a newer read of the Issue's worktree asked since (a start finished), and the
// request of the answer `w` waits for. The Pane knew the Issue's worktree before.
func supersededOpening(t *testing.T) (model.Model, model.ReadIssueWorktree) {
	t.Helper()
	m := closedModel()
	m.IssueWorktrees.IssueUID, m.IssueWorktrees.Worktree = "a", gitWorktree
	asked, cmds := press(m, "w")
	ask, ok := agentCmd[model.ReadIssueWorktree](cmds)
	if !ok {
		t.Fatalf("w sent %#v, want a read", cmds)
	}
	newer, cmds := model.Update(asked, model.AgentStarted{Entry: model.AgentEntry{IssueUID: "a", Block: "9", Branch: "omp/ab12-a"}})
	if newest, ok := agentCmd[model.ReadIssueWorktree](cmds); !ok || newest.Request == ask.Request {
		t.Fatalf("a start sent %#v, want a newer read", cmds)
	}
	return newer, ask
}

func TestABusyAnswerThatIsNotCurrentAsksNoReadThatWaits(t *testing.T) {
	superseded, ask := supersededOpening(t)
	after, cmds := model.Update(superseded, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a", Busy: true})
	if after.TopCard() != model.CardAgent {
		t.Fatalf("card %v; want the Agent card of the worktree the Pane knew", after.TopCard())
	}
	for _, c := range cmds {
		if read, ok := c.(model.ReadIssueWorktree); ok && read.Wait {
			t.Errorf("cmds %#v hold a read that waits for the lock, whose answer the next read would supersede", cmds)
		}
	}
	// The Pane moved on since `w`: the answer is dropped and asks nothing.
	moved, _ := press(superseded, "?")
	if after, cmds := model.Update(moved, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a", Busy: true}); len(cmds) != 0 || after.TopCard() == model.CardAgent {
		t.Errorf("a dropped answer: cmds %#v, card %v; want nothing", cmds, after.TopCard())
	}
}

// busyAfterARefresh is the card of gitWorktree after a stop asked for its worktree again and the answer said the Issue's lock was busy.
func busyAfterARefresh(t *testing.T) model.Model {
	t.Helper()
	m := worktreeCard(gitWorktree, model.AgentEntry{IssueUID: "a", Block: "5", Worktree: gitWorktree.Path})
	asked, cmds := model.Update(m, model.AgentStopped{Block: "5"})
	ask, ok := agentCmd[model.ReadIssueWorktree](cmds)
	if !ok {
		t.Fatalf("a stop sent %#v, want a status ask", cmds)
	}
	busy, _ := model.Update(asked, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a", Busy: true})
	return busy
}

func TestABusyWorktreeReadKeepsTheLastWorktreeWithABusyNoteAndRefusesRemovalSayingSo(t *testing.T) {
	busy := busyAfterARefresh(t)
	w, shown := busy.AgentCardWorktree()
	if !shown || w.Branch != "omp/ab12-a" || !w.Busy {
		t.Fatalf("the card shows %+v, %v; want the last worktree, busy", w, shown)
	}
	if got := model.IssueWorktreeText(w); got != "worktree omp/ab12-a · git · 3 ahead · uncommitted changes · busy" {
		t.Errorf("line %q", got)
	}
	want := model.Refused("remove", "the worktree", model.Clause(model.WorktreeBusyReason))
	// The refusal asks for a fresh read that waits for the lock, so the card does not stay busy.
	if after, cmds := press(busy, "shift+w"); after.Notice != want || !isWaitingRead(cmds) {
		t.Errorf("shift+w: cmds %#v, notice %q; want %q and a read that waits", cmds, after.Notice, want)
	}
	// The question was open when the read came back busy: y refuses too.
	asking, _ := press(worktreeCard(gitWorktree), "shift+w")
	asking.IssueWorktrees.Worktree.Busy = true
	if after, cmds := press(asking, "y"); after.Notice != want || !isWaitingRead(cmds) {
		t.Errorf("y: cmds %#v, notice %q; want %q and a read that waits", cmds, after.Notice, want)
	}
}

// isWaitingRead says cmds are one read of the worktree that waits for the lock.
func isWaitingRead(cmds []model.Cmd) bool {
	ask, ok := agentCmd[model.ReadIssueWorktree](cmds)
	return ok && len(cmds) == 1 && ask.Wait
}

func TestABusyAnswerIsFollowedByOneReadThatWaitsForTheLockAndItsAnswerIsFinal(t *testing.T) {
	m := worktreeCard(gitWorktree, model.AgentEntry{IssueUID: "a", Block: "5", Worktree: gitWorktree.Path})
	asked, cmds := model.Update(m, model.AgentStopped{Block: "5"})
	ask, _ := agentCmd[model.ReadIssueWorktree](cmds)
	if ask.Wait {
		t.Fatal("the first read waits the long time")
	}
	busy, cmds := model.Update(asked, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a", Busy: true})
	reread, ok := agentCmd[model.ReadIssueWorktree](cmds)
	if !ok || !reread.Wait || reread.WorkBranch != "omp/ab12-a" || reread.Request == ask.Request {
		t.Fatalf("a busy answer sent %#v, want one read that waits, for the same branch", cmds)
	}
	// The worktree went while the lock was held: the answer that waited says so, and no line stays.
	gone, cmds := model.Update(busy, model.IssueWorktreeRead{Request: reread.Request, IssueUID: "a", Waited: true})
	if _, shown := gone.AgentCardWorktree(); shown || len(cmds) != 0 {
		t.Errorf("after the final read: shown %v, cmds %#v; want no worktree line and no more reads", shown, cmds)
	}
	// A read that waited and is still busy is the end of it: no loop of reads.
	stuck, cmds := model.Update(busy, model.IssueWorktreeRead{Request: reread.Request, IssueUID: "a", Busy: true, Waited: true})
	if w, _ := stuck.AgentCardWorktree(); !w.Busy || len(cmds) != 0 {
		t.Errorf("a busy answer that waited: %+v, cmds %#v", w, cmds)
	}
}

func TestABusyWorktreeReadIsNotTakenForNoWorktreeWhenWIsPressedOnAClosedIssue(t *testing.T) {
	asked, cmds := press(closedModel(), "w")
	ask, _ := agentCmd[model.ReadIssueWorktree](cmds)
	after, _ := model.Update(asked, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a", Busy: true})
	want := model.Refused("start", "an agent on work#a", model.Clause(model.WorktreeBusyReason))
	if after.TopCard() == model.CardAgent || after.Notice != want {
		t.Errorf("card %v, notice %q; want the busy refusal %q and no card", after.TopCard(), after.Notice, want)
	}
}

func TestALateAnswerToWIsDroppedWhenASearchIsOpenOrTheSelectionMoved(t *testing.T) {
	asked, cmds := press(closedModel(), "w")
	ask, _ := agentCmd[model.ReadIssueWorktree](cmds)
	searching, _ := press(asked, "/")
	if searching.CurrentMode() == asked.CurrentMode() {
		t.Fatal("/ did not open the search")
	}
	dropped, _ := model.Update(searching, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a", Worktree: gitWorktree})
	if dropped.AgentCard.Open || dropped.Toast != nil || dropped.Notice != searching.Notice {
		t.Errorf("search open: card open %v, toast %+v, notice %q; want the answer dropped", dropped.AgentCard.Open, dropped.Toast, dropped.Notice)
	}
	moved := asked
	moved.SelectedUID = "elsewhere"
	dropped, _ = model.Update(moved, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "a", Worktree: gitWorktree})
	if dropped.AgentCard.Open || dropped.Toast != nil {
		t.Errorf("selection moved: card open %v, toast %+v; want the answer dropped", dropped.AgentCard.Open, dropped.Toast)
	}
}
