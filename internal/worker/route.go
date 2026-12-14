package worker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

// The route check (ADR-0004): before the worker trusts a Project's daemon it asks for the Project's cron capabilities and
// the daemon's instance. A daemon that no longer advertises cron_v1, answers for another Project or is another instance
// than the one pinned (ADR-0010) stops admission and report delivery for that Project until a check passes.
const (
	routeReuse = 5 * time.Second
	routeIdle  = 5 * time.Minute
	// routeBackoffStart and routeBackoffMax bound the wait between checks while one is failing; each wait is random
	// between half and all of its limit.
	routeBackoffStart = 30 * time.Second
	routeBackoffMax   = 5 * time.Minute
	startingProjects  = 2
)

type routeState struct {
	passedAt time.Time
	err      string
	retryAt  time.Time
	backoff  time.Duration
	// features, controls and execution are what the daemon advertised at the last passing check.
	features  []string
	controls  []string
	execution *ExecutionPolicy
}

// checkRoute confirms the Project's route. force asks for a fresh probe even when a passing one is recent (a stream
// that just reconnected); a failing check is never repeated before its backoff has passed.
func (w *Worker) checkRoute(ctx context.Context, ps *projectState, force bool) error {
	now := w.clock.Now()
	w.mu.Lock()
	r := ps.route
	project, instance := ps.project, ps.instanceUID
	switch {
	case r.err != "" && now.Before(r.retryAt):
		w.mu.Unlock()
		return errors.New(r.err)
	case r.err == "" && !force && !r.passedAt.IsZero() && now.Sub(r.passedAt) < routeReuse:
		w.mu.Unlock()
		return nil
	}
	w.mu.Unlock()
	caps, err := w.probeRoute(ctx, project, instance)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err == nil {
		if was := ps.route.execution; policyKey(caps.Execution) != policyKey(was) || caps.Execution.denies() != was.denies() {
			poke(ps.wake) // the jobs it sets aside change: the next pass lists them again
		}
		ps.route = routeState{passedAt: now, features: caps.Features, controls: caps.Controls, execution: caps.Execution}
		return nil
	}
	backoff := routeBackoffStart
	if ps.route.backoff > 0 {
		backoff = min(ps.route.backoff*2, routeBackoffMax)
	}
	ps.route = routeState{passedAt: ps.route.passedAt, err: err.Error(), backoff: backoff, retryAt: now.Add(jitter(backoff/2, backoff)),
		features: ps.route.features, controls: ps.route.controls, execution: ps.route.execution}
	return err
}

func (w *Worker) probeRoute(ctx context.Context, project Project, instance string) (Capabilities, error) {
	caps, err := w.opt.Kata.Capabilities(ctx, project.ID)
	switch {
	case err != nil:
		return caps, fmt.Errorf("the kata daemon could not be asked for its cron capabilities: %w", err)
	case !caps.Has("cron_v1"):
		return caps, errors.New("the kata daemon no longer advertises cron_v1")
	case caps.ProjectUID != project.UID:
		return caps, fmt.Errorf("the kata daemon answers for Project %s where %s was pinned", caps.ProjectUID, project.UID)
	}
	if instance == "" {
		return caps, nil
	}
	got, err := w.opt.Kata.Instance(ctx)
	switch {
	case err != nil:
		return caps, fmt.Errorf("the kata daemon could not be asked for its instance: %w", err)
	case got.UID != instance:
		return caps, fmt.Errorf("the kata daemon is instance %s where %s was pinned", got.UID, instance)
	}
	return caps, nil
}

// offersCronControls reports whether the Project's daemon advertised kata v0.25's cron controls at the last route check;
// only such a daemon has the inputs route.
func (w *Worker) offersCronControls(ps *projectState) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(ps.route.controls) > 0
}

// The cron features and controls the worker's v0.25 duties wait on: the daemon records skipped Runs and agent sessions,
// and offers run and cancel requests and job pauses.
const (
	featureRunSkipped  = "cron_run_skipped_v1"
	featureRunSessions = "cron_run_sessions_v1"
	// featureRunSummaryV2 is kata's structured run summary: reason, trigger, steps and usage.
	featureRunSummaryV2 = "cron_run_summary_v2"
	controlRunRequest   = "run_request"
	controlCancelReq    = "cancel_request"
	controlJobPause     = "job_pause"
)

// hasFeature reports whether the Project's daemon advertised the cron feature at the last route check.
func (w *Worker) hasFeature(ps *projectState, name string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Contains(ps.route.features, name)
}

// hasControl reports whether the Project's daemon advertised the cron control at the last route check.
func (w *Worker) hasControl(ps *projectState, name string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Contains(ps.route.controls, name)
}

func (w *Worker) executionPolicy(ps *projectState) *ExecutionPolicy {
	w.mu.Lock()
	defer w.mu.Unlock()
	return ps.route.execution
}

func (w *Worker) observeDenied(ps *projectState) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return ps.route.execution.denies()
}

// denies is whether the policy says the worker lacks the cron observe grant; false for no policy.
func (p *ExecutionPolicy) denies() bool { return p != nil && p.ObserveDenied }

func (w *Worker) routeFailing(ps *projectState) (retryAt time.Time, failing bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return ps.route.retryAt, ps.route.err != ""
}

// beginStarting takes one of the startingProjects places a Project needs while it resolves and recovers, so a worker
// serving many Projects does not ask kata about all of them at once. The returned function gives the place back; it
// may be called again. ok is false when ctx ended first.
func (w *Worker) beginStarting(ctx context.Context) (done func(), ok bool) {
	select {
	case w.starting <- struct{}{}:
	case <-ctx.Done():
		return func() {}, false
	}
	var once sync.Once
	return func() { once.Do(func() { <-w.starting }) }, true
}
