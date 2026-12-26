package data

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

// TestARefusedLinkSaysWhyInThePanesWords sends each link action through the Gateway to a kata that refuses the link as one
// between kata servers does, so the words reach the Pane whichever way the write is recorded.
func TestARefusedLinkSaysWhyInThePanesWords(t *testing.T) {
	f := newIssueFixture(t)
	other := createIssue(t, f.gateway, f.repo, f.project, "Other")
	for _, tt := range []struct {
		name, code string
		data       map[string]any
		want       []string
	}{
		{"server mismatch", "link_server_mismatch", map[string]any{"spoke_project": "demo", "other_project": "elsewhere"},
			[]string{"Project elsewhere is not on the same kata server as demo", "Connect elsewhere to that server first."}},
		{"server mismatch without the projects", "link_server_mismatch", nil, []string{"not on the same kata server"}},
		{"relayed project", "relay_link_unsupported", nil, []string{"relayed from another kata server"}},
		{"another refusal keeps kata's words", "federated_read_only", nil, []string{"kata's own words"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			hook := func(w http.ResponseWriter, r *http.Request) bool {
				if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/links") {
					return false
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{"status": 409, "error": map[string]any{"code": tt.code, "message": "kata's own words", "data": tt.data}})
				return true
			}
			f.kata.intercept.Store(&hook)
			t.Cleanup(func() { f.kata.intercept.Store(nil) })
			for _, action := range []model.Action{model.SetParentAction, model.AddBlockerAction, model.AddRelatedAction} {
				got := as[model.FieldWritten](t, run(t, f.gateway, model.WriteField{Workspace: f.repo, UID: f.uid, ProjectID: f.project.ID, Actor: "tester", Action: action, Value: other}))
				for _, w := range tt.want {
					if got.Err == nil || !strings.Contains(got.Err.Error(), w) {
						t.Fatalf("%s answered %v, want it to contain %q", action, got.Err, w)
					}
				}
			}
		})
	}
}

func TestARefusedParentCloseNamesEachOpenChildOnceAndNoCommand(t *testing.T) {
	const list = "refusing — issue has 3 open children:\n  ab12  First\n  other#cd34  Second\n"
	const end = "\nClose children first, or scope this issue differently"
	for _, tt := range []struct {
		name, more, hint string
	}{
		{"kata v0.28 with its hint", "  ... (1 more, see all child links with `kata show --json -- 'demo#zz99'`)",
			"Close open children first: demo#ab12, other#cd34 (1 more, see all child links with `kata show --json -- 'demo#zz99'`)"},
		{"an older kata without a hint", "  ... (1 more, see `kata show zz99 --json`)", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body := g.ErrorBody{Code: "parent_has_open_children", Message: list + tt.more + end}
			if tt.hint != "" {
				body.Hint = &tt.hint
			}
			got := daemonError(g.ErrorEnvelope{Status: 409, ErrorData: body}).Error()
			if want := list + "  ... (1 more)" + end; got != want {
				t.Fatalf("%q, want %q", got, want)
			}
		})
	}
}

func TestAMissingCronGrantSaysWhoDecidesAndKatasHint(t *testing.T) {
	refusal := g.ErrorEnvelope{Status: 403, ErrorData: g.ErrorBody{Code: "cron_permission_denied", Message: "cron permission denied",
		Hint: new("ask the daemon owner to add you to a team with the define grant (kata cron access show <project>)")}}
	got := daemonError(refusal).Error()
	for _, w := range []string{"limits who may change cron jobs", "\nask the daemon owner to add you to a team with the define grant"} {
		if !strings.Contains(got, w) {
			t.Fatalf("%q, want it to contain %q", got, w)
		}
	}
}
