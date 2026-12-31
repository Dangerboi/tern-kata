package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

// The worker is reached over its control socket, not through kata: one Cmd in, one Msg out, like every gateway command. Nothing
// here retries; the Pane asks again at its own pace.

// workerAskTimeout bounds one ask of the worker. A run request answers after the run's journal is durable, which takes a moment
// and no more.
const workerAskTimeout = 30 * time.Second

func (g *Gateway) ask(ctx context.Context, req worker.Request) (worker.Response, error) {
	dirs, err := g.workerDirs()
	if err != nil {
		return worker.Response{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, workerAskTimeout)
	defer cancel()
	resp, err := worker.Ask(ctx, dirs, req)
	if err != nil {
		return worker.Response{}, err
	}
	if resp.Error != "" {
		return resp, errors.New(resp.Error)
	}
	return resp, nil
}

func (g *Gateway) loadWorker(ctx context.Context, cmd model.LoadWorker) model.WorkerLoaded {
	g.pause(ctx, cmd.After)
	resp, err := g.ask(ctx, worker.Request{Op: worker.OpStatus})
	switch {
	case errors.Is(err, worker.ErrNoWorker):
		return model.WorkerLoaded{Request: cmd.Request}
	case err != nil:
		return model.WorkerLoaded{Request: cmd.Request, Err: err}
	case resp.Status == nil:
		return model.WorkerLoaded{Request: cmd.Request, Err: errors.New("the worker answered no status")}
	}
	return model.WorkerLoaded{Request: cmd.Request, Running: true, Status: translateWorkerStatus(*resp.Status)}
}

func (g *Gateway) loadLocalRun(ctx context.Context, cmd model.LoadLocalRun) model.LocalRunLoaded {
	resp, err := g.ask(ctx, worker.Request{Op: worker.OpRunDetail, Run: cmd.UID})
	if err == nil && resp.Detail == nil {
		err = errors.New("the worker answered no detail")
	}
	if err != nil && worker.AnsweredNoSuchRun(err) {
		return model.LocalRunLoaded{UID: cmd.UID, NoRun: true}
	}
	if err != nil {
		return model.LocalRunLoaded{UID: cmd.UID, Err: err}
	}
	return model.LocalRunLoaded{UID: cmd.UID, Detail: translateRunDetail(*resp.Detail)}
}

func (g *Gateway) runJobNow(ctx context.Context, cmd model.RunJobNow) model.JobRunRequested {
	return g.runJob(ctx, worker.Request{Op: worker.OpRun, Job: cmd.JobUID}, cmd.JobName)
}

func (g *Gateway) runJob(ctx context.Context, req worker.Request, name string) model.JobRunRequested {
	resp, err := g.ask(ctx, req)
	if err == nil && resp.Run == nil {
		err = errors.New("the worker accepted the request but named no run")
	}
	if err != nil {
		return model.JobRunRequested{JobUID: req.Job, JobName: name, Err: err}
	}
	return model.JobRunRequested{JobUID: req.Job, JobName: name, RunUID: resp.Run.RunUID}
}

// requestJobRun asks kata for the run. A federation spoke takes no such request, so there this machine's worker is asked over its
// socket: it knows the job by the uid the spoke shares with its hub.
func (g *Gateway) requestJobRun(ctx context.Context, cmd model.RequestJobRun) model.Msg {
	asked, err := callAsWithin(g, ctx, cmd.Workspace, g.callBudget, func(ctx context.Context, c *Client) (model.JobRunAsked, error) {
		return c.RequestJobRun(ctx, cmd)
	})
	if errors.Is(err, errHubOwned) {
		local := g.runJob(ctx, worker.Request{Op: worker.OpRun, Job: cmd.JobUID, ForKata: true}, cmd.JobName)
		asked, err = model.JobRunAsked{JobName: cmd.JobName, RunUID: local.RunUID}, orHubOwned(local.Err)
	}
	if err != nil {
		return model.JobRunAsked{JobName: cmd.JobName, Err: err}
	}
	return asked
}

// requestRunCancel is requestJobRun for a cancel.
func (g *Gateway) requestRunCancel(ctx context.Context, cmd model.RequestRunCancel) model.Msg {
	asked, err := callAsWithin(g, ctx, cmd.Workspace, g.callBudget, func(ctx context.Context, c *Client) (model.RunCancelAsked, error) {
		return c.RequestRunCancel(ctx, cmd)
	})
	if errors.Is(err, errHubOwned) {
		local := g.moveRunAs(ctx, worker.Request{Op: worker.OpAbandon, Run: cmd.RunUID, Actor: cmd.Actor, ForKata: true}, false)
		asked, err = model.RunCancelAsked{State: local.State}, orHubOwned(local.Err)
	}
	if err != nil {
		return model.RunCancelAsked{Err: err}
	}
	return asked
}

// orHubOwned words the refusal of a request neither the spoke nor a worker here took; another refusal of the worker stands as it is.
func orHubOwned(err error) error {
	if errors.Is(err, worker.ErrNoWorker) {
		return fmt.Errorf("%w, and no worker is running on this machine", errHubOwned)
	}
	return err
}

func (g *Gateway) resumeJob(ctx context.Context, cmd model.ResumeJob) model.JobResumed {
	_, err := g.ask(ctx, worker.Request{Op: worker.OpResumeJob, Job: cmd.JobUID})
	return model.JobResumed{JobUID: cmd.JobUID, JobName: cmd.JobName, Err: err}
}

func (g *Gateway) moveRun(ctx context.Context, op string, uid string, toast bool) model.LocalRunMoved {
	return g.moveRunAs(ctx, worker.Request{Op: op, Run: uid, Actor: "tern-kata pane"}, toast)
}

func (g *Gateway) moveRunAs(ctx context.Context, req worker.Request, toast bool) model.LocalRunMoved {
	resp, err := g.ask(ctx, req)
	moved := model.LocalRunMoved{UID: req.Run, Resumed: req.Op == worker.OpResume, Err: err, Toast: toast}
	if err == nil && resp.Transition != nil {
		moved.State = resp.Transition.State
	}
	return moved
}

func (g *Gateway) openRunSession(ctx context.Context, cmd model.OpenRunSession) model.RunSessionOpened {
	_, err := g.ternOutput(ctx, ternTimeout, SessionTabArgs(cmd))
	return model.RunSessionOpened{Err: err}
}

// SessionTabArgs is the tern command line that opens a run's omp session: a new tab in the run's working folder that continues the
// session. Tern quotes each word after -- for the login shell, so the words go as they are.
func SessionTabArgs(cmd model.OpenRunSession) []string {
	// A run's session is always omp's.
	return append([]string{"new", "tab", "--cwd", cmd.Cwd, "--"}, ompAdapter{}.resumeCommand(cmd.SessionID, cmd.SessionDir)...)
}

func translateWorkerStatus(s worker.Status) model.WorkerStatus {
	out := model.WorkerStatus{Executor: s.Executor, PID: s.PID, Supervised: s.Supervisor != "", Stopping: s.Stopping, InFlight: s.InFlight}
	for _, p := range s.Projects {
		project := model.WorkerProject{Name: p.Name, Admitting: p.Admitting, Why: p.Why, CronPaused: p.CronPaused, InUse: p.InUse, Capacity: p.Capacity}
		if len(p.Aside) > 0 {
			project.Unsupported = make(map[string]string, len(p.Aside))
			for _, n := range p.Aside {
				project.Unsupported[n.UID] = n.Text
			}
		}
		for _, k := range p.Skipped {
			project.Skipped = append(project.Skipped, model.JobSkips{UID: k.UID, Name: k.Name, Count: k.Count,
				LatestCondition: k.LatestCondition, LatestReason: k.LatestReason, LatestAt: k.LatestAt})
		}
		for _, j := range s.Paused {
			if j.Project == p.Name {
				if project.Paused == nil {
					project.Paused = map[string]int{}
				}
				project.Paused[j.JobUID] = j.Failed
			}
		}
		out.Projects = append(out.Projects, project)
	}
	for _, r := range s.Runs {
		out.Runs = append(out.Runs, translateLocalRun(r))
	}
	return out
}

func translateLocalRun(r worker.RunStatus) model.LocalRun {
	return model.LocalRun{UID: r.UID, Project: r.Project, Job: r.Job, Issue: r.Issue, State: r.State, Pending: r.Pending, Attempt: r.Attempt,
		Held: r.Held, Hold: r.Hold, Detail: r.Detail, Resumable: r.Resumable, ResumeRefusal: r.ResumeRefusal, Abandonable: r.Abandonable}
}

func translateRunDetail(d worker.RunDetail) model.LocalRunDetail {
	out := model.LocalRunDetail{LocalRun: translateLocalRun(d.RunStatus), Summary: d.Summary, OutputTail: d.OutputTail, StderrTail: d.StderrTail,
		Cwd: d.Cwd, SessionDir: d.SessionDir, SessionID: d.SessionID}
	for _, s := range d.Steps {
		out.Steps = append(out.Steps, model.LocalStep{Index: s.Index, Kind: string(s.Kind), Attempt: s.Attempt, State: s.State, SessionID: s.SessionID,
			ExitCode: s.ExitCode, Signal: s.Signal, TimedOut: s.TimedOut})
	}
	return out
}
