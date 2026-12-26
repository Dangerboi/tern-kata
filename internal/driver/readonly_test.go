package driver_test

import (
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestAReadOnlyConnectionCancelsNoRunThroughKataAndStillAbandonsAHeldOne(t *testing.T) {
	running := workflowRun("R1")
	running.Status, running.ExecutorLabel = cronjob.RunRunning, "desktop"
	s := localRunsPane(t, servingWorker(), running).State
	s.Model.ReadOnly = true
	got := step(t, s, key("shift+a"))
	if got.State.Model.Notice != model.ReadOnlyRefusal || len(got.Cmds) != 0 {
		t.Errorf("cancel: notice %q, cmds %#v", got.State.Model.Notice, got.Cmds)
	}

	held := localRunsPane(t, servingWorker(heldRun("R1")), heldKataRun("R1")).State
	held.Model.ReadOnly = true
	abandoned := step(t, held, key("shift+a"))
	if len(abandoned.Cmds) != 1 {
		t.Fatalf("abandon: cmds %#v", abandoned.Cmds)
	}
	if _, ok := abandoned.Cmds[0].(model.AbandonLocalRun); !ok {
		t.Errorf("abandon: cmds %#v", abandoned.Cmds)
	}
}

func TestAReadOnlyConnectionAsksKataForNoRun(t *testing.T) {
	s := jobsPaneWithWorker(t, nil, promptJob("A1", "Triage"))
	s.Model.ReadOnly = true
	got := step(t, s, key("shift+r"))
	if got.State.Model.Notice != model.ReadOnlyRefusal || len(got.Cmds) != 0 {
		t.Errorf("notice %q, cmds %#v", got.State.Model.Notice, got.Cmds)
	}
}

func TestADaemonSwitchForgetsThatTheLastConnectionWasReadOnly(t *testing.T) {
	s := daemonsListed(t)
	s.Model.ReadOnly = true
	if got := switchedTo(t, s, model.Daemon{Name: "home"}); got.State.Model.ReadOnly {
		t.Error("the new daemon is taken for read-only before it was asked")
	}
}

func TestTheTokenCardsAccessFieldAsksForAReadOnlyToken(t *testing.T) {
	out := step(t, validToken(t), key("ctrl+s"))
	if cmd, ok := askedCreateToken(out.Cmds); !ok || cmd.ReadOnly {
		t.Fatalf("the default card asked for %#v, want read and write", out.Cmds)
	}
	s := step(t, validToken(t), model.ChooseMsg{Field: model.TokenAccess, Index: 1}).State
	out = step(t, s, key("ctrl+s"))
	if cmd, ok := askedCreateToken(out.Cmds); !ok || !cmd.ReadOnly {
		t.Fatalf("Read-only asked for %#v", out.Cmds)
	}
}

func TestACredentialShowsItsAccessOnlyWhenTheDaemonReportsOne(t *testing.T) {
	s, load := credentialsAudited(t)
	token := credentialToken(1, "ci", "live", time.Date(2026, 9, 1, 8, 30, 0, 0, time.UTC))
	older := step(t, s, model.CredentialsLoaded{Request: load.Request, Tokens: []model.Credential{token}}).State
	wantNoText(t, "a daemon without access", wireTextOf(t, older), "Access")
	token.Access = "read"
	newer := step(t, s, model.CredentialsLoaded{Request: load.Request, Tokens: []model.Credential{token}}).State
	wantText(t, "a read-only token", wireTextOf(t, newer), "Access", "Read-only")
}
