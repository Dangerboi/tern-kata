package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

type workerEnv struct {
	Dirs worker.Dirs
	// Locate finds the kata daemon the way the Pane does; the worker has no workspace, so it is asked about none.
	Locate  data.Locator
	Clock   worker.Clock
	Log     io.Writer
	Version string
	// Supervisor is who started this worker, from TERN_KATA_SUPERVISOR; empty when it was started by hand.
	Supervisor    string
	Dir, Hostname string
}

// Only `worker init` and `worker add` read the working directory, so the other forms work from a removed one.
func newWorkerEnv(plan LaunchPlan) (workerEnv, error) {
	dirs, err := worker.DefaultDirs()
	if err != nil {
		return workerEnv{}, subcommandError{err}
	}
	var dir string
	if plan.Subcommand == "worker" && len(plan.Operands) == 1 && (plan.Operands[0] == "init" || plan.Operands[0] == "add") {
		if dir, err = os.Getwd(); err != nil {
			return workerEnv{}, subcommandError{err}
		}
	}
	host, _ := os.Hostname()
	return workerEnv{Dirs: dirs, Locate: data.LocateWithKata, Log: printableWriter{os.Stderr}, Version: buildVersion(), Supervisor: os.Getenv("TERN_KATA_SUPERVISOR"), Dir: dir, Hostname: host}, nil
}

// isWorkerCommand reports whether the plan is `run` or one of the `worker` forms, which need no workspace or gateway.
func isWorkerCommand(plan LaunchPlan) bool {
	return plan.Subcommand == "run" || plan.Subcommand == "worker"
}

// askWorker is worker.Ask with a refusal the worker answers turned into an error carrying its words, so a caller has one failure to handle.
func askWorker(ctx context.Context, dirs worker.Dirs, req worker.Request) (worker.Response, error) {
	resp, err := worker.Ask(ctx, dirs, req)
	if err == nil && !resp.OK {
		err = errors.New(resp.Error)
	}
	return resp, err
}

func runWorkerCommand(ctx context.Context, plan LaunchPlan, env workerEnv, out io.Writer) error {
	if handled, err := runWorkerHCForm(plan, os.Stdin, out); handled {
		return err
	}
	switch {
	case plan.Subcommand == "run":
		return runJobNow(ctx, plan, env, out)
	case len(plan.Operands) == 1 && (plan.Operands[0] == "init" || plan.Operands[0] == "add"):
		return setupWorkerConfig(plan.Operands[0] == "add", plan, env, out)
	case len(plan.Operands) == 1 && plan.Operands[0] == "edit":
		return editWorkerConfig(ctx, env, out)
	case len(plan.Operands) == 1 && plan.Operands[0] == "upgrade":
		return upgradeWorkerConfig(ctx, env, out)
	case len(plan.Operands) == 1 && plan.Operands[0] == "status":
		resp, err := askWorker(ctx, env.Dirs, worker.Request{Op: worker.OpStatus})
		if err != nil {
			return subcommandError{err}
		}
		if plan.JSON {
			return writeJSON(out, resp.Status)
		}
		if _, err = fmt.Fprint(out, resp.Status.String()); err != nil {
			return err
		}
		_, err = io.WriteString(out, installedNote(*resp.Status, env))
		return err
	case len(plan.Operands) == 1 && plan.Operands[0] == "stop":
		return stopWorker(ctx, plan, env, out)
	case len(plan.Operands) == 1 && plan.Operands[0] == "supervised":
		return printSupervised(ctx, env, out)
	case len(plan.Operands) > 0 && plan.Operands[0] == "service":
		return runWorkerService(ctx, plan.Operands, env, out)
	case len(plan.Operands) == 2:
		return settleHeldRun(ctx, plan, env, out)
	case len(plan.Operands) == 1:
		return runDoctor(ctx, plan, env, out)
	}
	return runForeground(ctx, plan, env, out)
}

var errSupervisionOff = errors.New("the plugin does not supervise the worker: " + worker.ConfigFileName + " is missing or " + worker.ManualFileName + " is beside it")

// supervisedHeld is the answer of `worker supervised` when the Supervision rule holds but a worker already runs: main
// exits 4, and the host half starts none and logs the line printed on stdout.
type supervisedHeld struct{ error }

// printSupervised is `worker supervised`, the plugin host half's one question. When the Supervision rule holds and no worker
// answers the control socket it prints worker.toml's text and succeeds; when one does (a worker the host half's earlier
// load started, or one started by hand) it prints one line naming it and fails with supervisedHeld; otherwise it prints
// nothing on stdout and exits 1 with errSupervisionOff.
func printSupervised(ctx context.Context, env workerEnv, out io.Writer) error {
	text, on := env.Dirs.SupervisedConfig()
	if !on {
		return subcommandError{errSupervisionOff}
	}
	if id, running := worker.RunningWorker(ctx, env.Dirs); running {
		line := heldLine(id, env.Version)
		if _, err := fmt.Fprintln(out, line); err != nil {
			return err
		}
		return supervisedHeld{errors.New(line)}
	}
	_, err := io.WriteString(out, text)
	return err
}

// heldLine names the worker that already runs and, when it runs another version than this binary (the installed one),
// the stop that moves it there: the host half logs it whenever it changes.
func heldLine(id worker.Identity, installed string) string {
	var b strings.Builder
	if id.PID > 0 {
		fmt.Fprintf(&b, "worker %d", id.PID)
	} else {
		b.WriteString("a worker")
	}
	switch {
	case id.Version == "":
		b.WriteString(" (it did not say its version)")
	case id.Supervisor == worker.SupervisorTern:
		fmt.Fprintf(&b, " (tern-kata %s, started by Tern)", id.Version)
	case id.Supervisor == "":
		fmt.Fprintf(&b, " (tern-kata %s, started by hand)", id.Version)
	default:
		fmt.Fprintf(&b, " (tern-kata %s, started by %s)", id.Version, id.Supervisor)
	}
	// A worker Tern's host half started is the plugin's own: only a load of the plugin after it (a reload, a Tern update, a
	// daemon restart) finds it, and it is not a stranger's.
	if id.Version != "" && id.Supervisor == worker.SupervisorTern {
		b.WriteString(" runs on from an earlier load of the plugin, so the plugin starts none until it exits")
	} else {
		b.WriteString(" is already running, so the plugin starts none until it exits")
	}
	if installed != "" && id.Version != installed {
		fmt.Fprintf(&b, "; the installed binary is %s, and `tern-kata worker stop` moves the worker to it", installed)
	}
	return b.String()
}

// installedNote is the line `worker status` ends with when the running worker is another version than this binary, the
// installed one: how the worker gets to it, unless it is already stopping.
func installedNote(s worker.Status, env workerEnv) string {
	if s.Version == "" || env.Version == "" || s.Version == env.Version {
		return ""
	}
	line := fmt.Sprintf("It runs tern-kata %s; the installed binary is %s.", s.Version, env.Version)
	switch {
	case s.Stopping != "": // the stop that moves it was already asked
	case env.Dirs.RestartsAfterStop(s.Supervisor):
		line += " `tern-kata worker stop` moves it there: the plugin then starts the installed one."
	default:
		line += " Stop it with `tern-kata worker stop` and start `tern-kata worker` again to run the installed one."
	}
	return line + "\n"
}

func stopWorker(ctx context.Context, plan LaunchPlan, env workerEnv, out io.Writer) error {
	mode := worker.StopIdle
	if plan.Now {
		mode = worker.StopNow
	}
	resp, err := askWorker(ctx, env.Dirs, worker.Request{Op: worker.OpStop, Mode: mode})
	if errors.Is(err, worker.ErrNoWorker) {
		return subcommandError{errors.New("no tern-kata worker is running on this machine: there is nothing to stop")}
	}
	if err != nil {
		return subcommandError{err}
	}
	return writeStopAnswer(out, resp.Stop)
}

func writeStopAnswer(out io.Writer, a *worker.StopAnswer) error {
	var err error
	runs := fmt.Sprintf("%d %s in flight", a.InFlight, plural(a.InFlight, "run", "runs"))
	switch {
	case a.Mode == worker.StopNow && a.InFlight == 0:
		_, err = fmt.Fprintf(out, "Stopping now: the worker is ending; %s.", runs)
	case a.Mode == worker.StopNow:
		_, err = fmt.Fprintf(out, "Stopping now: the worker ends at once; its %s will be held interrupted and can be resumed once a worker runs again, except a run in an hc terminal, which keeps running and the next worker watches again.", runs)
	case a.InFlight == 0:
		_, err = fmt.Fprintf(out, "Stopping when idle: %s, so the worker exits now.", runs)
	default:
		_, err = fmt.Fprintf(out, "Stopping when idle: the worker admits nothing new and exits once its runs in flight have finished (%s now). `tern-kata worker stop --now` ends it at once.", runs)
	}
	if err != nil {
		return err
	}
	if a.Restarts {
		_, err = fmt.Fprintln(out, " The plugin will start a fresh worker.")
	} else {
		_, err = fmt.Fprintln(out, " Nothing will start it again: start one with `tern-kata worker`, or let the plugin ("+worker.SupervisionOnWords+").")
	}
	return err
}

// settleHeldRun is `worker resume <run-uid>` or `worker abandon <run-uid>`: it asks the running worker to continue or
// give up a held run (or, for abandon, to stop a running one or settle one whose local state is lost) and prints what
// the worker saved.
func settleHeldRun(ctx context.Context, plan LaunchPlan, env workerEnv, out io.Writer) error {
	verb, uid := plan.Operands[0], plan.Operands[1]
	if verb == "resume" {
		if done, err := resumePausedJob(ctx, env, uid, out); done {
			return err
		}
	}
	resp, err := askWorker(ctx, env.Dirs, worker.Request{Op: verb, Run: uid, Actor: plan.Actor})
	if err != nil {
		if verb == "resume" && worker.AnsweredNoSuchRun(err) {
			err = fmt.Errorf("%w; no job this worker paused is %q", err, uid)
		}
		return subcommandError{err}
	}
	t := resp.Transition
	if verb == "resume" {
		_, err = fmt.Fprintf(out, "Run %s of job %q in Project %s resumed: the worker continues its omp session; follow it with `tern-kata worker status`.\n", t.RunUID, t.Job, t.Project)
		return err
	}
	switch t.State {
	case "cancelling":
		_, err = fmt.Fprintf(out, "Run %s of job %q in Project %s is being stopped: the worker signals its process group (SIGTERM, then SIGKILL after 10 s) and kata records it cancelled once it is gone.\n", t.RunUID, t.Job, t.Project)
	case "unknown":
		_, err = fmt.Fprintf(out, "Run %s in Project %s had lost its local state: kata now records it unknown (\"local state lost\") and it is never rerun; `tern-kata worker status` says whether its agent still holds anything back.\n", t.RunUID, t.Project)
	case "acknowledged":
		_, err = fmt.Fprintf(out, "Run %s: its damaged journal is acknowledged. The folder stays in quarantine and keeps vetoing the run; `tern-kata worker status` says whether its agent still holds anything back.\n", t.RunUID)
	default:
		_, err = fmt.Fprintf(out, "Run %s of job %q in Project %s abandoned: kata will record it cancelled and its slot is free.\n", t.RunUID, t.Job, t.Project)
	}
	return err
}

// resumePausedJob is `worker resume <job>`: when ref names a job the worker paused after repeated failed runs (its uid, or
// its name when one paused job has it), it lifts the pause and says so; done is false when ref names no paused job, and
// the caller treats it as a held run's uid.
func resumePausedJob(ctx context.Context, env workerEnv, ref string, out io.Writer) (done bool, err error) {
	resp, err := askWorker(ctx, env.Dirs, worker.Request{Op: worker.OpStatus})
	if err != nil || resp.Status == nil {
		return false, nil //nolint:nilerr // the held-run path asks again and reports what is wrong
	}
	var match []worker.PausedJob
	for _, p := range resp.Status.Paused {
		if p.JobUID == ref || p.Name == ref {
			match = append(match, p)
		}
	}
	switch len(match) {
	case 0:
		return false, nil
	case 1:
	default:
		return true, subcommandError{fmt.Errorf("%d paused jobs are named %q (in Projects %s); resume one by its uid", len(match), ref, projectNames(match))}
	}
	if _, err = askWorker(ctx, env.Dirs, worker.Request{Op: worker.OpResumeJob, Job: match[0].JobUID}); err != nil {
		return true, subcommandError{err}
	}
	_, err = fmt.Fprintf(out, "Job %q in Project %s resumed: the worker admits its runs again and counts failed runs from none.\n", match[0].Name, match[0].Project)
	return true, err
}

func projectNames(jobs []worker.PausedJob) string {
	names := make([]string, len(jobs))
	for i, p := range jobs {
		names[i] = p.Project
	}
	return strings.Join(names, ", ")
}

func runJobNow(ctx context.Context, plan LaunchPlan, env workerEnv, out io.Writer) error {
	resp, err := askWorker(ctx, env.Dirs, worker.Request{Op: worker.OpRun, Job: plan.TargetRef})
	if err != nil {
		return subcommandError{err}
	}
	_, err = fmt.Fprintf(out, "Run %s of job %q in Project %s accepted; follow it with `tern-kata worker status`.\n", resp.Run.RunUID, resp.Run.JobName, resp.Run.Project)
	return err
}

// upgradeWorkerConfig is `worker upgrade`: it adds the secrets and commands keys the Projects' jobs need to worker.toml,
// all or nothing, and says what it added and what it could not.
func upgradeWorkerConfig(ctx context.Context, env workerEnv, out io.Writer) error {
	path := env.Dirs.ConfigPath()
	raw, err := readWorkerConfig(path)
	if err != nil {
		return err
	}
	cfg, err := worker.LoadConfig(path)
	if err != nil {
		return subcommandError{err}
	}
	target, err := env.Locate(ctx, "")
	if err != nil {
		return subcommandError{err}
	}
	text, report, err := worker.Upgrade(ctx, worker.NewKata(target.Client), cfg, raw)
	if err != nil {
		return subcommandError{err}
	}
	for _, line := range report {
		if _, err := fmt.Fprintln(out, line); err != nil {
			return err
		}
	}
	if text == raw {
		_, err = fmt.Fprintln(out, "worker.toml is unchanged.")
		return err
	}
	if err := worker.ReplaceConfig(path, raw, text); err != nil {
		return subcommandError{err}
	}
	return reportEdit(ctx, env, path, out)
}

func runDoctor(ctx context.Context, plan LaunchPlan, env workerEnv, out io.Writer) error {
	opts := worker.DoctorOptions{Dirs: env.Dirs, Clock: env.Clock, Actor: plan.Actor, Omp: worker.DefaultOmpEnv()}
	if target, err := env.Locate(ctx, ""); err != nil {
		opts.KataErr = err
	} else {
		opts.Kata = worker.NewKata(target.Client)
	}
	report := worker.Doctor(ctx, opts)
	if _, err := fmt.Fprint(out, report); err != nil {
		return err
	}
	if n := report.Problems(); n > 0 {
		return subcommandError{fmt.Errorf("worker doctor found %d %s", n, plural(n, "problem", "problems"))}
	}
	return nil
}

func runForeground(ctx context.Context, plan LaunchPlan, env workerEnv, out io.Writer) error {
	cfg, err := worker.LoadConfig(env.Dirs.ConfigPath())
	if err != nil {
		return subcommandError{err}
	}
	target, err := env.Locate(ctx, "")
	if err != nil {
		return subcommandError{err}
	}
	logger := func(format string, args ...any) {
		if env.Log != nil {
			fmt.Fprintf(env.Log, "tern-kata worker: "+format+"\n", args...)
		}
	}
	w, err := worker.New(worker.Options{
		Config: cfg, Dirs: env.Dirs, Kata: worker.NewKata(target.Client, worker.WithTeammate(cfg.Executor)), Clock: env.Clock, Actor: plan.Actor,
		Takeover: plan.Takeover, Version: env.Version, Supervisor: env.Supervisor, Log: logger,
	})
	if err != nil {
		return subcommandError{err}
	}
	// The banner waits for the worker to hold the machine's lock, so a second foreground worker that is refused prints none.
	done := make(chan struct{})
	banner := make(chan error, 1)
	go func() {
		select {
		case <-w.Ready():
			_, err := fmt.Fprintf(out, "Worker %q serving %d %s; state in %s. Stop it with ctrl+c.\n", cfg.Executor, len(cfg.Projects), plural(len(cfg.Projects), "Project", "Projects"), env.Dirs.State)
			banner <- err
		case <-done:
			banner <- nil
		}
	}()
	runErr := w.Run(ctx)
	close(done)
	if err := <-banner; err != nil {
		return err
	}
	if runErr != nil {
		return subcommandError{runErr}
	}
	return nil
}

// writeJSON writes v as indented JSON, in the shape the worker's control socket sends it.
func writeJSON(out io.Writer, v any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(v)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
