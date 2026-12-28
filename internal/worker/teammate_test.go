package worker_test

import (
	"context"
	"slices"
	"testing"

	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

// recordedTeammates is the teammate kata recorded on each event of the Issue, in order, as type=teammate ("" for none).
func recordedTeammates(t *testing.T, d *workertest.Daemon, uid string) []string {
	t.Helper()
	resp, err := d.Client.PollEventsWithResponse(context.Background(), &g.PollEventsRequestOptions{Query: &g.PollEventsQuery{Limit: new(int64(500))}})
	if err != nil || resp.JSON200 == nil {
		t.Fatalf("reading events: %v", err)
	}
	var got []string
	for _, e := range resp.JSON200.Events {
		if e.IssueUID != nil && *e.IssueUID == uid {
			who := ""
			if e.AttributedTeammate != nil {
				who = *e.AttributedTeammate
			}
			got = append(got, e.Type+"="+who)
		}
	}
	return got
}

func writeThroughWorker(t *testing.T, executor string) (*workertest.Daemon, string) {
	t.Helper()
	d := workertest.StartKata(t)
	p := d.Project(t, "demo")
	k := worker.NewKata(d.Client, worker.WithTeammate(executor))
	ctx := context.Background()
	issue, err := k.CreateIssue(ctx, p.ID, "robot", "k-create", "Run", "body", nil)
	if err != nil {
		t.Fatalf("creating the Issue: %v", err)
	}
	if err := k.Comment(ctx, p.ID, "robot", issue.UID, "k-comment", "started"); err != nil {
		t.Fatalf("commenting: %v", err)
	}
	if err := k.Close(ctx, p.ID, "robot", issue.UID, "k-close", "The run finished and wrote its journal; nothing is left to do here."); err != nil {
		t.Fatalf("closing: %v", err)
	}
	if _, err := k.Projects(ctx); err != nil {
		t.Fatalf("reading Projects: %v", err)
	}
	return d, issue.UID
}

func TestTheWorkersIssueWritesNameItsExecutorAsTheTeammateInKatasHistory(t *testing.T) {
	t.Parallel()
	d, uid := writeThroughWorker(t, "ci-worker")
	got := recordedTeammates(t, d, uid)
	want := []string{"issue.created=ci-worker", "issue.commented=ci-worker", "issue.closed=ci-worker"}
	if !slices.Equal(got, want) {
		t.Fatalf("events %q, want %q", got, want)
	}
}

func TestAnExecutorKataWouldNotTakeAsATeammateWritesWithoutOne(t *testing.T) {
	t.Parallel()
	d, uid := writeThroughWorker(t, "host:worker")
	got := recordedTeammates(t, d, uid)
	want := []string{"issue.created=", "issue.commented=", "issue.closed="}
	if !slices.Equal(got, want) {
		t.Fatalf("events %q, want %q", got, want)
	}
}
