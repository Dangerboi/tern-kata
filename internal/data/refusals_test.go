package data

import (
	"strings"
	"testing"

	g "go.kenn.io/kata/pkg/client/generated"
)

func TestRefusedLinkAndCronWritesSayWhyInThePanesWords(t *testing.T) {
	refusal := func(status int64, code, message string, hint *string, data map[string]any) error {
		return g.ErrorEnvelope{Status: status, ErrorData: g.ErrorBody{Code: code, Message: message, Hint: hint, Data: data}}
	}
	for _, tt := range []struct {
		name string
		got  error
		want []string
	}{
		{"link across servers", fieldError(refusal(409, "link_server_mismatch", "can't link: connect project b to the same server as a first", nil,
			map[string]any{"spoke_project": "a", "other_project": "b"})), []string{"Project b is not on the same kata server as a", "Connect b to that server first."}},
		{"link across servers, no projects named", fieldError(refusal(409, "link_server_mismatch", "can't link", nil, nil)), []string{"not on the same kata server"}},
		{"link to a relayed project", fieldError(refusal(409, "relay_link_unsupported", "cross-project links involving a relayed project are unsupported", nil, nil)), []string{"relayed from another kata server"}},
		{"other field refusal keeps kata's words", fieldError(refusal(409, "federated_read_only", "federated spoke project is read-only", nil, nil)), []string{"federated spoke project is read-only"}},
		{"missing cron grant", daemonError(refusal(403, "cron_permission_denied", "cron permission denied",
			new("ask the daemon owner to add you to a team with the define grant (kata cron access show <project>)"), nil)), []string{"only some teams change cron jobs", "\nask the daemon owner to add you to a team with the define grant"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, w := range tt.want {
				if !strings.Contains(tt.got.Error(), w) {
					t.Fatalf("%q, want it to contain %q", tt.got, w)
				}
			}
		})
	}
}
