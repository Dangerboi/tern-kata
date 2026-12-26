package data

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestCreateOfATakenTitleIsRefusedUntilForced(t *testing.T) {
	gateway := newGateway(t, newLocator(startKata(t, "0.28.0").target()))
	workspace, saved := project(t, gateway, "demo")
	createIssue(t, gateway, workspace, saved, "Fix the login page")
	cmd := model.CreateIssueCmd{Workspace: workspace, Actor: "tester", ProjectID: saved.ID, Title: "Fix the login page", Body: "another body", Key: "run1-1"}
	refused := as[model.IssueCreated](t, run(t, gateway, cmd))
	refusal, ok := errors.AsType[model.DuplicateIssue](refused.Err)
	if !ok || len(refusal.Issues) != 1 || refusal.Issues[0].ShortID == "" || refusal.Issues[0].Status != "open" || refusal.Issues[0].Title != "Fix the login page" {
		t.Fatalf("refusal %#v", refused.Err)
	}
	if strings.Contains(refusal.Message, "--force-new") {
		t.Fatalf("message %q names a CLI flag", refusal.Message)
	}
	cmd.Force = true
	if forced := as[model.IssueCreated](t, run(t, gateway, cmd)); forced.Err != nil || forced.UID == "" {
		t.Fatalf("forced create %+v", forced)
	}
}

func TestCreateRefusalOfAnotherShapeStillShowsItsMessage(t *testing.T) {
	kata := startKata(t, "0.26.0")
	gateway := newGateway(t, newLocator(kata.target()))
	workspace, saved := project(t, gateway, "demo")
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/issues") {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"status":409,"error":{"code":"duplicate_candidates","message":"1 existing issue matches this title","hint":"pass --force-new","data":{"candidates":[{"issue":{"number":3},"score":1}]}}}`)
		return true
	}
	kata.intercept.Store(&hook)
	refused := as[model.IssueCreated](t, run(t, gateway, model.CreateIssueCmd{Workspace: workspace, Actor: "tester", ProjectID: saved.ID, Title: "Fix the login page"}))
	refusal, ok := errors.AsType[model.DuplicateIssue](refused.Err)
	if !ok || refusal.Error() != "1 existing issue matches this title" || len(refusal.Issues) != 0 {
		t.Fatalf("refusal %#v", refused.Err)
	}
}
