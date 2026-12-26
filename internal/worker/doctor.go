package worker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/hc"
)

type Check struct {
	// Level is "ok", "FAIL", "warn" (something to fix that stops nothing) or "note" (information that needs no fix).
	Level   string
	Subject string
	Detail  string
	Fix     string
}

type Report struct{ Checks []Check }

func (r Report) Problems() int { return r.count("FAIL") }

func (r Report) count(level string) (n int) {
	for _, c := range r.Checks {
		if c.Level == level {
			n++
		}
	}
	return n
}

func (r Report) String() string {
	var b strings.Builder
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "%-4s  %s: %s\n", c.Level, c.Subject, c.Detail)
		if c.Fix != "" {
			for _, line := range strings.Split(c.Fix, "\n") {
				fmt.Fprintf(&b, "        %s\n", line)
			}
		}
	}
	if r.Problems() == 0 {
		if warnings := r.count("warn"); warnings > 0 {
			fmt.Fprintf(&b, "Nothing is missing; %d %s above, and none stops anything.\n", warnings, plural(warnings, "warning", "warnings"))
		} else {
			b.WriteString("Nothing is missing.\n")
		}
	}
	return b.String()
}

// DoctorOptions is what the doctor looks at. Kata is nil, with KataErr saying why, when no daemon could be reached.
type DoctorOptions struct {
	Dirs    Dirs
	Kata    *Kata
	KataErr error
	Clock   Clock
	Actor   string
	// Omp is where omp's plugins and extensions are looked for; the zero value skips that check.
	Omp OmpEnv
	// HC answers the hc server check when a profile is of kind "hc"; nil builds the client from worker.toml's [hc] table.
	HC hc.Client
}

// hcFreshServerMs is how young an hc server is when the doctor suspects its own call started it.
const hcFreshServerMs = 10_000

// Doctor checks the config, the machine and kata, and says what is missing and how to fix it. It writes nothing.
func Doctor(ctx context.Context, o DoctorOptions) Report {
	var r Report
	add := func(level, subject, detail, fix string) {
		r.Checks = append(r.Checks, Check{level, subject, detail, fix})
	}
	if o.Clock == nil {
		o.Clock = SystemClock{}
	}
	cfg, err := LoadConfig(o.Dirs.ConfigPath())
	if err != nil {
		var fix string
		if _, statErr := os.Stat(o.Dirs.ConfigPath()); errors.Is(statErr, fs.ErrNotExist) {
			fix = "Create " + o.Dirs.ConfigPath() + " (docs/guide/worker.md shows one)."
		}
		add("FAIL", "config", err.Error(), fix)
		return r
	}
	add("ok", "config", fmt.Sprintf("%s: executor %q, %d %s", o.Dirs.ConfigPath(), cfg.Executor, len(cfg.Projects), plural(len(cfg.Projects), "Project", "Projects")), "")
	if len(cfg.Projects) == 0 {
		add("FAIL", "projects", "no Project is served", "Add a [[projects]] table with name = \"<kata Project>\" to worker.toml.")
	}
	if resp, err := Ask(ctx, o.Dirs, Request{Op: OpStatus}); err == nil && resp.OK {
		add("ok", "worker", fmt.Sprintf("running as process %d", resp.Status.PID), "")
	} else {
		add("note", "worker", "not running on this machine", "Start it with `tern-kata worker`.")
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Checkouts)) {
		if info, err := os.Stat(cfg.Checkouts[name]); err != nil || !info.IsDir() {
			add("FAIL", "checkout "+name, cfg.Checkouts[name]+" is not a directory", "Fix the path under [checkouts] in worker.toml.")
		} else {
			add("ok", "checkout "+name, cfg.Checkouts[name], "")
		}
		if !cronjob.PortableName(name) {
			add("warn", "checkout "+name, fmt.Sprintf("the key is not a portable name (1 to %d letters, digits, - _ . and not . or ..), so the Job card cannot save it and does not offer it", cronjob.MaxPortableNameBytes), "Rename the key under [checkouts] in worker.toml, and in any Project list that names it.")
		}
	}
	omp := o.Omp
	omp.Checkouts = slices.Concat(omp.Checkouts, slices.Sorted(maps.Values(cfg.Checkouts)))
	if cfg.usesHC() {
		client := o.HC
		if client == nil {
			client = hc.New(cfg.HC.bin(), cfg.HC.session())
		}
		if info, err := client.Info(ctx); err != nil {
			add("FAIL", "hc", fmt.Sprintf("session %q: %v", cfg.HC.session(), err), "Check that hc runs (`hc server status`) or fix [hc] in worker.toml; profiles of kind \"hc\" need it.")
		} else {
			add("ok", "hc", fmt.Sprintf("session %q: server %s (core %s)", cfg.HC.session(), cmp.Or(info.Version, "unknown version"), info.CoreID), "")
			if info.UptimeMs < hcFreshServerMs {
				add("warn", "hc", fmt.Sprintf("session %q: the server has been up for only %d s, so this check probably just started it", cfg.HC.session(), info.UptimeMs/1000), "Check that [hc] session in worker.toml names the session you meant; a wrong name starts an empty session.")
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Profiles)) {
		if profile := cfg.Profiles[name]; profile.isHC() {
			if path, err := exec.LookPath(profile.Argv[0]); err != nil {
				add("FAIL", "profile "+name, fmt.Sprintf("argv[0] %q was not found", profile.Argv[0]), "Install it, or set the profile's argv[0] to an absolute path.")
			} else {
				add("ok", "profile "+name, path+" (hc)", "")
			}
			continue
		}
		command := cfg.Profiles[name].command()
		if path, err := exec.LookPath(command); err != nil {
			add("FAIL", "profile "+name, fmt.Sprintf("command %q was not found", command), "Install it, or set the profile's command to an absolute path.")
		} else {
			add("ok", "profile "+name, path, "")
		}
		profile := cfg.Profiles[name]
		if !profile.LoadsAmbientExtensions() {
			continue
		}
		argProfile, hasArg := profile.ompProfile()
		if kata := omp.kataPlugin(argProfile, hasArg); kata != "" {
			add("warn", "profile "+name, "kata-plugin's omp extension is installed ("+kata+") and this profile loads omp's extensions, so each headless run gets its todo takeover: an issue for each task and up to 3 extra turns from its stop reminder",
				"Remove extensions = \"ambient\" from [profiles."+name+"] in worker.toml, or set extensions = \"none\".")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Secrets)) {
		if _, err := cfg.readSecret(name); err != nil {
			add("FAIL", "secret "+name, strings.TrimPrefix(err.Error(), "secret "+fmt.Sprintf("%q", name)+": "), "Fix the source under [secrets] in worker.toml.")
		} else {
			add("ok", "secret "+name, "readable (its value is never shown)", "")
		}
	}
	if o.Kata == nil {
		why := "no daemon"
		if o.KataErr != nil {
			why = o.KataErr.Error()
		}
		add("FAIL", "kata", why, "Start the kata daemon (`kata daemon start`) or run `kata doctor`.")
		return r
	}
	version, err := o.Kata.Ping(ctx)
	if err != nil {
		add("FAIL", "kata", err.Error(), "Upgrade kata to "+MinKataVersion+" or newer, or start its daemon.")
		return r
	}
	add("ok", "kata", "daemon "+version, "")
	projects, err := o.Kata.Projects(ctx)
	if err != nil {
		add("FAIL", "kata Projects", err.Error(), "")
		return r
	}
	served, upgrade := map[string]bool{}, false
	for _, pc := range cfg.Projects {
		served[pc.Name] = true
		i := slices.IndexFunc(projects, func(p Project) bool { return p.Name == pc.Name })
		if i < 0 {
			add("FAIL", "Project "+pc.Name, "kata has no such Project", "Create it, or fix the name in worker.toml.")
			continue
		}
		upgrade = o.checkProject(ctx, cfg, pc, projects[i], add) || upgrade
	}
	o.checkRuns(add)
	for _, p := range projects {
		if served[p.Name] {
			continue
		}
		list, err := o.Kata.Jobs(ctx, p.ID)
		if err != nil {
			continue
		}
		n := 0
		for _, j := range list.Jobs {
			if !j.Native() {
				n++
			}
		}
		if n > 0 {
			add("note", "Project "+p.Name, fmt.Sprintf("has %d adapter %s and is not served", n, plural(n, "job", "jobs")), "To serve it (anyone who can write its jobs can then run prompts here, and commands once it has commands = true), add to worker.toml:\n[[projects]]\nname = "+fmt.Sprintf("%q", p.Name))
		}
	}
	if upgrade {
		add("note", "upgrade", "some jobs are set aside only because worker.toml does not list their secrets or allow command steps; `tern-kata worker upgrade` adds what they use.", "")
	}
	return r
}

// checkProject reports whether it set a job aside only for something `worker upgrade` can add.
func (o DoctorOptions) checkProject(ctx context.Context, cfg Config, pc ProjectConfig, p Project, add func(level, subject, detail, fix string)) (upgrade bool) {
	subject := "Project " + pc.Name
	caps, err := o.Kata.Capabilities(ctx, p.ID)
	switch {
	case err != nil:
		add("FAIL", subject, "cannot read the cron capabilities: "+err.Error(), "Upgrade kata to "+MinKataVersion+" or newer.")
		return
	case !caps.Has("cron_v1"):
		add("FAIL", subject, "the daemon does not advertise cron_v1", "Upgrade kata to "+MinKataVersion+" or newer.")
		return
	case caps.ProjectUID != p.UID:
		add("FAIL", subject, fmt.Sprintf("the daemon answers for Project %s where %q resolves to %s", caps.ProjectUID, p.Name, p.UID), "")
		return
	}
	instance, err := o.Kata.Instance(ctx)
	if err != nil {
		add("FAIL", subject, "cannot read the daemon's instance: "+err.Error(), "")
		return
	}
	actor := cmp.Or(pc.Actor, cfg.Actor, o.Actor)
	now := pin{ProjectUID: p.UID, InstanceUID: instance.UID, Name: p.Name, Actor: actor, AuthActor: instance.Actor, Executor: cfg.Executor}
	if prev, ok := readPin(o.Dirs.Pin(p.UID)); ok {
		if diff := pinDifferences(prev, now); len(diff) > 0 {
			add("FAIL", subject, "its pinned route differs: "+strings.Join(diff, "; "), "There is no repin command: restore the old values, or use a new state folder and executor.")
			return
		}
	}
	owner, generation, live, err := readLease(ctx, o.Kata, o.Clock, p.ID)
	switch {
	case err != nil:
		add("FAIL", subject, "the lease could not be read: "+err.Error(), "")
	case owner != "" && live && owner != cfg.Executor:
		add("FAIL", subject, fmt.Sprintf("another worker (%s) holds the lease (generation %d); this worker would admit nothing", owner, generation), "Stop that worker, wait 10 minutes for its lease to expire, or run `tern-kata worker --takeover`.")
	case owner == cfg.Executor:
		add("ok", subject, fmt.Sprintf("this executor holds the lease (generation %d)", generation), "")
	default:
		add("ok", subject, "the lease is free", "")
	}
	if e := caps.Execution; e != nil && e.Mode != "all" && e.Mode != "" {
		add("note", subject, fmt.Sprintf("kata runs %s replicated cron jobs here (member %s)", e.Mode, e.MemberActor), "")
	}
	if e := caps.Execution; e != nil && e.ObserveDenied {
		add("FAIL", subject, observeProblem, observeFix)
	}
	if text := projectPauseText(p.Name, caps.ProjectPause); text != "" {
		add("warn", subject, text, "Resume it with `kata cron resume`.")
	}
	if list, err := o.Kata.Jobs(ctx, p.ID); err == nil {
		aside, warnings, _ := definitionNotes(ctx, o.Kata, cfg, pc, p.ID, list.Jobs, o.Clock.Now(), caps.Execution)
		aside = withCutoffNotes(list.Jobs, list.Passovers, aside)
		for _, n := range aside {
			if n.Text == observeProblem {
				continue // the Project's own line above says it once
			}
			fix := "Edit the job, or worker.toml, so the worker can run it."
			if n.Fix != "" {
				fix = n.Fix
			}
			if n.Policy && n.Fix == "" {
				fix = "Ask the daemon's owner to set [cron].replica_execute or [[cron.project]] execute, or run the job on the hub."
			}
			add("FAIL", subject, fmt.Sprintf("job %q is set aside: %s", n.Name, n.Text), fix)
			upgrade = upgrade || n.Upgrade
		}
		for _, n := range warnings {
			add("note", subject, fmt.Sprintf("job %q %s", n.Name, n.Text), "")
		}
	}
	// Runs kata says are running for this executor with no local journal are never rerun.
	store := NewStore(o.Dirs, Hooks{})
	runs, err := o.Kata.Runs(ctx, p.ID, cronjob.RunRunning)
	if err != nil {
		add("warn", subject, "cannot read the running runs: "+err.Error(), "")
	}
	for _, run := range runs {
		if run.ExecutorLabel != cfg.Executor {
			continue
		}
		if _, err := store.Load(run.UID); errors.Is(err, ErrNoJournal) && !store.IsQuarantined(run.UID) {
			detail := fmt.Sprintf("run %s is running in kata for this executor but this machine has no journal of it; it is never rerun", run.UID)
			fix := "Record it as `unknown` (\"local state lost\") with `tern-kata worker abandon " + run.UID + "`; do not delete anything to unblock the job."
			if run.Stale {
				detail += fmt.Sprintf(" (kata marks it stale since %s)", run.StaleAt.UTC().Format(time.RFC3339))
				fix += " On kata v0.26 or newer, `kata cron run reap " + run.UID + " --apply` marks it unknown from any machine and keeps its summary; it does not record the local-state-lost note."
			}
			add("FAIL", subject, detail, fix)
		}
	}
	runDirs, _ := os.ReadDir(o.Dirs.Runs())
	for _, e := range runDirs {
		if !e.IsDir() {
			continue
		}
		j, err := store.Load(e.Name())
		if err != nil || j.ProjectUID != p.UID || j.Executor != cfg.Executor {
			continue
		}
		for _, why := range j.Inspections() {
			add("FAIL", subject, fmt.Sprintf("run %s needs inspection: %s", j.RunUID, why), "Read the run in kata (`kata cron run show`) and decide what it should say; the worker never overwrites it.")
		}
	}
	return upgrade
}

// checkRuns reports what belongs to no one Project: quarantined runs and run folders whose journal cannot be read.
func (o DoctorOptions) checkRuns(add func(level, subject, detail, fix string)) {
	store := NewStore(o.Dirs, Hooks{})
	for _, uid := range store.Quarantine() {
		detail := fmt.Sprintf("run %s: its journal could not be read and is kept whole under %s; the run is never repeated", uid, store.Quarantined(uid))
		if by, seen := store.Acknowledged(uid); seen {
			add("note", "quarantine", detail+" (acknowledged by "+by+")"+store.lostNote(uid), "")
			continue
		}
		add("FAIL", "quarantine", detail, "Abandon it with `tern-kata worker abandon "+uid+"`: that records the run unknown in kata when kata still shows it running, stops an omp agent the worker runs for it, and lets its job, when that forbids overlap, run again once the agent no longer runs. The folder stays and keeps the veto.")
	}
	runDirs, _ := os.ReadDir(o.Dirs.Runs())
	for _, e := range runDirs {
		if !e.IsDir() {
			continue
		}
		// A read failure is not damage, so the worker keeps the run in place and admits nothing until it can read it.
		if _, err := store.Load(e.Name()); err != nil && !errors.Is(err, ErrNoJournal) && !errors.Is(err, errDamagedJournal) {
			add("FAIL", "runs", fmt.Sprintf("run %s: its journal cannot be read (%s), so the worker admits nothing", e.Name(), err), "Fix its permissions, or move the folder out of "+o.Dirs.Runs()+" if the run is gone; the worker recovers on its next pass.")
		}
	}
}
