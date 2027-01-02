package view_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

const inspectorListID = "main.columns.list.page.inspector.viewport"

// subjects are the subject tokens in the role of the list id, none when the list is not drawn.
func subjects(t *testing.T, m model.Model, id string) []string {
	t.Helper()
	role, _ := render(t, m)[id].P["role"].(string)
	var found []string
	for _, token := range strings.Fields(role) {
		if strings.HasPrefix(token, "tern-kata.subject-") {
			found = append(found, token)
		}
	}
	return found
}

func wantSubject(t *testing.T, what string, m model.Model, id, uid string) {
	t.Helper()
	var want []string
	if uid != "" {
		want = []string{"tern-kata.subject-" + uid}
	}
	if got := subjects(t, m, id); !slices.Equal(got, want) {
		t.Errorf("%s: subject tokens = %q, want %q", what, got, want)
	}
}

func TestTheDetailListNamesTheShownIssue(t *testing.T) {
	m := browsing()
	wantSubject(t, "alpha", m, view.DetailScrollID, "alpha")
	renamed := alpha
	renamed.Title, renamed.Status = "Alpha again", "closed"
	wantSubject(t, "alpha updated", apply(m, detailOf(renamed)), view.DetailScrollID, "alpha")

	m = apply(m, model.SelectMsg{UID: beta.UID})
	wantSubject(t, "alpha still drawn while beta loads", m, view.DetailScrollID, "alpha")
	wantSubject(t, "beta", apply(m, detailOf(beta)), view.DetailScrollID, "beta")

	// Two Projects' Issues read alike in their own Collections.
	var titles []string
	for _, issue := range []model.Issue{
		{UID: "one", ShortID: "ab12", Title: "Same", Status: "open", ProjectName: "work"},
		{UID: "two", ShortID: "ab12", Title: "Same", Status: "open", ProjectName: "play"},
	} {
		m := apply(model.Model{}, model.Start{Workspace: "/repo"}, model.ResizeMsg{Cols: 160},
			model.ProjectLoaded{Project: model.Project{UID: issue.ProjectName, Name: issue.ProjectName}},
			snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{issue}}}}, detailOf(issue))
		titles = append(titles, text(render(t, m)[view.DetailContentID+".heading.title"]))
		wantSubject(t, issue.ProjectName, m, view.DetailScrollID, issue.UID)
	}
	if titles[0] != titles[1] {
		t.Fatalf("the two Issues read differently: %q", titles)
	}

	empty := apply(model.Model{}, model.Start{Workspace: "/repo"}, model.ResizeMsg{Cols: 160},
		model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}}, snap{model.SnapshotLoaded{}})
	wantSubject(t, "no Issue", empty, view.DetailScrollID, "")
}

func TestTheJobAndRunInspectorsNameTheShownSubject(t *testing.T) {
	onPage := func(chord string) (model.Model, []model.Cmd) {
		m := apply(model.Model{}, model.Start{Workspace: "/repo"}, model.ResizeMsg{Cols: 160},
			model.ProjectLoaded{Project: model.Project{ID: 7, UID: "p", Name: "work"}}, snap{model.SnapshotLoaded{}})
		return step(m, model.KeyMsg{Chord: chord})
	}

	jobs, cmds := onPage("2")
	wantSubject(t, "no job", jobs, view.DetailScrollID, "")
	for _, cmd := range cmds {
		if load, ok := cmd.(model.LoadJobs); ok {
			jobs = apply(jobs, model.JobsLoaded{Request: load.Request, Jobs: []model.CronJob{
				{Job: cronjob.Job{UID: "job-1", Name: "nightly"}},
				{Job: cronjob.Job{UID: "job-2", Name: "nightly"}},
			}})
		}
	}
	wantSubject(t, "first job", apply(jobs, model.JobSelectMsg{UID: "job-1"}), view.DetailScrollID, "job-1")
	wantSubject(t, "second job", apply(jobs, model.JobSelectMsg{UID: "job-2"}), view.DetailScrollID, "job-2")

	runs, cmds := onPage("3")
	for _, cmd := range cmds {
		if load, ok := cmd.(model.LoadRuns); ok {
			runs = apply(runs, model.RunsLoaded{Request: load.Request, Runs: []model.Run{{Run: cronjob.Run{UID: "run-1", JobUID: "job-1", Status: cronjob.RunSucceeded}}}})
		}
	}
	wantSubject(t, "run", runs, view.DetailScrollID, "run-1")
}

func TestTheWorkflowInspectorNamesTheShownWorkflow(t *testing.T) {
	m := apply(model.Model{}, model.Start{Workspace: "/repo"}, model.ResizeMsg{Cols: 160},
		model.ProjectLoaded{Project: model.Project{ID: 7, UID: "p", Name: "work"}}, snap{model.SnapshotLoaded{}},
		model.KeyMsg{Chord: "4"})
	wantSubject(t, "no workflow", m, inspectorListID, "")
	m = apply(m, model.WorkflowsLoaded{ProjectUID: "p", Workflows: []model.Workflow{{UID: "flow-1", Name: "same"}, {UID: "flow-2", Name: "same"}}})
	wantSubject(t, "first workflow", apply(m, model.WorkflowSelectMsg{UID: "flow-1"}), inspectorListID, "flow-1")
	wantSubject(t, "second workflow", apply(m, model.WorkflowSelectMsg{UID: "flow-2"}), inspectorListID, "flow-2")
}
