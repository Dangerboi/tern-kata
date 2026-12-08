package view

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/stencil-hq/tern-sdk/go/tern/ui"
)

func TestIssueStateToneIsNeverAccentOrSuccess(t *testing.T) {
	if got := issueStateTone(false); got != ui.ToneNeutral {
		t.Errorf("open = %q, want neutral", got)
	}
	if got := issueStateTone(true); got != ui.ToneMuted {
		t.Errorf("closed = %q, want muted", got)
	}
}

func TestPriorityRamp(t *testing.T) {
	for _, tc := range []struct {
		p    *int64
		text string
		tone ui.Tone
	}{
		{nil, "", ui.ToneMuted},
		{ptrTo(0), "P0", ui.ToneError},
		{ptrTo(1), "P1", ui.ToneUser},
		{ptrTo(2), "P2", ui.ToneWarning},
		{ptrTo(3), "P3", ui.ToneInfo},
		{ptrTo(4), "P4", ui.ToneMuted},
	} {
		if text, tone := priorityText(tc.p); text != tc.text || tone != tc.tone {
			t.Errorf("priorityText(%v) = %q, %q; want %q, %q", tc.p, text, tone, tc.text, tc.tone)
		}
	}
}

func ptrTo(n int64) *int64 { return &n }

func TestColumnToneIsByColumn(t *testing.T) {
	for column, want := range map[string]ui.Tone{
		model.ColumnOpen:       ui.ToneMuted,
		model.ColumnInProgress: ui.TonePending,
		model.ColumnAttention:  ui.ToneWarning,
		model.ColumnDone:       ui.ToneSuccess,
	} {
		if got := columnTone(column); got != want {
			t.Errorf("columnTone(%q) = %q, want %q", column, got, want)
		}
	}
}

func TestOwnerSpanIsPlainAndUnassignedMuted(t *testing.T) {
	if got := ownerSpan("dana"); !reflect.DeepEqual(got, (ui.Span{T: "dana"})) {
		t.Errorf("owner = %+v", got)
	}
	if got := ownerSpan(""); !reflect.DeepEqual(got, (ui.Span{T: "unassigned", S: "muted"})) {
		t.Errorf("no owner = %+v", got)
	}
}

func TestRunStateTone(t *testing.T) {
	for state, want := range map[string]ui.Tone{
		"succeeded": ui.ToneSuccess, "failed": ui.ToneError,
		"held": ui.ToneWarning, "paused": ui.ToneWarning, "expired": ui.ToneWarning,
		"running": ui.TonePending, "pending": ui.TonePending,
		"cancelled": ui.ToneMuted, "something-new": ui.ToneMuted,
	} {
		if got := runStateTone(state); got != want {
			t.Errorf("runStateTone(%q) = %q, want %q", state, got, want)
		}
	}
}

// Tern's surface stylesheet parser rejects at-rules, and a rejected sheet keeps the Pane from starting.
func TestStyleSheetHasNoAtRules(t *testing.T) {
	if strings.Contains(CSS, "@") {
		t.Error("the style sheet contains an at-rule, which Tern's surface parser refuses")
	}
}
