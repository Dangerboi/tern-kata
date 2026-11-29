package driver_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
)

var restartOwedRemote = model.EmbeddingsStatus{Provider: model.EmbeddingsOff, CanChange: true, Remote: true, Job: &model.EmbeddingsJob{State: model.EmbeddingsRestart}}

// restartAsked is the card open on the restart question, reached by the job's status coming in while the card shows.
func restartAsked(t *testing.T) driver.State {
	t.Helper()
	sent := turnedOn(t, embeddingsCardOpen(t))
	started := step(t, sent.State, model.EmbeddingsTurnedOn{Status: downloading, Connection: sent.State.Model.Connection})
	poll := lastRead(t, started.Cmds)
	s := step(t, started.State, model.EmbeddingsStatusLoaded{Request: poll.Request, Status: restartOwed}).State
	if s.Model.CurrentMode() != model.ModeEmbeddingsRestart {
		t.Fatalf("mode %s, want the restart question", s.Model.CurrentMode())
	}
	return s
}

// The restart question comes up whether the job reaches restart through kata's answer to the turn-on or through a later status read,
// and a job waiting for a restart is not polled.
func TestTheRestartQuestionAppearsWhenTheJobReachesRestartWithTheCardOpen(t *testing.T) {
	s := restartAsked(t)
	wantText(t, "question", wireTextOf(t, s), "Restart the kata daemon now? Other Panes, agents and the worker lose their connection for a moment and reconnect.", "Restart now", "Not now")

	sent := turnedOn(t, embeddingsCardOpen(t))
	out := step(t, sent.State, model.EmbeddingsTurnedOn{Status: restartOwed, Connection: sent.State.Model.Connection})
	wantText(t, "restart after the turn-on", wireTextOf(t, out.State), model.RestartQuestion)
	if _, polled := askedEmbeddings(out.Cmds); polled {
		t.Errorf("a job waiting for a restart is polled: %#v", out.Cmds)
	}
	if out.State.Model.CurrentMode() != model.ModeEmbeddingsRestart {
		t.Errorf("mode %s, want the restart question", out.State.Model.CurrentMode())
	}
}

func TestNClosesTheRestartQuestionAndKeepsTheRestartNeeded(t *testing.T) {
	declined := step(t, restartAsked(t), key("n"))
	if len(declined.Cmds) != 0 || declined.State.Model.TopCard() != model.NoCard {
		t.Fatalf("n sent %#v, card %v; want nothing sent and the card closed", declined.Cmds, declined.State.Model.TopCard())
	}
	closed := declined.State
	wantText(t, "row", wireTextOf(t, closed), "set up · needs a kata daemon restart")
}

func TestACardOpenedWhileARestartIsOwedOnALocalDaemonOpensOnTheRestartQuestion(t *testing.T) {
	sent := turnedOn(t, embeddingsCardOpen(t))
	started := step(t, sent.State, model.EmbeddingsTurnedOn{Status: downloading, Connection: sent.State.Model.Connection})
	poll := lastRead(t, started.Cmds)
	closed := step(t, started.State, key("escape")).State
	if closed.Model.TopCard() != model.NoCard {
		t.Fatal("esc did not close the card mid-download")
	}
	arrived := step(t, closed, model.EmbeddingsStatusLoaded{Request: poll.Request, Status: restartOwed}).State
	if arrived.Model.TopCard() != model.NoCard {
		t.Fatalf("the status reaching restart opened a card: %v", arrived.Model.TopCard())
	}
	opened := step(t, arrived, key("enter"))
	if opened.State.Model.CurrentMode() != model.ModeEmbeddingsRestart || hasCmd[model.RestartKataDaemon](opened.Cmds) {
		t.Errorf("enter gave mode %s and sent %#v, want the restart question and no restart", opened.State.Model.CurrentMode(), opened.Cmds)
	}
	wantText(t, "question", wireTextOf(t, opened.State), model.RestartQuestion)
}

func TestROnTheRowIsOfferedOnlyWhileARestartIsOwed(t *testing.T) {
	for name, tc := range map[string]struct {
		status model.EmbeddingsStatus
		offers bool
	}{
		"owed":        {restartOwed, true},
		"remote":      {restartOwedRemote, false},
		"off":         {offWithDownload, false},
		"downloading": {downloading, false},
	} {
		s := embeddingsRowOn(t, tc.status)
		footer, sheet := offered(s.Model, "r")
		if footer != tc.offers || sheet != tc.offers {
			t.Errorf("%s: footer lists r %v, help sheet %v, want both %v", name, footer, sheet, tc.offers)
		}
		if !tc.offers {
			if out := step(t, s, key("r")); out.State.Model.TopCard() == model.CardEmbeddings || len(out.Cmds) != 0 {
				t.Errorf("%s: r opened the card or sent %#v", name, out.Cmds)
			}
		}
	}
}

func TestYSendsExactlyOneRestartAndItsSuccessReadsTheStatusAgain(t *testing.T) {
	out := step(t, restartAsked(t), key("y"))
	want := []model.Cmd{model.RestartKataDaemon{Workspace: out.State.Model.Workspace, Connection: out.State.Model.Connection}}
	if !equalCmds(out.Cmds, want) {
		t.Fatalf("y sent %#v, want %#v", out.Cmds, want)
	}
	wantText(t, "restarting", wireTextOf(t, out.State), "Restarting kata daemon…")
	for _, chords := range [][]string{{"escape", "enter", "y"}, {"escape", "r", "y"}} {
		inputs := make([]any, len(chords))
		for i, c := range chords {
			inputs[i] = key(c)
		}
		if again := feed(t, out.State, inputs...); hasCmd[model.RestartKataDaemon](again.Cmds) {
			t.Errorf("%s sent a second restart while the first is out", strings.Join(chords, ", "))
		}
	}
	done := step(t, out.State, model.KataDaemonRestarted{Connection: out.State.Model.Connection})
	if read := lastRead(t, done.Cmds); read.After != 0 {
		t.Errorf("read after %v, want at once", read.After)
	}
	if !done.State.Model.Embeddings.Restarting {
		t.Error("the restart stopped counting as out before the status read after it answered")
	}
	if footer, _ := offered(step(t, done.State, key("escape")).State.Model, "r"); footer {
		t.Error("the row offers r again between the restart's answer and the status read")
	}
	read := step(t, done.State, model.EmbeddingsStatusLoaded{Request: lastRead(t, done.Cmds).Request, Status: model.EmbeddingsStatus{Provider: model.EmbeddingsBuiltIn}})
	if read.State.Model.Embeddings.Restarting {
		t.Error("the restart still counts as out after the status read answered")
	}
}

// kata answers the restart 202 and its helper fails afterwards: the job goes back to the restart it owes, with kata's reason.
func TestARestartKataAcceptedAndThenFailedShowsItsReasonAndOffersTheRestartAgain(t *testing.T) {
	out := step(t, restartAsked(t), key("y"))
	done := step(t, out.State, model.KataDaemonRestarted{Connection: out.State.Model.Connection})
	running := restartOwed
	running.RestartInProgress = true
	polled := step(t, done.State, model.EmbeddingsStatusLoaded{Request: lastRead(t, done.Cmds).Request, Status: running})
	failedStatus := model.EmbeddingsStatus{Provider: model.EmbeddingsOff, CanChange: true, Job: &model.EmbeddingsJob{State: model.EmbeddingsRestart, Error: "could not start the new daemon"}}
	failed := step(t, polled.State, model.EmbeddingsStatusLoaded{Request: lastRead(t, polled.Cmds).Request, Status: failedStatus})
	wantText(t, "failure", wireTextOf(t, failed.State), "Cannot restart the kata daemon: could not start the new daemon.", model.RestartQuestion)
	if failed.State.Model.CurrentMode() != model.ModeEmbeddingsRestart {
		t.Errorf("mode %s, want the restart question again", failed.State.Model.CurrentMode())
	}
	closed := step(t, failed.State, key("escape")).State
	wantText(t, "row", wireTextOf(t, closed), "could not start the new daemon")
}

func TestAFailedRestartShowsKatasLineOnTheCardAndOffersNoSecondRestartUntilAsked(t *testing.T) {
	out := step(t, restartAsked(t), key("y"))
	failed := step(t, out.State, model.KataDaemonRestarted{Err: errors.New("daemon is not running"), Connection: out.State.Model.Connection})
	wantText(t, "failure", wireTextOf(t, failed.State), "Cannot restart the kata daemon: daemon is not running.", "set up · needs a kata daemon restart")
	if _, read := askedEmbeddings(failed.Cmds); !read || len(failed.Cmds) != 1 {
		t.Errorf("a failure sent %#v, want the status read again", failed.Cmds)
	}
	if again := step(t, step(t, failed.State, key("escape")).State, key("r")); again.State.Model.CurrentMode() != model.ModeEmbeddingsRestart {
		t.Errorf("r after a failure gave mode %s, want the question", again.State.Model.CurrentMode())
	}
}

func TestAFailedRestartAnsweringAfterTheCardClosedShowsOnTheConfigPage(t *testing.T) {
	out := step(t, restartAsked(t), key("y"))
	closed := step(t, out.State, key("escape")).State
	failed := step(t, closed, model.KataDaemonRestarted{Err: errors.New("daemon is not running"), Connection: closed.Model.Connection})
	if c := failed.State.Model.ConfigPage; !c.MessageErr || !strings.Contains(c.Message, "daemon is not running") {
		t.Errorf("message %q (error %v), want kata's line", c.Message, c.MessageErr)
	}
}

func TestARemoteDaemonGetsTheInstructionAndNeitherRNorTheQuestion(t *testing.T) {
	row := embeddingsRowOn(t, restartOwedRemote)
	wantText(t, "row", wireTextOf(t, row), "run `kata daemon restart` on that machine")
	opened := step(t, row, key("enter")).State
	wantText(t, "card", wireTextOf(t, opened), "run `kata daemon restart` on that machine")
	if opened.Model.CurrentMode() != model.ModeEmbeddings {
		t.Errorf("mode %s, want no question", opened.Model.CurrentMode())
	}

	remoteOff := model.EmbeddingsStatus{Provider: model.EmbeddingsOff, DownloadBytes: 290_400_000, CanChange: true, Remote: true}
	sent := turnedOn(t, step(t, embeddingsRowOn(t, remoteOff), key("s")).State)
	started := step(t, sent.State, model.EmbeddingsTurnedOn{Status: model.EmbeddingsStatus{Provider: model.EmbeddingsOff, Remote: true, Job: &model.EmbeddingsJob{State: model.EmbeddingsDownloading, Total: 10}}, Connection: sent.State.Model.Connection})
	poll := lastRead(t, started.Cmds)
	arrived := step(t, started.State, model.EmbeddingsStatusLoaded{Request: poll.Request, Status: restartOwedRemote}).State
	if arrived.Model.CurrentMode() == model.ModeEmbeddingsRestart {
		t.Error("a remote daemon's restart state asked the question")
	}
	wantText(t, "arrived", wireTextOf(t, arrived), "run `kata daemon restart` on that machine")
}

func TestALateRestartAnswerOfAnEarlierConnectionIsDropped(t *testing.T) {
	out := step(t, restartAsked(t), key("y"))
	late := step(t, out.State, model.KataDaemonRestarted{Err: errors.New("old daemon"), Connection: out.State.Model.Connection + 1})
	if !late.State.Model.Embeddings.Restarting || len(late.Cmds) != 0 || late.State.Model.EmbeddingsCard.Err != nil {
		t.Errorf("an answer of another connection was taken: restarting %v, cmds %#v", late.State.Model.Embeddings.Restarting, late.Cmds)
	}
}

// A daemon reporting can_restart is restarted through kata's route, also when it runs on another machine.
func TestACanRestartDaemonIsRestartedThroughTheRouteEvenWhenRemote(t *testing.T) {
	for name, remote := range map[string]bool{"local": false, "remote": true} {
		owed := model.EmbeddingsStatus{Provider: model.EmbeddingsOff, CanChange: true, Remote: remote, CanRestart: true, Job: &model.EmbeddingsJob{State: model.EmbeddingsRestart}}
		sent := turnedOn(t, embeddingsCardOpen(t))
		started := step(t, sent.State, model.EmbeddingsTurnedOn{Status: downloading, Connection: sent.State.Model.Connection})
		asked := step(t, started.State, model.EmbeddingsStatusLoaded{Request: lastRead(t, started.Cmds).Request, Status: owed}).State
		if asked.Model.CurrentMode() != model.ModeEmbeddingsRestart {
			t.Fatalf("%s: mode %s, want the restart question", name, asked.Model.CurrentMode())
		}
		out := step(t, asked, key("y"))
		want := []model.Cmd{model.RestartKataDaemon{Workspace: out.State.Model.Workspace, Route: true, Connection: out.State.Model.Connection}}
		if !equalCmds(out.Cmds, want) {
			t.Errorf("%s: y sent %#v, want %#v", name, out.Cmds, want)
		}
	}
}

func TestARemoteDaemonThatCannotRestartIsStillToldToRestartItOnItsMachine(t *testing.T) {
	wantText(t, "row", wireTextOf(t, embeddingsRowOn(t, restartOwedRemote)), "set up · needs a kata daemon restart · run `kata daemon restart` on that machine")
}

// The first answer to the status read after a restart ends the restart, whatever it says: a daemon that does not come back shows
// the read's error, not "Restarting" for good, and the read goes on being retried.
func TestAFailedStatusReadAfterARestartEndsItAndShowsTheError(t *testing.T) {
	out := step(t, restartAsked(t), key("y"))
	done := step(t, out.State, model.KataDaemonRestarted{Connection: out.State.Model.Connection})
	failed := step(t, done.State, model.EmbeddingsStatusLoaded{Request: lastRead(t, done.Cmds).Request, Err: errors.New("connection refused")})
	if failed.State.Model.Embeddings.Restarting {
		t.Error("the restart still counts as out after the first status read answered with an error")
	}
	wantText(t, "read error", wireTextOf(t, failed.State), "Cannot read search by meaning: connection refused.")
	if retry := lastRead(t, failed.Cmds); retry.After == 0 {
		t.Errorf("the retry after a restart was asked after %v, want a pause", retry.After)
	}
}

// A restart another client asked for that failed is shown on the row with its reason, but it is not this Pane's failure to report.
func TestARestartAnotherClientAskedThatFailedIsNotReportedAsThisPanes(t *testing.T) {
	s, ask := embeddingsPane(t, embeddingsFilesFixture)
	running := restartOwed
	running.RestartInProgress = true
	out := statusAnswered(t, s, ask, running)
	failedStatus := model.EmbeddingsStatus{Provider: model.EmbeddingsOff, CanChange: true, Job: &model.EmbeddingsJob{State: model.EmbeddingsRestart, Error: "could not start the new daemon"}}
	failed := step(t, out.State, model.EmbeddingsStatusLoaded{Request: lastRead(t, out.Cmds).Request, Status: failedStatus})
	if c := failed.State.Model.ConfigPage; c.Message != "" || c.MessageErr {
		t.Errorf("message %q (error %v), want none for another client's restart", c.Message, c.MessageErr)
	}
	if notice := failed.State.Model.Notice; notice != "" {
		t.Errorf("notice %q, want none for another client's restart", notice)
	}
	wantText(t, "row", wireTextOf(t, failed.State), "the last restart failed: could not start the new daemon")
}

// kata words a job's error the same for an account that is not an administrator, naming the turn-on: the row says what fits.
func TestARedactedRestartFailureIsWordedAsARestartFailure(t *testing.T) {
	s, ask := embeddingsPane(t, embeddingsFilesFixture)
	redacted := model.EmbeddingsStatus{Provider: model.EmbeddingsOff, Job: &model.EmbeddingsJob{State: model.EmbeddingsRestart, Error: "Search by meaning could not be turned on. Ask a daemon administrator for details."}}
	out := statusAnswered(t, s, ask, redacted)
	text := wireTextOf(t, out.State)
	wantText(t, "row", text, "the last restart failed: ask a daemon administrator for details")
	if strings.Contains(text, "could not be turned on") {
		t.Errorf("row %q names a turn-on for a failed restart", text)
	}
}

// kata answers a restart with 409 when its restart already happened: the status read after it shows nothing owed, and the card's
// refusal goes with it.
func TestARefusedRestartThatTheStatusShowsAlreadyDoneLeavesNoErrorOnTheCard(t *testing.T) {
	out := step(t, restartAsked(t), key("y"))
	failed := step(t, out.State, model.KataDaemonRestarted{Err: errors.New("the restart already happened"), Connection: out.State.Model.Connection})
	wantText(t, "refusal", wireTextOf(t, failed.State), "Cannot restart the kata daemon: the restart already happened.")
	read := step(t, failed.State, model.EmbeddingsStatusLoaded{Request: lastRead(t, failed.Cmds).Request, Status: model.EmbeddingsStatus{Provider: model.EmbeddingsBuiltIn}})
	if got := wireTextOf(t, read.State); strings.Contains(got, "Cannot restart") {
		t.Errorf("card %q keeps the restart refusal after the status showed nothing owed", got)
	}
}

var restartFailedStatus = model.EmbeddingsStatus{Provider: model.EmbeddingsOff, CanChange: true, Job: &model.EmbeddingsJob{State: model.EmbeddingsRestart, Error: "could not start the new daemon"}}

// restartQuestionAnswered is the card on the restart question and the status read that showed it, so a test can answer that read
// again.
func restartQuestionAnswered(t *testing.T) (driver.State, model.EmbeddingsStatusLoaded) {
	t.Helper()
	sent := turnedOn(t, embeddingsCardOpen(t))
	started := step(t, sent.State, model.EmbeddingsTurnedOn{Status: downloading, Connection: sent.State.Model.Connection})
	poll := lastRead(t, started.Cmds)
	return step(t, started.State, model.EmbeddingsStatusLoaded{Request: poll.Request, Status: restartOwed}).State, model.EmbeddingsStatusLoaded{Request: poll.Request}
}

// The restart is this Pane's to report only once kata has answered 202 to it: a status that arrives between the y and the answer
// is not its outcome.
func TestAStatusAnsweringBetweenTheYAndTheAcceptedRestartIsNotTheRestartsFailure(t *testing.T) {
	s, read := restartQuestionAnswered(t)
	out := step(t, s, key("y"))
	read.Status = restartFailedStatus
	early := step(t, out.State, read)
	if c := early.State.Model.ConfigPage; c.Message != "" || c.MessageErr {
		t.Errorf("message %q (error %v), want none for a status that came before kata accepted the restart", c.Message, c.MessageErr)
	}
	if strings.Contains(wireTextOf(t, early.State), "Cannot restart the kata daemon: could not start the new daemon.") {
		t.Error("a status before the 202 was reported as this restart's failure")
	}
	done := step(t, early.State, model.KataDaemonRestarted{Connection: early.State.Model.Connection})
	running := restartOwed
	running.RestartInProgress = true
	polled := step(t, done.State, model.EmbeddingsStatusLoaded{Request: lastRead(t, done.Cmds).Request, Status: running})
	failed := step(t, polled.State, model.EmbeddingsStatusLoaded{Request: lastRead(t, polled.Cmds).Request, Status: restartFailedStatus})
	wantText(t, "failure", wireTextOf(t, failed.State), "Cannot restart the kata daemon: could not start the new daemon.")
}

// Once the reads that follow the 202 have ended, because nothing shows the status any more, a failure another client's restart
// leaves is not this Pane's to report.
func TestAnotherClientsFailureAfterThisRestartsReadsEndedIsNotReportedAsThisPanes(t *testing.T) {
	s, read := restartQuestionAnswered(t)
	out := step(t, s, key("y"))
	done := step(t, out.State, model.KataDaemonRestarted{Connection: out.State.Model.Connection})
	closed := step(t, step(t, done.State, key("escape")).State, key("escape")).State
	if closed.Model.OnConfig() {
		t.Fatal("the Config Page still shows the status")
	}
	running := restartOwed
	running.RestartInProgress = true
	polled := step(t, closed, model.EmbeddingsStatusLoaded{Request: lastRead(t, done.Cmds).Request, Status: running})
	if _, again := askedEmbeddings(polled.Cmds); again {
		t.Fatal("a status read went on with nothing showing it")
	}
	read.Request = lastRead(t, done.Cmds).Request
	read.Status = restartFailedStatus
	failed := step(t, polled.State, read)
	if c := failed.State.Model.ConfigPage; c.Message != "" || c.MessageErr {
		t.Errorf("message %q (error %v), want none for another client's restart", c.Message, c.MessageErr)
	}
	if notice := failed.State.Model.Notice; notice != "" {
		t.Errorf("notice %q, want none for another client's restart", notice)
	}
}

// A failed status read after a restart ends it whether the daemon refused the connection or kata answered the read with an error
// of its own, and the read goes on being retried.
func TestAStatusReadKataAnsweredWithAnErrorAfterARestartEndsItAndShowsKatasReason(t *testing.T) {
	out := step(t, restartAsked(t), key("y"))
	done := step(t, out.State, model.KataDaemonRestarted{Connection: out.State.Model.Connection})
	failed := step(t, done.State, model.EmbeddingsStatusLoaded{Request: lastRead(t, done.Cmds).Request, Err: errors.New("kata: the daemon is still starting (503)")})
	if failed.State.Model.Embeddings.Restarting {
		t.Error("the restart still counts as out after the first status read answered with kata's error")
	}
	wantText(t, "read error", wireTextOf(t, failed.State), "Cannot read search by meaning: kata: the daemon is still starting (503).")
	if retry := lastRead(t, failed.Cmds); retry.After == 0 {
		t.Errorf("the retry after a restart was asked after %v, want a pause", retry.After)
	}
}

// The status read the notice's restart asked can answer after the card's own restart went out, and it ends the card's "Restarting"
// first. The card's restart is still this Pane's to report once kata answers 202 to it.
func TestACardRestartAnsweringAfterTheNoticesStatusReadStillReportsItsFailure(t *testing.T) {
	s := embeddingsRowOn(t, restartOwed)
	s.Model.Daemon = model.Daemon{Kind: model.DaemonLocal, Version: "v0.23.0"}
	s = step(t, s, model.VersionsChecked{Request: 0, Connection: s.Model.Connection, KataCLI: "v0.24.0", Daemon: "v0.23.0"}).State
	confirmed := step(t, pickNotice(t, s, model.NoticeOldDaemon).State, key("y"))
	noticeRestart, ok := restartCmd(confirmed.Cmds)
	if !ok {
		t.Fatalf("y sent %#v, want the notice's restart", confirmed.Cmds)
	}
	noticeDone := step(t, confirmed.State, model.KataDaemonRestarted{Connection: noticeRestart.Connection})
	noticeRead := lastRead(t, noticeDone.Cmds)

	card := step(t, noticeDone.State, key("enter")).State
	asked := step(t, card, key("y"))
	if _, sent := restartCmd(asked.Cmds); !sent {
		t.Fatalf("the card's y sent %#v, want its own restart", asked.Cmds)
	}
	early := step(t, asked.State, model.EmbeddingsStatusLoaded{Request: noticeRead.Request, Status: restartOwed})
	if early.State.Model.Embeddings.Restarting {
		t.Fatal("the notice's status read did not end Restarting; the interleaving is not reached")
	}
	if again := step(t, early.State, key("y")); hasCmd[model.RestartKataDaemon](again.Cmds) {
		t.Error("a second restart went out while the card's own is unanswered")
	}
	accepted := step(t, early.State, model.KataDaemonRestarted{Connection: early.State.Model.Connection})
	running := restartOwed
	running.RestartInProgress = true
	polled := step(t, accepted.State, model.EmbeddingsStatusLoaded{Request: lastRead(t, accepted.Cmds).Request, Status: running})
	failed := step(t, polled.State, model.EmbeddingsStatusLoaded{Request: lastRead(t, polled.Cmds).Request, Status: restartFailedStatus})
	wantText(t, "failure", wireTextOf(t, failed.State), "Cannot restart the kata daemon: could not start the new daemon.")
}
