package driver_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
)

const (
	topBarVersionID = "main.topbar.right.facts.version"
	topBarChipID    = "main.topbar.left.update"
	oldBinaryText   = "tern-kata v0.16.0 is available. Reopen this Pane to use it."
)

// versionPane is a Pane of the given width running tern-kata at version running on a local kata v0.23.0 daemon, first load
// done, and the version check its start asked for.
func versionPane(t *testing.T, cols int, running string) (driver.State, model.CheckVersions) {
	t.Helper()
	started := step(t, driver.State{Model: model.Model{Versions: model.Versions{Running: running}}}, model.Start{Workspace: "/repo"})
	check, ok := askedVersions(started.Cmds)
	if !ok {
		t.Fatalf("the start asked for no version check: %#v", started.Cmds)
	}
	s := step(t, started.State, resize(cols)).State
	project := model.Project{ID: 7, UID: "p", Name: "work"}
	s.Model = loadFirst(s.Model, model.ProjectLoaded{Project: project, Daemon: model.Daemon{Kind: model.DaemonLocal, Version: "v0.23.0"}},
		model.SnapshotLoaded{Snapshot: model.Snapshot{Catalog: []model.CatalogProject{{Project: project}}}})
	return s, check
}

func askedVersions(cmds []model.Cmd) (model.CheckVersions, bool) {
	for _, cmd := range cmds {
		if check, ok := cmd.(model.CheckVersions); ok {
			return check, true
		}
	}
	return model.CheckVersions{}, false
}

// checked answers check with what the session host holds, and returns the step and the next check it asks for.
func checked(t *testing.T, s driver.State, check model.CheckVersions, answer model.VersionsChecked) (driver.Output, model.CheckVersions) {
	t.Helper()
	answer.Request, answer.Connection = check.Request, check.Connection
	out := step(t, s, answer)
	next, ok := askedVersions(out.Cmds)
	if !ok {
		t.Fatalf("the answer asked for no further check: %#v", out.Cmds)
	}
	return out, next
}

// chip is the top bar's update chip, "" while no notice holds.
func chip(t *testing.T, s driver.State) string {
	t.Helper()
	text, _ := nodeText(t, s, topBarChipID)
	return text
}

func TestTheTopBarShowsTheBinarysVersionAfterTheDaemon(t *testing.T) {
	s, _ := versionPane(t, 200, "v0.15.0")
	if got, ok := nodeText(t, s, topBarVersionID); !ok || got != " · tern-kata v0.15.0" {
		t.Fatalf("version cell %q (drawn %v), want tern-kata v0.15.0 after the Daemon's facts", got, ok)
	}
	if kind, _ := nodeText(t, s, "main.topbar.right.facts.fact0"); kind != "local" {
		t.Errorf("kind cell %q", kind)
	}
	if kata, _ := nodeText(t, s, "main.topbar.right.facts.fact1"); kata != " · kata v0.23.0" {
		t.Errorf("kata cell %q", kata)
	}
}

func TestAReplacedBinaryShowsTheChipAndAMenuEntryButNoToast(t *testing.T) {
	s, check := versionPane(t, 200, "v0.15.0")
	if got := chip(t, s); got != "" {
		t.Fatalf("chip before any notice: %q", got)
	}
	out, next := checked(t, s, check, model.VersionsChecked{Installed: "v0.16.0", KataCLI: "v0.23.0", Daemon: "v0.23.0"})
	if next.After != model.VersionCheckEvery {
		t.Errorf("next check after %s, want %s", next.After, model.VersionCheckEvery)
	}
	if got := chip(t, out.State); got != "↑ tern-kata v0.16.0" {
		t.Errorf("chip %q, want the new version", got)
	}
	if toast := out.State.Model.Toast; toast != nil {
		t.Fatalf("toast %+v, want none: the chip is the notice", toast)
	}
	menu := step(t, out.State, openMenu).State
	wantText(t, "Menu", wireTextOf(t, menu), "tern-kata v0.16.0 is available", "Reopen this Pane")
	if picked := pickNotice(t, out.State, model.NoticeOldBinary).State; picked.Model.Notice != oldBinaryText {
		t.Errorf("the pick's Notice %q, want %q", picked.Model.Notice, oldBinaryText)
	}
}

// The Pane claims an old binary only on two versions it can compare that differ: a build without a stamped version never does.
func TestNoOldBinaryNoticeWithoutTwoDifferentStampedVersions(t *testing.T) {
	for name, tc := range map[string]struct{ running, installed string }{
		"unchanged":         {"v0.15.0", ""},
		"same version":      {"v0.15.0", "v0.15.0"},
		"unstamped running": {"dev", "v0.16.0"},
		"unstamped new":     {"v0.15.0", "dev"},
	} {
		t.Run(name, func(t *testing.T) {
			s, check := versionPane(t, 200, tc.running)
			out, _ := checked(t, s, check, model.VersionsChecked{Installed: tc.installed, KataCLI: "v0.23.0", Daemon: "v0.23.0"})
			if chip(t, out.State) != "" || out.State.Model.Toast != nil {
				t.Errorf("chip %q, toast %+v; want no notice", chip(t, out.State), out.State.Model.Toast)
			}
		})
	}
}

// pickNotice opens the Menu and picks its entry for the notice of kind.
func pickNotice(t *testing.T, s driver.State, kind model.VersionNoticeKind) driver.Output {
	t.Helper()
	menu := step(t, s, openMenu).State
	for _, entry := range menu.Model.PickerEntries() {
		if entry.Kind == model.EntryNotice && model.VersionNoticeKind(entry.Index) == kind {
			return step(t, menu, model.PickerSelected{Key: entry.Key()})
		}
	}
	t.Fatalf("the Menu lists no entry for notice %d: %+v", kind, menu.Model.PickerEntries())
	return driver.Output{}
}

func restartCmd(cmds []model.Cmd) (model.RestartKataDaemon, bool) {
	for _, cmd := range cmds {
		if restart, ok := cmd.(model.RestartKataDaemon); ok {
			return restart, true
		}
	}
	return model.RestartKataDaemon{}, false
}

func TestADaemonOlderThanTheKataCLIIsRestartedFromItsMenuEntryAndTheNoticeClears(t *testing.T) {
	s, check := versionPane(t, 200, "v0.15.0")
	out, _ := checked(t, s, check, model.VersionsChecked{KataCLI: "v0.24.0", Daemon: "v0.23.0"})
	if toast := out.State.Model.Toast; toast != nil {
		t.Fatalf("toast %+v, want none", toast)
	}
	if got := chip(t, out.State); got != "↑ kata daemon" {
		t.Fatalf("chip %q", got)
	}
	menu := step(t, out.State, openMenu).State
	wantText(t, "Menu", wireTextOf(t, menu), "kata daemon v0.23.0 is older than kata v0.24.0", "Restart the daemon…")

	asked := pickNotice(t, out.State, model.NoticeOldDaemon)
	if _, sent := restartCmd(asked.Cmds); sent {
		t.Fatalf("the pick restarted the daemon without asking: %#v", asked.Cmds)
	}
	wantText(t, "question", wireTextOf(t, asked.State), model.RestartQuestion)

	confirmed := step(t, asked.State, key("y"))
	restart, sent := restartCmd(confirmed.Cmds)
	if !sent || restart.Workspace != "/repo" {
		t.Fatalf("y sent %#v, want one RestartKataDaemon for /repo", confirmed.Cmds)
	}
	if again := step(t, confirmed.State, key("y")); len(again.Cmds) != 0 {
		t.Errorf("a second y while the restart is out sent %#v", again.Cmds)
	}
	restarted := step(t, confirmed.State, model.KataDaemonRestarted{Connection: restart.Connection})
	recheck, ok := askedVersions(restarted.Cmds)
	if !ok || recheck.After != 0 {
		t.Fatalf("the restart asked for %#v, want a version check at once", restarted.Cmds)
	}
	cleared, _ := checked(t, restarted.State, recheck, model.VersionsChecked{KataCLI: "v0.24.0", Daemon: "v0.24.0"})
	if got := chip(t, cleared.State); got != "" {
		t.Errorf("the chip stays after the restart: %q", got)
	}
	if kata, _ := nodeText(t, cleared.State, "main.topbar.right.facts.fact1"); kata != " · kata v0.24.0" {
		t.Errorf("kata cell %q, want the restarted daemon's version", kata)
	}
}

func TestAFailedRestartSaysWhyAndKeepsTheNotice(t *testing.T) {
	s, check := versionPane(t, 200, "v0.15.0")
	out, _ := checked(t, s, check, model.VersionsChecked{KataCLI: "v0.24.0", Daemon: "v0.23.0"})
	confirmed := step(t, pickNotice(t, out.State, model.NoticeOldDaemon).State, key("y"))
	restart, _ := restartCmd(confirmed.Cmds)
	failed := step(t, confirmed.State, model.KataDaemonRestarted{Err: errors.New("kata is not on PATH"), Connection: restart.Connection}).State
	wantText(t, "Pane", wireTextOf(t, failed), "Cannot restart the kata daemon: kata is not on PATH.")
	if got := chip(t, failed); got == "" {
		t.Errorf("the chip went with a failed restart")
	}
}

// A remote daemon is restarted on its own machine, so the session host's kata says nothing about it.
func TestARemoteDaemonGetsNoDaemonNotice(t *testing.T) {
	s, check := versionPane(t, 200, "v0.15.0")
	s.Model.Daemon.Kind = model.DaemonRemote
	out, _ := checked(t, s, check, model.VersionsChecked{KataCLI: "v0.24.0", Daemon: "v0.23.0"})
	if _, ok := out.State.Model.NoticeOf(model.NoticeOldDaemon); ok || out.State.Model.Toast != nil {
		t.Errorf("a remote daemon got the notice; toast %+v", out.State.Model.Toast)
	}
}

// After `kata update` the release notice gives way to the daemon's: the CLI is new, the daemon still the old one.
func TestANewerKataReleaseShowsItsNoticeUntilKataIsUpdated(t *testing.T) {
	s, check := versionPane(t, 200, "v0.15.0")
	out, next := checked(t, s, check, model.VersionsChecked{KataCLI: "v0.23.0", KataLatest: "v0.24.0", Daemon: "v0.23.0"})
	const text = "kata v0.24.0 is available. Run kata update to install it."
	if got := chip(t, out.State); got != "↑ kata v0.24.0" {
		t.Fatalf("chip %q", got)
	}
	wantText(t, "Menu", wireTextOf(t, step(t, out.State, openMenu).State), "kata v0.24.0 is available", "kata update")
	if picked := pickNotice(t, out.State, model.NoticeKataRelease).State; picked.Model.Notice != text {
		t.Errorf("the pick's Notice %q, want %q", picked.Model.Notice, text)
	}

	updated, _ := checked(t, out.State, next, model.VersionsChecked{KataCLI: "v0.24.0", KataLatest: "v0.24.0", Daemon: "v0.23.0"})
	if _, ok := updated.State.Model.NoticeOf(model.NoticeKataRelease); ok {
		t.Error("the release notice stays once kata is at that release")
	}
	if _, ok := updated.State.Model.NoticeOf(model.NoticeOldDaemon); !ok {
		t.Error("no daemon notice after kata was updated under a running daemon")
	}
}

// A build after a tag counts as that release (kataversion.Base): a dev daemon at the CLI's tag is not older, and a dev CLI at the
// latest release's tag has nothing newer to update to. Only a later release raises either notice.
func TestKataDevBuildsCountAsTheirTagInTheKataNotices(t *testing.T) {
	for name, tc := range map[string]struct {
		cli, latest, daemon   string
		daemonNotice, release bool
	}{
		"daemon built after the CLI's tag":     {cli: "v0.24.0", daemon: "v0.24.0-3-gabc"},
		"CLI built after the latest tag":       {cli: "v0.24.0-3-gabc", latest: "v0.24.0", daemon: "v0.24.0-3-gabc"},
		"CLI built dirty after the latest tag": {cli: "v0.24.0-dirty", latest: "v0.24.0", daemon: "v0.24.0-dirty"},
		"CLI a pre-release of the latest":      {cli: "v0.24.0-rc.1", latest: "v0.24.0", daemon: "v0.24.0-rc.1"},
		"daemon built before a later CLI":      {cli: "v0.24.1", daemon: "v0.24.0-3-gabc", daemonNotice: true},
		"CLI built before a later release":     {cli: "v0.24.0-3-gabc", latest: "v0.24.1", daemon: "v0.24.0-3-gabc", release: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, check := versionPane(t, 200, "v0.15.0")
			out, _ := checked(t, s, check, model.VersionsChecked{KataCLI: tc.cli, KataLatest: tc.latest, Daemon: tc.daemon})
			if _, ok := out.State.Model.NoticeOf(model.NoticeOldDaemon); ok != tc.daemonNotice {
				t.Errorf("daemon notice %v, want %v", ok, tc.daemonNotice)
			}
			if _, ok := out.State.Model.NoticeOf(model.NoticeKataRelease); ok != tc.release {
				t.Errorf("release notice %v, want %v", ok, tc.release)
			}
		})
	}
}

// The chip sits in the title's cell, which never shrinks: the narrowest Pane that draws the top bar still shows it, while the
// version, like the Daemon's, is left out below FoldedLegendCols.
func TestTheChipStaysAtTheNarrowestWidth(t *testing.T) {
	s, check := versionPane(t, model.MinCols, "v0.15.0")
	out, _ := checked(t, s, check, model.VersionsChecked{Installed: "v0.16.0", KataCLI: "v0.23.0", Daemon: "v0.23.0"})
	if got := chip(t, out.State); got == "" {
		t.Errorf("no chip at %d columns", model.MinCols)
	}
	if _, drawn := nodeText(t, out.State, topBarVersionID); drawn {
		t.Errorf("the version is drawn at %d columns", model.MinCols)
	}
}

// noticeRestartOut is a Pane that said y to the daemon notice's restart, and the restart it sent.
func noticeRestartOut(t *testing.T) (driver.State, model.RestartKataDaemon) {
	t.Helper()
	s, check := versionPane(t, 200, "v0.15.0")
	out, _ := checked(t, s, check, model.VersionsChecked{KataCLI: "v0.24.0", Daemon: "v0.23.0"})
	confirmed := step(t, pickNotice(t, out.State, model.NoticeOldDaemon).State, key("y"))
	restart, ok := restartCmd(confirmed.Cmds)
	if !ok {
		t.Fatalf("y sent %#v, want the restart", confirmed.Cmds)
	}
	return confirmed.State, restart
}

// A switch drops the old daemon's restart answer, so the restart it was waiting for must not hold the next one back.
func TestADaemonSwitchEndsTheNoticesRestartOut(t *testing.T) {
	s, restart := noticeRestartOut(t)
	switched := switchedAnswer(t, s).State
	late := step(t, switched, model.KataDaemonRestarted{Connection: restart.Connection}).State
	project := model.Project{ID: 7, UID: "p", Name: "work"}
	late.Model = loadFirst(late.Model, model.ProjectLoaded{Connection: late.Model.Connection, Project: project, Daemon: model.Daemon{Name: "home", Kind: model.DaemonLocal, Version: "v0.23.0"}},
		model.SnapshotLoaded{Snapshot: model.Snapshot{Catalog: []model.CatalogProject{{Project: project}}}})
	again := step(t, pickNotice(t, late, model.NoticeOldDaemon).State, key("y"))
	if _, sent := restartCmd(again.Cmds); !sent {
		t.Errorf("y on the new daemon's notice sent %#v, notice %q; want a restart", again.Cmds, again.State.Model.Notice)
	}
}

// While the notice's restart is out the card's y says why it waits, and the restart's success reads the card's status again,
// so the card no longer offers a restart that has just happened.
func TestTheNoticesRestartSettlesTheSearchByMeaningCard(t *testing.T) {
	s := embeddingsRowOn(t, restartOwed)
	s.Model.Daemon = model.Daemon{Kind: model.DaemonLocal, Version: "v0.23.0"}
	s = step(t, s, model.VersionsChecked{Request: 0, Connection: s.Model.Connection, KataCLI: "v0.24.0", Daemon: "v0.23.0"}).State
	confirmed := step(t, pickNotice(t, s, model.NoticeOldDaemon).State, key("y"))
	restart, ok := restartCmd(confirmed.Cmds)
	if !ok {
		t.Fatalf("y sent %#v, want the notice's restart", confirmed.Cmds)
	}
	card := step(t, confirmed.State, key("enter")).State
	if card.Model.CurrentMode() != model.ModeEmbeddingsRestart {
		t.Fatalf("mode %s, want the card's restart question", card.Model.CurrentMode())
	}
	waited := step(t, card, key("y"))
	if _, sent := restartCmd(waited.Cmds); sent {
		t.Fatalf("the card's y sent a second restart: %#v", waited.Cmds)
	}
	wantText(t, "card", wireTextOf(t, waited.State), "The kata daemon is restarting; wait for it.")
	done := step(t, waited.State, model.KataDaemonRestarted{Connection: restart.Connection})
	if _, ok := askedEmbeddings(done.Cmds); !ok {
		t.Errorf("the restart's success sent %#v, want the search by meaning status read again", done.Cmds)
	}
	if strings.Contains(wireTextOf(t, done.State), "wait for it") {
		t.Error("the card still says the daemon is restarting after the restart ended")
	}
	failed := step(t, waited.State, model.KataDaemonRestarted{Err: errors.New("boom"), Connection: restart.Connection})
	if strings.Contains(wireTextOf(t, failed.State), "wait for it") {
		t.Error("the card still says the daemon is restarting after the restart failed")
	}
}
