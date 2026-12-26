package worker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oklog/ulid/v2"
	"go.kenn.io/kit/pathresolve"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/hc"
)

type Options struct {
	Config Config
	Dirs   Dirs
	Kata   *Kata
	// Clock defaults to SystemClock.
	Clock Clock
	// Actor is the identity of runs when neither the config nor a Project names one.
	Actor string
	// Takeover claims the lease of every served Project even when another executor holds it (ADR-0003).
	Takeover bool
	Hooks    Hooks
	Version  string
	// Supervisor names what keeps this worker running ("tern" for the plugin host half in Tern's session daemon);
	// empty when it was started by hand. `worker status` says it.
	Supervisor string
	// Log receives one line per notable event; nil discards.
	Log func(format string, args ...any)
	// HC is the client of the hc session that profiles of kind "hc" run in; nil builds one from the config's [hc] table.
	HC hc.Client
}

type Worker struct {
	opt     Options
	store   *Store
	clock   Clock
	started time.Time
	ready   chan struct{}
	pid     int
	// inputCache holds the typed input values of runs in flight by run uid, in memory only (guarded by mu).
	inputCache map[string][]InputValue

	ctx    context.Context    // set by Run; every run goroutine ends with it
	cancel context.CancelFunc // set by Run: ends ctx, which a stop now and a finished drain do
	// stopping is "" while serving, "idle" while draining and "now" once a stop now was asked; guarded by mu.
	stopping string
	halted   atomic.Bool            // set when a test hook killed the worker: no run work happens after it
	scanErr  atomic.Pointer[string] // the last journal scan error retryPending logged, so an unchanged one is logged once
	mu       sync.Mutex             // guards every projectState field
	// wakeMu makes the check that no other run holds a wake target and the save that binds it one step.
	wakeMu   sync.Mutex
	projects []*projectState
	runs     sync.WaitGroup
	// starting limits how many Projects resolve and recover at the same time (ADR-0004).
	starting chan struct{}
	// flight is the in-flight record keyed by run uid (see flight); guarded by mu.
	flight map[string]flight
	// retries is when each run whose last drive failed is due again (pace); guarded by mu.
	retries map[string]retryWait
	// gates serializes the overlap check with the journal that closes it, per Project and job; runOps gives resume and
	// abandon one owner per run at a time.
	gates, runOps keyedMutex
	// streaks serializes the failure count of one job (see pause.go).
	streaks keyedMutex
	// commits serializes a job's saved commit (see newcommits.go).
	commits   keyedMutex
	unchecked uncheckedLog // the last reason each run group could not be checked, so the log says it once
	// lostUnchecked is since when the agent of an abandoned quarantined run could not be checked; guarded by mu (openLostGate).
	lostUnchecked map[string]time.Time
	cancels       map[string]*cancelSignal // guarded by mu: wakes the goroutine supervising a run that was asked to stop
	hcli          hc.Client
}

type projectState struct {
	// cancelWaits is, per cancel request left for another poll, why it was, logged once; only the request poll uses it.
	cancelWaits map[string]string
	cfg         ProjectConfig
	actor       string

	project  Project
	resolved bool
	// refreshMu makes a job listing and the pause sync that reads it one step: two refreshes never overlap, so the sync
	// never judges a pause against a listing older than a pause write another refresh made.
	refreshMu sync.Mutex
	// blocked is why the Project admits nothing for a reason other than its lease: not found, route pinned elsewhere,
	// no cron API. Empty when fine.
	blocked string
	// recovered is set once every journal of the Project was read and its runs continued; recoverErr says why not yet.
	// Until then slots may be missing from held, so nothing is admitted (guarded by Worker.mu). loggedScanErr is the
	// scan error recoverProject last logged (the Project loop's own).
	recovered     bool
	recoverErr    string
	loggedScanErr string

	lease LeaseState
	// route is the last route check; instanceUID is the daemon instance the Project is pinned to.
	route       routeState
	instanceUID string

	jobs    map[string]cronjob.Job
	jobsErr string
	jobsAt  time.Time // when the job list was last read, successfully or not
	// jobsReads counts the successful reads of the job list, so a read after an event is told apart from one before it even
	// when the clock reads the same for both, and a failed read does not answer the event.
	jobsReads  uint64
	streamOpen bool

	// pending counts slots reserved before a uid exists; held maps each slot-holding run uid to its binding, a number from bindings
	// that no other binding of the Project has.
	pending  int
	held     map[string]uint64
	bindings uint64

	wake chan struct{}
	// kick asks the Project loop to look at its queued occurrences again; sched is that loop's own schedule.
	kick  chan struct{}
	sched *projectSchedule
	// issueKick wakes the Project loop for an Issue event: the one cause whose tick may reuse a fresh job listing.
	issueKick chan struct{}
	// requestKick wakes the Project loop for a run or cancel request kata may have written; handled is the Project's
	// requests this worker answered, loaded from Dirs.Requests by the loop on its first poll (the loop's own).
	requestKick chan struct{}
	handled     map[string]time.Time
	// waitingUntil holds, for each run request waiting for kata to list the jobs or give its job's workflow, when it is tried
	// next and why; its presence also says the wait was logged.
	waitingUntil map[string]waitState
	// dates caches the planning dates of the Issues Issue-date jobs watch (the Project loop's own); datesDirty is set
	// by the event stream when an Issue changed.
	dates      map[string]issueDates
	datesDirty atomic.Bool
	// scheduled, queued and nextRun summarize sched for Status (guarded by Worker.mu).
	scheduled, queued int
	nextRun           time.Time
	// waiting names the jobs whose occurrences wait for their Issue to be ready, with the reason.
	waiting []JobNote
	// blockedJobs names the jobs whose conditions could not be checked, with the reason; skipped is each job's recent skips
	// (ADR-0016). Both are guarded by Worker.mu.
	blockedJobs []JobNote
	skipped     []JobSkips
	spent       []JobSpend
	// aside and warnings are the jobs the worker sets aside with their reasons, and the per-run Issue jobs that create
	// many Issues a day, as of the last definition refresh (guarded by Worker.mu).
	aside, warnings []JobNote
	// projectPause is the Project's cron pause in kata and passovers each job's discard cutoff, as of the last job
	// listing (guarded by Worker.mu); pauseSaid is the pause text the Project loop last logged (the loop's own).
	projectPause *ProjectPause
	passovers    map[string]Passover
	// unsupported is each job set aside as of the last job listing that kata could report as unsupported, by job UID.
	unsupported map[string]unsupportedJob
	pauseSaid   string
	// refusedJobs are the jobs kata answered `cron_execution_not_enabled` for: each is set aside until its definition or
	// the daemon's execution policy changes (guarded by Worker.mu).
	refusedJobs map[string]refusedJob
	// reports is the Project's reports folder; reportsPending counts the reports not yet in kata and reportsRefused
	// lists the ones kata refused, as of the last delivery (guarded by Worker.mu).
	reports        *reportStore
	reportsPending int
	reportsRefused []JobNote
}

func New(opts Options) (*Worker, error) {
	if opts.Kata == nil {
		return nil, errors.New("worker: no kata client")
	}
	if opts.Clock == nil {
		opts.Clock = SystemClock{}
	}
	if opts.Log == nil {
		opts.Log = func(string, ...any) {}
	}
	if opts.Config.Executor == "" {
		return nil, errors.New("worker: no executor label")
	}
	w := &Worker{opt: opts, clock: opts.Clock, store: NewStore(opts.Dirs, opts.Hooks), ready: make(chan struct{}), pid: os.Getpid(), starting: make(chan struct{}, startingProjects),
		flight: map[string]flight{}, retries: map[string]retryWait{}, cancels: map[string]*cancelSignal{}}
	w.store.onQuarantine = w.quarantined
	if w.hcli = opts.HC; w.hcli == nil {
		w.hcli = hc.New(opts.Config.HC.bin(), opts.Config.HC.session())
	}
	for _, p := range opts.Config.Projects {
		cfg, _ := opts.Config.project(p.Name)
		actor := cmp.Or(cfg.Actor, opts.Config.Actor, opts.Actor)
		w.projects = append(w.projects, &projectState{cfg: cfg, actor: actor, held: map[string]uint64{}, wake: make(chan struct{}, 1), kick: make(chan struct{}, 1), issueKick: make(chan struct{}, 1), requestKick: make(chan struct{}, 1)})
	}
	return w, nil
}

// Ready closes once the worker holds its lock and answers on its control socket.
func (w *Worker) Ready() <-chan struct{} { return w.ready }

// Run serves until ctx ends. It refuses to start while another worker holds the machine's lock. A stop leaves the
// lease and any started run's journal as they are: the next start continues them (ADR-0003, ADR-0006).
func (w *Worker) Run(ctx context.Context) error {
	if err := secureStateDir(w.opt.Dirs.State); err != nil {
		return err
	}
	lock, err := AcquireLock(w.opt.Dirs.Lock())
	if err != nil {
		return err
	}
	defer lock.Release() //nolint:errcheck // the process is ending: a lock it cannot release is released with it
	if _, err := w.opt.Kata.Ping(ctx); err != nil {
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	w.ctx, w.cancel, w.started = ctx, stop, w.clock.Now()
	w.store.SeedLostGates()
	w.seedFlight()                     // before the socket answers, so an idle stop asked at once still waits for them
	_ = os.Remove(w.opt.Dirs.Socket()) // the lock is ours, so a socket file is stale
	ln, err := new(net.ListenConfig).Listen(ctx, "unix", w.opt.Dirs.Socket())
	if err != nil {
		return fmt.Errorf("control socket: %w", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(w.opt.Dirs.Socket(), 0o600); err != nil {
			_ = ln.Close()
			return fmt.Errorf("control socket: %w", err)
		}
	}
	defer os.Remove(w.opt.Dirs.Socket())
	w.runs.Go(func() {
		<-ctx.Done()
		_ = ln.Close()
	})
	w.runs.Go(func() { w.serveControl(ctx, ln) })
	w.runs.Go(func() { w.retireUnserved(ctx) })
	w.runs.Go(func() { w.retain(ctx) })
	for _, ps := range w.projects {
		w.runs.Go(func() { w.serveProject(ctx, ps) })
	}
	close(w.ready)
	<-ctx.Done()
	w.runs.Wait()
	return nil
}

// secureStateDir creates the state folder and refuses one the worker cannot trust: a file, a folder owned by another
// user, or a symbolic link that dangles or leads to something that is not a folder. A link is followed and the checks
// apply to the real folder it leads to. A folder of its own with group or other access is tightened to 0700 (not on
// Windows, where mode bits mean nothing). The control socket and the run journals live inside it.
func secureStateDir(dir string) error {
	if _, err := os.Lstat(dir); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	resolved, err := pathresolve.EvalSymlinks(dir)
	if err != nil {
		target, linkErr := os.Readlink(dir)
		if linkErr != nil {
			return err
		}
		return fmt.Errorf("the state folder %s is a symbolic link to %s, which is not a reachable folder: %w; make it lead to a folder of your own, or remove it (the state folder is $XDG_STATE_HOME/tern-kata, else ~/.local/state/tern-kata)", dir, target, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	where := dir
	if resolved != dir {
		where = dir + " (which leads to " + resolved + ")"
	}
	switch {
	case !info.IsDir():
		return fmt.Errorf("the state folder %s is not a folder; make it a folder of your own (the state folder is $XDG_STATE_HOME/tern-kata, else ~/.local/state/tern-kata)", where)
	case foreignOwned(info):
		return fmt.Errorf("the state folder %s belongs to another user; use a folder of your own (the state folder is $XDG_STATE_HOME/tern-kata, else ~/.local/state/tern-kata)", where)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(resolved, 0o700); err != nil { //nolint:gosec // G302: a folder needs its search bit; 0o700 is owner-only
			return fmt.Errorf("the state folder %s is open to other users and cannot be restricted: %w", where, err)
		}
	}
	return nil
}

// validUID reports whether uid is a ULID, the only form that is safe to use as a folder name.
func validUID(uid string) bool {
	_, err := ulid.ParseStrict(uid)
	return err == nil
}

func (w *Worker) projectNamed(name string) *projectState {
	for _, ps := range w.projects {
		if ps.cfg.Name == name {
			return ps
		}
	}
	return nil
}

// pin is projects/<uid>/pin.json: what the worker first saw of a Project, so a later start that sees something
// else admits nothing there (ADR-0010): the Project uid and name, the daemon's instance uid and the actor its
// credential authenticates as, and the configured actor and executor.
type pin struct {
	ProjectUID  string `json:"project_uid"`
	InstanceUID string `json:"instance_uid,omitempty"`
	Name        string `json:"name"`
	Actor       string `json:"actor"`
	AuthActor   string `json:"auth_actor,omitempty"`
	Executor    string `json:"executor"`
}

// resolve finds the Project, checks the cron API and the pin, and returns a reason when the Project must admit
// nothing. An error means kata could not be asked; the caller retries.
func (w *Worker) resolve(ctx context.Context, ps *projectState) (blocked string, err error) {
	projects, err := w.opt.Kata.Projects(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(projects, func(p Project) bool { return p.Name == ps.cfg.Name })
	if i < 0 {
		return fmt.Sprintf("Project %q does not exist in kata", ps.cfg.Name), nil
	}
	p := projects[i]
	if !validUID(p.UID) {
		return fmt.Sprintf("the kata daemon gave Project %q the uid %q, which is not a valid uid; refusing to build a state folder from it", p.Name, p.UID), nil
	}
	caps, err := w.opt.Kata.Capabilities(ctx, p.ID)
	if err != nil {
		return "", err
	}
	if !caps.Has("cron_v1") {
		return "the kata daemon does not advertise cron_v1; upgrade kata to " + MinKataVersion + " or newer", nil
	}
	if caps.ProjectUID != p.UID {
		return fmt.Sprintf("the kata daemon answers for Project %s where %q resolves to %s", caps.ProjectUID, p.Name, p.UID), nil
	}
	instance, err := w.opt.Kata.Instance(ctx)
	if err != nil {
		return "", err
	}
	if reason := w.checkPin(p, ps.actor, instance); reason != "" {
		return reason, nil
	}
	w.mu.Lock()
	ps.project, ps.instanceUID = p, instance.UID
	ps.route = routeState{passedAt: w.clock.Now(), features: caps.Features, controls: caps.Controls, execution: caps.Execution}
	w.mu.Unlock()
	return "", nil
}

// checkPin compares the Project with its pin and returns why it must admit nothing, empty when it may. A first start
// saves the pin; a Project that cannot be pinned is not served, since nothing would then notice a changed route.
func (w *Worker) checkPin(p Project, actor string, instance Instance) string {
	dir := w.opt.Dirs.ProjectDir(p.UID)
	want := pin{ProjectUID: p.UID, InstanceUID: instance.UID, Name: p.Name, Actor: actor, AuthActor: instance.Actor, Executor: w.opt.Config.Executor}
	// A name that earlier resolved to another uid is a different Project.
	for _, path := range w.opt.Dirs.pinFiles() {
		if filepath.Dir(path) == dir {
			continue
		}
		if prev, ok := readPin(path); ok && prev.Name == p.Name && prev.ProjectUID != p.UID {
			return fmt.Sprintf("Project name %q was pinned to uid %s and now resolves to %s; use a new state folder and executor to serve it", p.Name, prev.ProjectUID, p.UID)
		}
	}
	path := w.opt.Dirs.Pin(p.UID)
	prev, ok := readPin(path)
	if !ok {
		if _, err := os.Stat(path); err == nil {
			return fmt.Sprintf("the pin of Project %q (%s) cannot be read; an intentional move needs a new state folder and executor", p.Name, path)
		}
		return w.savePin(path, want)
	}
	if diff := pinDifferences(prev, want); len(diff) > 0 {
		return fmt.Sprintf("the pinned route of Project %q differs: %s; an intentional move needs a new state folder and executor", p.Name, strings.Join(diff, "; "))
	}
	if prev.InstanceUID == "" && want.InstanceUID != "" { // a pin saved before instances were pinned learns its daemon now
		return w.savePin(path, want)
	}
	return ""
}

// pinDifferences names each pinned field whose value now differs; a field the pin never recorded is no difference.
func pinDifferences(prev, now pin) []string {
	var diff []string
	if prev.Actor != now.Actor {
		diff = append(diff, fmt.Sprintf("actor %q is now %q", prev.Actor, now.Actor))
	}
	if prev.Executor != now.Executor {
		diff = append(diff, fmt.Sprintf("executor %q is now %q", prev.Executor, now.Executor))
	}
	if prev.InstanceUID != "" && prev.InstanceUID != now.InstanceUID {
		diff = append(diff, fmt.Sprintf("daemon instance %s is now %s", prev.InstanceUID, now.InstanceUID))
	}
	if prev.AuthActor != "" && prev.AuthActor != now.AuthActor {
		diff = append(diff, fmt.Sprintf("authenticated actor %q is now %q", prev.AuthActor, now.AuthActor))
	}
	return diff
}

func (w *Worker) savePin(path string, p pin) string {
	if err := saveJSON(path, p); err != nil {
		return fmt.Sprintf("its pin cannot be saved, so the worker would not notice a changed route: %v", err)
	}
	return ""
}

func readPin(path string) (pin, bool) {
	raw, err := readFile(path)
	if err != nil {
		return pin{}, false
	}
	var p pin
	return p, json.Unmarshal(raw, &p) == nil
}

// readCursor and writeCursor keep the event stream's position as a hint, never as evidence (ADR-0004).
func (w *Worker) cursorPath(uid string) string {
	return filepath.Join(w.opt.Dirs.ProjectDir(uid), "events.cursor")
}

func (w *Worker) readCursor(uid string) int64 {
	raw, err := readFile(w.cursorPath(uid))
	if err != nil {
		return 0
	}
	var n int64
	_, _ = fmt.Sscan(string(raw), &n)
	return n
}

func (w *Worker) writeCursor(uid string, n int64) {
	if err := os.MkdirAll(filepath.Dir(w.cursorPath(uid)), 0o700); err == nil {
		_ = replaceFile(w.cursorPath(uid), []byte(fmt.Sprint(n)))
	}
}
