package data

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"go.kenn.io/kata/pkg/client"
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
