package model

import (
	"fmt"
	"testing"
)

func accountAsks(cmds []Cmd) (asks []LoadAuthCapabilities) {
	for _, cmd := range cmds {
		if ask, ok := cmd.(LoadAuthCapabilities); ok {
			asks = append(asks, ask)
		}
	}
	return asks
}

func TestAWriteRefusedAsReadOnlyAsksTheAccountAgainOnce(t *testing.T) {
	refused := fmt.Errorf("spoke: join failed: %w", ErrWriteRefused)
	for name, msg := range map[string]Msg{
		"an Issue write":   FieldWritten{UID: "a", Err: refused},
		"a federation run": FederationEnrolled{Err: refused},
	} {
		m, cmds := Update(Model{accountAnswered: true}, msg)
		asks := accountAsks(cmds)
		if len(asks) != 1 || !asks[0].Account {
			t.Fatalf("%s: cmds %#v, want the account asked", name, cmds)
		}
		if _, cmds = Update(m, msg); len(accountAsks(cmds)) != 0 {
			t.Errorf("%s: asked again while the ask is out", name)
		}
		m, _ = Update(m, AuthCapabilitiesLoaded{Request: asks[0].Request, Account: true, ReadOnly: true})
		if !m.ReadOnly {
			t.Errorf("%s: the answer did not make the Pane read-only", name)
		}
	}
	if _, cmds := Update(Model{accountAnswered: true}, FieldWritten{UID: "a", Err: ErrDisconnected}); len(accountAsks(cmds)) != 0 {
		t.Errorf("another failure asked the account: %#v", cmds)
	}
}

func TestAPaneThatTakesWritesAgainReconcilesItsAgentRecords(t *testing.T) {
	m := Model{PaneBlock: "9", Workspace: "/repo"}
	answer := func(readOnly bool, err error) []Cmd {
		ask := askAccount(&m).(LoadAuthCapabilities)
		var cmds []Cmd
		m, cmds = Update(m, AuthCapabilitiesLoaded{Request: ask.Request, Account: true, ReadOnly: readOnly, Err: err})
		return cmds
	}
	reconciles := func(cmds []Cmd) (n int) {
		for _, cmd := range cmds {
			if r, ok := cmd.(ReconcileAgents); ok && !r.HeldOnly {
				n++
			}
		}
		return n
	}
	for _, step := range []struct {
		name     string
		readOnly bool
		err      error
		want     int
	}{
		{"first writable answer", false, nil, 0},
		{"read-only", true, nil, 0},
		{"a failed read", false, ErrDisconnected, 0},
		{"writable again", false, nil, 1},
		{"still writable", false, nil, 0},
	} {
		if got := reconciles(answer(step.readOnly, step.err)); got != step.want {
			t.Errorf("%s: %d full reconciles, want %d", step.name, got, step.want)
		}
	}
}

func TestAFailedAccountReadKeepsWhatTheAccountLastAnswered(t *testing.T) {
	m := Model{}
	ask := askAccount(&m).(LoadAuthCapabilities)
	m, _ = Update(m, AuthCapabilitiesLoaded{Request: ask.Request, Account: true, IssueScoped: true, VerifiedSenders: true})
	m, cmds := Update(m, FieldWritten{UID: "a", Err: ErrWriteRefused})
	asks := accountAsks(cmds)
	if len(asks) != 1 {
		t.Fatalf("cmds %#v, want the account asked", cmds)
	}
	m, _ = Update(m, AuthCapabilitiesLoaded{Request: asks[0].Request, Account: true, Err: ErrDisconnected})
	if !m.IssueScoped || !m.VerifiedSenders {
		t.Errorf("IssueScoped %v, VerifiedSenders %v after a failed read, want both kept", m.IssueScoped, m.VerifiedSenders)
	}
}
