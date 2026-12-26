package worker

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/data/ompext"
	"github.com/Dangerboi/tern-kata/internal/envname"
	"go.kenn.io/kit/pathresolve"
)

// Dirs are the two folders the worker uses: Config holds worker.toml beside filters.toml, State holds the lock, the
// control socket, the pins, cursors and run journals (ADR-0006, ADR-0010). Tests point both at temporary folders.
type Dirs struct {
	Config, State string
}

// ConfigDir is os.UserConfigDir()/tern-kata: the one rule for tern-kata's config folder, shared by worker.toml and the Pane's
// filters.toml and views.toml. It needs no state folder. The Luau host half (host.luau) does not repeat it: it asks
// `tern-kata worker supervised`.
func ConfigDir() (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(config, "tern-kata"), nil
}

// DefaultDirs is ConfigDir and $XDG_STATE_HOME/tern-kata, else ~/.local/state/tern-kata. When only the state folder cannot
// be found, the error comes back with Config still set, so a caller that needs only the config folder can go on.
func DefaultDirs() (Dirs, error) {
	config, err := ConfigDir()
	if err != nil {
		return Dirs{}, err
	}
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Dirs{Config: config}, err
		}
		state = filepath.Join(home, ".local", "state")
	}
	return Dirs{Config: config, State: filepath.Join(state, "tern-kata")}, nil
}

// FileExists reports whether path exists, whatever it is; the Dirs helpers and the pin scan use it.
func FileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (d Dirs) ConfigPath() string { return filepath.Join(d.Config, ConfigFileName) }

// Lock is worker.lock, the one-worker-per-machine lock (ADR-0006).
func (d Dirs) Lock() string { return filepath.Join(d.State, "worker.lock") }

// Socket is the control socket (ADR-0004).
func (d Dirs) Socket() string { return filepath.Join(d.State, "worker.sock") }

func (d Dirs) Runs() string { return filepath.Join(d.State, "runs") }

// Quarantine holds journals that could not be read, whole, under the same uid; a quarantined uid is never prepared again.
func (d Dirs) Quarantine() string { return filepath.Join(d.State, "quarantine", "runs") }

func (d Dirs) ProjectDir(projectUID string) string {
	return filepath.Join(d.State, "projects", projectUID)
}

// Pin is the Project's pin file (see pin); pinFiles lists every Project's.
func (d Dirs) Pin(projectUID string) string {
	return filepath.Join(d.ProjectDir(projectUID), "pin.json")
}

// pinFiles lists the pin files that exist. It reads the folder rather than globbing, since the state path may hold
// glob characters.
func (d Dirs) pinFiles() []string {
	entries, _ := os.ReadDir(filepath.Join(d.State, "projects"))
	var files []string
	for _, e := range entries {
		if e.IsDir() {
			if path := d.Pin(e.Name()); FileExists(path) {
				files = append(files, path)
			}
		}
	}
	return files
}

// Skips is the Project's skip record file: the occurrences its conditions skipped (ADR-0016).
func (d Dirs) Skips(projectUID string) string {
	return filepath.Join(d.ProjectDir(projectUID), "skips.json")
}

// Requests is the Project's file of the kata run and cancel requests this worker answered (ADR-0023).
func (d Dirs) Requests(projectUID string) string {
	return filepath.Join(d.ProjectDir(projectUID), "requests.json")
}

// Reports is the Project's reports folder: the unsupported and dropped reports the worker writes to kata (ADR-0020).
func (d Dirs) Reports(projectUID string) string {
	return filepath.Join(d.ProjectDir(projectUID), "reports")
}

// Config is worker.toml, strictly decoded (ADR-0010). It names what the worker may serve and holds no secret value.
type Config struct {
	// Executor labels this worker's runs and its Project leases; unique and stable, at most 256 bytes, no whitespace.
	Executor  string                  `toml:"executor"`
	Actor     string                  `toml:"actor"`
	Limits    Limits                  `toml:"limits"`
	Projects  []ProjectConfig         `toml:"projects"`
	Checkouts map[string]string       `toml:"checkouts"`
	Profiles  map[string]Profile      `toml:"profiles"`
	Secrets   map[string]SecretSource `toml:"secrets"`
	// HC names the hc (herdr-core) session that profiles of kind "hc" run their agents in.
	HC HCConfig `toml:"hc"`
}

// Limits are the worker-wide limits; zero values mean the defaults of ADR-0007 and ADR-0010.
type Limits struct {
	MaxActiveRuns  int    `toml:"max_active_runs"`
	DefaultTimeout string `toml:"default_timeout"`
	MaxTimeout     string `toml:"max_timeout"`
	MaxRunPrompts  int    `toml:"max_run_prompts"`
	// PauseAfterFailures is how many runs of one job recorded failed in a row pause it; nil means the default, 0 turns pausing off.
	PauseAfterFailures *int `toml:"pause_after_failures"`
}

// ProjectConfig lists one served Project; it is trusted, including its job and workflow authors.
type ProjectConfig struct {
	Name      string   `toml:"name"`
	Capacity  int      `toml:"capacity"`
	Actor     string   `toml:"actor"`
	Checkouts []string `toml:"checkouts"`
	Profiles  []string `toml:"profiles"`
	// Secrets names the [secrets] entries this Project's jobs may use. Unlike the other lists an empty one allows
	// nothing: a job written for one Project must not reach a secret meant for another.
	Secrets  []string `toml:"secrets"`
	Commands bool     `toml:"commands"`
}

// DefaultCommand is the agent program a Profile runs when its Command is blank, and the one `worker init` writes.
const DefaultCommand = ompext.Program

// Profile kinds: a profile with no kind is an omp profile, a headless omp child of the worker. An "hc" profile runs any
// agent CLI as a terminal in an hc session, where a person can attach to watch it.
const (
	ProfileKindOmp = "omp"
	ProfileKindHC  = "hc"
)

type Profile struct {
	// Kind is "omp" (also what a missing key means) or "hc". An hc profile takes Argv, Model and ModelFlag only; an omp
	// profile takes everything else.
	Kind     string   `toml:"kind" json:",omitempty"`
	Command  string   `toml:"command"`
	Model    string   `toml:"model"`
	Thinking string   `toml:"thinking"`
	Args     []string `toml:"args"`
	// Extensions picks which omp extensions the profile's runs load: "none" (the default when the key is missing),
	// "ambient" (omp's own discovery) or a list of absolute paths (ADR-0010).
	Extensions Extensions `toml:"extensions"`
	// MaxCost caps what a run whose agents use this profile may spend, in US dollars; 0 is no cap. A job's
	// options.max_cost can only lower it.
	MaxCost float64 `toml:"max_cost" json:",omitempty"`
	// Argv is the agent command line of an hc profile; its first element is resolved to an absolute path when a run is
	// prepared. ModelFlag is the flag the profile's Model follows: the run appends `<model_flag> <model>`.
	Argv      []string `toml:"argv" json:",omitempty"`
	ModelFlag string   `toml:"model_flag" json:",omitempty"`
}

// isHC reports whether the profile runs its agent in an hc terminal.
func (p Profile) isHC() bool { return p.Kind == ProfileKindHC }

// validateKind is the strict decoding of kind and of the keys each kind takes (ADR-0010).
func (p Profile) validateKind(name string) error {
	switch p.Kind {
	case "", ProfileKindOmp:
		if len(p.Argv) > 0 || p.ModelFlag != "" {
			return fmt.Errorf("profiles.%s: argv and model_flag belong to kind = \"hc\" profiles", name)
		}
	case ProfileKindHC:
		switch {
		case runtime.GOOS == "windows":
			return fmt.Errorf("profiles.%s: kind = \"hc\" is not supported on Windows", name)
		case p.Command != "" || p.Thinking != "" || len(p.Args) > 0 || p.Extensions.Mode != "" || p.Extensions.bad != "" || p.MaxCost != 0:
			return fmt.Errorf("profiles.%s: command, thinking, args, extensions and max_cost belong to omp profiles; an hc profile takes argv, model and model_flag", name)
		case len(p.Argv) == 0 || p.Argv[0] == "":
			return fmt.Errorf("profiles.%s: an hc profile needs argv, the agent's command line", name)
		case strings.ContainsAny(p.Argv[0], `/\`) && !filepath.IsAbs(p.Argv[0]):
			return &FieldError{FieldCommand, fmt.Errorf("profiles.%s: argv[0] %q must be absolute or a name on PATH", name, p.Argv[0])}
		case slices.ContainsFunc(p.Argv, func(a string) bool { return strings.ContainsAny(a, "\x00\r\n") }):
			return fmt.Errorf("profiles.%s: argv holds a line break or NUL", name)
		case p.Model != "" && p.ModelFlag == "":
			return fmt.Errorf("profiles.%s: model needs model_flag, the flag the agent takes its model with", name)
		case p.ModelFlag != "" && p.Model == "":
			return fmt.Errorf("profiles.%s: model_flag needs model", name)
		}
	default:
		return fmt.Errorf("profiles.%s: kind %q is not \"omp\" or \"hc\"", name, p.Kind)
	}
	return nil
}

// HCConfig is worker.toml's [hc] table.
type HCConfig struct {
	// Session is the hc session the agents' terminals live in; default "default".
	Session string `toml:"session"`
	// Bin is the hc program, looked up on PATH when it is a bare name; default "hc".
	Bin string `toml:"bin"`
}

var hcSessionName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func (h HCConfig) validate() error {
	if h.Session != "" && !hcSessionName.MatchString(h.Session) {
		return errors.New("hc: session is 1 to 64 of A-Z a-z 0-9 . _ -")
	}
	if strings.ContainsAny(h.Bin, "\x00\r\n") || h.Bin != "" && strings.ContainsAny(h.Bin, `/\`) && !filepath.IsAbs(h.Bin) {
		return fmt.Errorf("hc: bin %q must be absolute or a name on PATH", h.Bin)
	}
	return nil
}

func (h HCConfig) session() string { return cmp.Or(h.Session, "default") }
func (h HCConfig) bin() string     { return cmp.Or(h.Bin, "hc") }

// usesHC reports whether any profile runs its agent through hc.
func (c Config) usesHC() bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(c.Profiles)), Profile.isHC)
}

const (
	ExtensionsAmbient = "ambient"
	ExtensionsNone    = "none"
)

// Extensions is a profile's `extensions` key: the string "ambient" or "none", or a list of absolute extension paths.
// The zero value is none: a missing key runs omp with --no-extensions. A form that does not fit is kept in bad and
// refused when the config is validated, where the profile's name is known.
type Extensions struct {
	// Mode is "" (a missing key, which means none) or ExtensionsAmbient, ExtensionsNone, or "list" when Paths is set.
	Mode  string
	Paths []string
	bad   string
}

const extensionsList = "list"

func (e *Extensions) UnmarshalTOML(data any) error {
	*e = Extensions{}
	switch v := data.(type) {
	case string:
		if v != ExtensionsAmbient && v != ExtensionsNone {
			e.bad = fmt.Sprintf("%q is not \"ambient\", \"none\" or a list of absolute paths", v)
			return nil
		}
		e.Mode = v
	case []any:
		e.Mode = extensionsList
		for _, item := range v {
			path, ok := item.(string)
			if !ok {
				e.bad = "a list must hold only paths (strings)"
				return nil
			}
			e.Paths = append(e.Paths, path)
		}
	default:
		e.bad = "must be \"ambient\", \"none\" or a list of absolute paths"
	}
	return nil
}

func (e Extensions) validate() string {
	if e.bad != "" {
		return e.bad
	}
	if e.Mode != extensionsList {
		return ""
	}
	if len(e.Paths) == 0 {
		return "an empty list loads nothing; use \"none\" for that"
	}
	for _, p := range e.Paths {
		if !filepath.IsAbs(p) {
			return fmt.Sprintf("path %q must be absolute (omp refuses relative --trusted-extension paths)", p)
		}
	}
	return ""
}

// Ambient is true only when the profile opts in to omp's own discovery, so kata-plugin's takeover may load.
func (e Extensions) Ambient() bool { return e.Mode == ExtensionsAmbient }

// args are the omp flags the key stands for. A missing key is "none"; omp keeps explicit -e, --hook and
// --trusted-extension paths under --no-extensions, so a profile's args can still name what it loads.
func (e Extensions) args() []string {
	switch e.Mode {
	case "", ExtensionsNone:
		return []string{"--no-extensions"}
	case extensionsList:
		var out []string
		for _, p := range e.Paths {
			out = append(out, "--trusted-extension", p)
		}
		return out
	}
	return nil
}

func (p Profile) hasArg(flags ...string) bool {
	return ompext.HasFlag(p.Args, flags...)
}

// LoadsAmbientExtensions is true when a run of the profile lets omp discover its extensions: neither the `extensions`
// key nor the profile's own args (--no-extensions, --trusted-extension) switch discovery off.
func (p Profile) LoadsAmbientExtensions() bool {
	return p.Extensions.Ambient() && !p.hasArg("--no-extensions", "--trusted-extension")
}

// ompProfile is the omp profile the profile's args select with --profile <name> or --profile=<name> (the last wins, as
// in omp); ok is false when they select none.
func (p Profile) ompProfile() (name string, ok bool) {
	for i, a := range p.Args {
		if value, found := strings.CutPrefix(a, "--profile="); found {
			name, ok = value, true
		} else if a == "--profile" && i+1 < len(p.Args) {
			name, ok = p.Args[i+1], true
		}
	}
	return name, ok
}

type SecretSource struct {
	Env  string `toml:"env"`
	File string `toml:"file"`
}

const (
	// DefaultTimeout and MaxTimeout bound a run when a job names none or too much.
	DefaultTimeout = 2 * time.Hour
	MaxTimeout     = 8 * time.Hour
	// DefaultRunPrompts is max_run_prompts' default (ADR-0010).
	DefaultRunPrompts = 12
)

var secretName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,256}$`)

// LoadConfig reads and validates path. A missing file is an error that says where worker.toml belongs.
func LoadConfig(path string) (Config, error) {
	var c Config
	meta, err := toml.DecodeFile(path, &c)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, fmt.Errorf("no worker config at %s; see docs/guide/worker.md", path)
	}
	if err := c.checkDecoded(meta, err, path); err != nil {
		return Config{}, err
	}
	return c, nil
}

// checkDecoded is what both loaders do after decoding: the decode error, keys the schema does not know, and validation,
// each named with the given file name.
func (c *Config) checkDecoded(meta toml.MetaData, err error, name string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if undecoded := meta.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, len(undecoded))
		for i, k := range undecoded {
			keys[i] = k.String()
		}
		return fmt.Errorf("%s: unknown key %s", name, strings.Join(keys, ", "))
	}
	if err := c.refuseExplicitZeros(meta); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if err := c.validate(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// refuseExplicitZeros fails a zero that was written out: an unset max_active_runs, max_run_prompts or capacity takes its
// default, but a written 0 is not a positive number and would otherwise turn into the default unseen. A project's capacity
// is in an array of tables, where the decoder keeps no per-project key, so a written capacity that left a project at 0 is
// counted instead.
func (c *Config) refuseExplicitZeros(meta toml.MetaData) error {
	if meta.IsDefined("limits", "max_active_runs") && c.Limits.MaxActiveRuns == 0 {
		return errors.New("limits: max_active_runs must be positive; remove the line for no limit")
	}
	if meta.IsDefined("limits", "max_run_prompts") && c.Limits.MaxRunPrompts == 0 {
		return errors.New("limits: max_run_prompts must be 1 to 100; remove the line for the default")
	}
	for name, p := range c.Profiles {
		if p.MaxCost == 0 && meta.IsDefined("profiles", name, "max_cost") {
			return fmt.Errorf("profiles.%s: max_cost must be an amount in dollars above 0; remove the line for no cap", name)
		}
	}
	written := 0
	for _, k := range meta.Keys() {
		if len(k) == 2 && k[0] == "projects" && k[1] == "capacity" {
			written++
		}
	}
	for _, p := range c.Projects {
		if p.Capacity != 0 {
			written--
		}
	}
	if written > 0 {
		return errors.New("projects: capacity must be positive; remove the line for the default")
	}
	return nil
}

const (
	FieldExecutor = "executor"
	FieldCommand  = "command"
)

// FieldError is a validation failure about one worker.toml field: Field is FieldExecutor or FieldCommand, so a caller
// finds the input at fault without reading the message.
type FieldError struct {
	Field string
	Err   error
}

func (e *FieldError) Error() string { return e.Err.Error() }
func (e *FieldError) Unwrap() error { return e.Err }

func (c *Config) validate() error {
	if c.Executor == "" {
		return &FieldError{FieldExecutor, errors.New("executor is required: a unique, stable label for this machine's worker")}
	}
	if len(c.Executor) > 256 || strings.ContainsAny(c.Executor, " \t\r\n") {
		return &FieldError{FieldExecutor, errors.New("executor must be at most 256 bytes with no whitespace")}
	}
	if c.Limits.MaxActiveRuns < 0 || c.Limits.MaxRunPrompts < 0 || c.Limits.MaxRunPrompts > 100 {
		return errors.New("limits: max_active_runs must be positive and max_run_prompts 1 to 100")
	}
	if n := c.Limits.PauseAfterFailures; n != nil && *n < 0 {
		return errors.New("limits: pause_after_failures must be 0 (never pause) or more")
	}
	if _, err := c.Limits.parse(c.Limits.DefaultTimeout, DefaultTimeout, "default_timeout"); err != nil {
		return err
	}
	if _, err := c.Limits.parse(c.Limits.MaxTimeout, MaxTimeout, "max_timeout"); err != nil {
		return err
	}
	if c.maxTimeout() < c.defaultTimeout() {
		return errors.New("limits: max_timeout must be at least default_timeout")
	}
	if _, ok := c.Profiles["default"]; !ok {
		return errors.New("profiles.default is required")
	}
	if err := c.HC.validate(); err != nil {
		return err
	}
	for name, p := range c.Profiles {
		if err := p.validateKind(name); err != nil {
			return err
		}
		if p.isHC() {
			continue
		}
		if p.MaxCost != 0 {
			switch {
			case !(p.MaxCost > 0) || math.IsInf(p.MaxCost, 0):
				return fmt.Errorf("profiles.%s: max_cost must be an amount in dollars above 0", name)
			case !p.canCap():
				return fmt.Errorf("profiles.%s: max_cost needs command to be omp: no other program takes --max-cost", name)
			case p.hasArg("--max-cost"):
				return fmt.Errorf("profiles.%s: max_cost cannot be combined with --max-cost in args", name)
			}
		}
		if why := p.Extensions.validate(); why != "" {
			return fmt.Errorf("profiles.%s: extensions: %s", name, why)
		}
		if p.Extensions.Mode == extensionsList && p.hasArg("-e", "--extension", "--hook") {
			return fmt.Errorf("profiles.%s: extensions: a list cannot be combined with -e, --extension or --hook in args (omp refuses that combination)", name)
		}
		if p.Command != "" && strings.ContainsAny(p.Command, `/\`) && !filepath.IsAbs(p.Command) {
			return &FieldError{FieldCommand, fmt.Errorf("profiles.%s: command %q must be absolute or a name on PATH", name, p.Command)}
		}
	}
	for key, dir := range c.Checkouts {
		if !filepath.IsAbs(dir) {
			return fmt.Errorf("checkouts.%s: %q is not an absolute directory", key, dir)
		}
	}
	for name, s := range c.Secrets {
		if !secretName.MatchString(name) {
			return fmt.Errorf("secrets.%s: names are 1 to 256 of A-Z a-z 0-9 . _ -", name)
		}
		if (s.Env == "") == (s.File == "") {
			return fmt.Errorf("secrets.%s: give exactly one of env and file", name)
		}
		if _, home := homeRest(s.File); s.File != "" && !home && !filepath.IsAbs(s.File) {
			return fmt.Errorf("secrets.%s: file %q must be absolute or start with ~/", name, s.File)
		}
		if why := credentialAlias(s); why != "" {
			return fmt.Errorf("secrets.%s: %s", name, why)
		}
	}
	seen := map[string]bool{}
	for i, p := range c.Projects {
		if p.Name == "" {
			return fmt.Errorf("projects[%d]: name is required", i)
		}
		if seen[p.Name] {
			return fmt.Errorf("projects: %q is listed twice", p.Name)
		}
		seen[p.Name] = true
		if p.Capacity < 0 {
			return fmt.Errorf("projects.%s: capacity must be positive", p.Name)
		}
		for _, key := range p.Checkouts {
			if _, ok := c.Checkouts[key]; !ok {
				return fmt.Errorf("projects.%s: checkout %q is not in [checkouts]", p.Name, key)
			}
		}
		for _, name := range p.Profiles {
			if _, ok := c.Profiles[name]; !ok {
				return fmt.Errorf("projects.%s: profile %q is not in [profiles]", p.Name, name)
			}
		}
		for _, name := range p.Secrets {
			if _, ok := c.Secrets[name]; !ok {
				return fmt.Errorf("projects.%s: secret %q is not in [secrets]", p.Name, name)
			}
		}
	}
	return nil
}

func (Limits) parse(text string, fallback time.Duration, name string) (time.Duration, error) {
	if text == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(text)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("limits.%s: %q is not a positive duration like 2h", name, text)
	}
	return d, nil
}

// defaultTimeout is default_timeout; unset, it is DefaultTimeout or max_timeout when that is shorter, so a lone
// max_timeout under 2h is valid.
func (c Config) defaultTimeout() time.Duration {
	d, _ := c.Limits.parse(c.Limits.DefaultTimeout, DefaultTimeout, "")
	if c.Limits.DefaultTimeout == "" {
		d = min(d, c.maxTimeout())
	}
	return d
}

func (c Config) maxTimeout() time.Duration {
	d, _ := c.Limits.parse(c.Limits.MaxTimeout, MaxTimeout, "")
	return d
}

const DefaultPauseAfterFailures = 3

func (c Config) PauseAfterFailures() int {
	if c.Limits.PauseAfterFailures == nil {
		return DefaultPauseAfterFailures
	}
	return *c.Limits.PauseAfterFailures
}

func (c Config) MaxRunPrompts() int {
	if c.Limits.MaxRunPrompts == 0 {
		return DefaultRunPrompts
	}
	return c.Limits.MaxRunPrompts
}

const defaultCapacity = 3

func (c Config) project(name string) (ProjectConfig, bool) {
	i := slices.IndexFunc(c.Projects, func(p ProjectConfig) bool { return p.Name == name })
	if i < 0 {
		return ProjectConfig{}, false
	}
	p := c.Projects[i]
	if p.Capacity == 0 {
		p.Capacity = defaultCapacity
	}
	return p, true
}

// allowsCheckout and allowsProfile apply a Project's optional allowlists; an empty list allows all.
func (p ProjectConfig) allowsCheckout(key string) bool {
	return len(p.Checkouts) == 0 || slices.Contains(p.Checkouts, key)
}

// PickerChoices are the profile names and checkout keys the Job card offers for the named Project, sorted: the ones its
// allowlists let through (all, when it lists none or worker.toml does not serve it). A checkout key that is not a
// portable name is left out: the card could not save it.
func (c Config) PickerChoices(project string) (profiles, checkouts []string) {
	pc, _ := c.project(project)
	for _, name := range slices.Sorted(maps.Keys(c.Profiles)) {
		if pc.allowsProfile(name) {
			profiles = append(profiles, name)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(c.Checkouts)) {
		if cronjob.PortableName(key) && pc.allowsCheckout(key) {
			checkouts = append(checkouts, key)
		}
	}
	return profiles, checkouts
}

func (p ProjectConfig) allowsProfile(name string) bool {
	return len(p.Profiles) == 0 || slices.Contains(p.Profiles, name)
}

// allowsSecret is true only for a secret the Project lists; an empty list allows none.
func (p ProjectConfig) allowsSecret(name string) bool {
	return slices.Contains(p.Secrets, name)
}

// secretEnvNames are the environment variables the [secrets] env sources read. A child inherits none of them: a job
// gets only the secrets it names (ADR-0009), not every variable another job's or Project's secret came from. Names
// are upper-cased when caseInsensitive (Windows).
func (c Config) secretEnvNames(caseInsensitive bool) map[string]bool {
	hidden := map[string]bool{}
	for _, src := range c.Secrets {
		if src.Env == "" {
			continue
		}
		hidden[envname.Key(src.Env, caseInsensitive)] = true
	}
	return hidden
}

func (c Config) readSecret(name string) (string, error) {
	return c.loadSecret(name, true)
}

// readSecretRaw reads a secret's value with none of readSecret's refusals but regular file and size. It is for masking,
// which must cover every value a run could have held, including one a refusal that arose after the run started (a link,
// a looser mode, another alias) now blocks.
func (c Config) readSecretRaw(name string) (string, error) {
	return c.loadSecret(name, false)
}

// errNotRegular is what openSecretFile reports for a link (when links are refused) or any file that is not regular.
var errNotRegular = errors.New("not a regular file")

// loadSecret reads a secret. strict is the job path: links, a mode other than 0600 and a foreign owner are refused,
// judged on the file actually opened and read. Not strict (masking) follows links and checks only that the file is
// regular and within the cap.
func (c Config) loadSecret(name string, strict bool) (string, error) {
	src, ok := c.Secrets[name]
	if !ok {
		return "", fmt.Errorf("secret %q is not defined in worker.toml", name)
	}
	// Checked again at each read, not only when worker.toml loaded: a folder on the way may have become a link since,
	// and kata's config may have come to name the variable or file.
	var credFiles []string
	if strict {
		var why string
		if why, credFiles = credentialAliasFiles(src); why != "" {
			return "", fmt.Errorf("secret %q: %s", name, why)
		}
	}
	if src.Env != "" {
		value, ok := os.LookupEnv(src.Env)
		if !ok {
			return "", fmt.Errorf("secret %q: environment variable %s is not set", name, src.Env)
		}
		return value, nil
	}
	path, err := expandHome(src.File)
	if err != nil {
		return "", fmt.Errorf("secret %q: %w", name, err)
	}
	f, info, err := openSecretFile(path, !strict)
	if errors.Is(err, errNotRegular) {
		if strict {
			return "", fmt.Errorf("secret %q: %s is not a regular file (links are refused)", name, path)
		}
		return "", fmt.Errorf("secret %q: %s is not a regular file", name, path)
	}
	if err != nil {
		return "", fmt.Errorf("secret %q: %w", name, err)
	}
	defer f.Close()
	if strict {
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
			return "", fmt.Errorf("secret %q: %s must be private (mode 0600), it is %o", name, path, info.Mode().Perm())
		}
		if foreignOwned(info) {
			return "", fmt.Errorf("secret %q: %s must be owned by the user the worker runs as", name, path)
		}
		if why := openedAlias(src, info, credFiles); why != "" {
			return "", fmt.Errorf("secret %q: %s", name, why)
		}
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxSecretFileBytes+1))
	if err != nil {
		return "", fmt.Errorf("secret %q: %w", name, err)
	}
	if len(raw) > maxSecretFileBytes {
		return "", fmt.Errorf("secret %q: %s is larger than %d bytes", name, path, maxSecretFileBytes)
	}
	return strings.TrimRight(string(raw), "\r\n"), nil
}

// maxSecretFileBytes caps a secret file's size: the same as MaxPromptBytes, as no credential a prompt could not carry
// is one a job is handed.
const maxSecretFileBytes = MaxPromptBytes

func (p Profile) command() string {
	if p.Command == "" {
		return DefaultCommand
	}
	return p.Command
}

// credentialAlias says why a secret source is one of kata's own credential sources, empty when it is not. A job could
// otherwise be handed the token the worker reaches kata with (ADR-0010).
func credentialAlias(s SecretSource) string {
	why, _ := credentialAliasFiles(s)
	return why
}

// credentialAliasFiles is credentialAlias that also returns the credential files a file secret was compared against, so
// the file actually opened can be compared by identity again (a hard link renamed in after the path check).
func credentialAliasFiles(s SecretSource) (string, []string) {
	for _, name := range []string{"KATA_AUTH_TOKEN", "KATA_AUTH_TOKEN_FILE", "KATA_MCP_TOKEN_FILE"} {
		if s.Env != "" && envname.Equal(s.Env, name, envFolds) {
			return s.Env + " is kata's credential; a secret may not alias it", nil
		}
	}
	home := kataHome()
	cfg := readKataSources(home)
	if s.Env != "" {
		if key, ok := cfg.envs[envname.Key(s.Env, envFolds)]; ok {
			return s.Env + " is the variable kata's config names as " + key + "; a secret may not alias kata's credential", nil
		}
		return "", nil
	}
	if s.File == "" {
		return "", nil
	}
	path, err := expandHome(s.File)
	if err != nil {
		return "", nil
	}
	var files []string
	for _, name := range []string{"KATA_AUTH_TOKEN_FILE", "KATA_MCP_TOKEN_FILE"} {
		if tokenFile := strings.TrimSpace(os.Getenv(name)); tokenFile != "" {
			if samePath(path, kataExpand(tokenFile)) {
				return s.File + " is the file " + name + " names; a secret may not alias kata's credential", nil
			}
			files = append(files, kataExpand(tokenFile))
		}
	}
	// Compared by identity, not by where the secret sits: a hard link outside kata's home, or the target of a link
	// kata's home holds (GNU stow), is the same credential. Only the files kata's config names and the one it keeps
	// by name are compared, not everything in the home.
	for _, src := range cfg.files {
		if samePath(path, src.path) {
			return s.File + " is the file kata's config names as " + src.key + "; a secret may not alias kata's credential", nil
		}
		files = append(files, src.path)
	}
	// A local [[daemon]] profile keeps its own home, which kata reads like KATA_HOME.
	for _, dir := range append([]string{home}, cfg.homes...) {
		if dir == "" {
			continue
		}
		if samePath(path, filepath.Join(dir, kataAutoTokenFile)) {
			return s.File + " is kata's own token file; a secret may not alias kata's credential", nil
		}
		files = append(files, filepath.Join(dir, kataAutoTokenFile))
		inside, err := insidePath(dir, path)
		if err != nil {
			return s.File + " cannot be resolved (" + err.Error() + "); a secret path that may lead into kata's home is refused", nil
		}
		if inside {
			return s.File + " is inside kata's home, where its credentials live; a secret may not alias them", nil
		}
	}
	return "", files
}

// openedAlias says why an opened secret file is one of the credential files, by identity; empty when it is not. It is
// the check on the file actually read, after credentialAliasFiles judged the path.
func openedAlias(s SecretSource, opened os.FileInfo, files []string) string {
	for _, f := range files {
		if info, err := os.Stat(f); err == nil && os.SameFile(opened, info) {
			return s.File + " is " + f + ", one of kata's credential files; a secret may not alias kata's credential"
		}
	}
	return ""
}

// envFolds says whether environment variable names compare without case (Windows).
var envFolds = envname.CaseInsensitive

// kataAutoTokenFile is the name of the token file kata's daemon keeps in its home.
const kataAutoTokenFile = "auth-token"

// kataHome is the folder kata keeps its state in: KATA_HOME, else ~/.kata; empty when neither is known.
func kataHome() string {
	if home := os.Getenv("KATA_HOME"); home != "" {
		return home
	}
	if user, err := os.UserHomeDir(); err == nil {
		return filepath.Join(user, ".kata")
	}
	return ""
}

// kataExpand expands `~` and `~/` (only those, on every OS) as kata does: the home folder followed by the rest as
// written, `..` kept, so the path is opened the way kata opens it.
func kataExpand(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if user, err := os.UserHomeDir(); err == nil {
			return user + path[1:]
		}
	}
	return path
}

type kataFileSource struct{ key, path string }

// kataSources are the credential sources <KATA_HOME>/config.toml names: files (absolute, as kata requires),
// environment variable names (as envname.Key spells them) with the config key that names each, and the homes of the
// local [[daemon]] profiles, which kata reads like its own.
type kataSources struct {
	files []kataFileSource
	envs  map[string]string
	homes []string
}

// readKataSources reads the sources of kata's config.toml and, one level down, of the config.toml of each local
// profile home it names. See readKataConfig for what is read from each.
func readKataSources(home string) kataSources {
	out := readKataConfig(home)
	for _, profile := range out.homes {
		sub := readKataConfig(profile)
		in := " of the config.toml of daemon profile " + profile
		for _, f := range sub.files {
			out.files = append(out.files, kataFileSource{f.key + in, f.path})
		}
		for name, key := range sub.envs {
			if _, ok := out.envs[name]; !ok {
				out.envs[name] = key + in
			}
		}
	}
	return out
}

// readKataConfig reads the token_file and token_env keys of [auth], [agentsview], [mcp] and each [[daemon]] entry of
// one config.toml, and the home of each local [[daemon]] entry. Other keys and whole other tables are ignored, and so
// is a value of the wrong type. A config that is missing or cannot be parsed names no sources: kata reads credentials
// from nowhere it cannot read, and a worker that cannot see them cannot alias them (the file kata keeps by name and
// the home folder are still checked).
func readKataConfig(home string) kataSources {
	out := kataSources{envs: map[string]string{}}
	if home == "" {
		return out
	}
	var doc map[string]any
	if _, err := toml.DecodeFile(filepath.Join(home, "config.toml"), &doc); err != nil {
		return out
	}
	take := func(table map[string]any, label string) {
		if v, ok := table["token_file"].(string); ok {
			if v = strings.TrimSpace(v); v != "" {
				if v = kataExpand(v); filepath.IsAbs(v) {
					out.files = append(out.files, kataFileSource{label + ".token_file", v})
				}
			}
		}
		if v, ok := table["token_env"].(string); ok {
			if v = strings.TrimSpace(v); v != "" {
				out.envs[envname.Key(v, envFolds)] = label + ".token_env"
			}
		}
	}
	for _, name := range []string{"auth", "agentsview", "mcp"} {
		if table, ok := doc[name].(map[string]any); ok {
			take(table, "["+name+"]")
		}
	}
	for _, table := range daemonTables(doc["daemon"]) {
		take(table, "[[daemon]]")
		if local, _ := table["local"].(bool); local {
			if h, ok := table["home"].(string); ok {
				if h = profileHome(strings.TrimSpace(h)); h != "" {
					out.homes = append(out.homes, h)
				}
			}
		}
	}
	return out
}

// daemonTables are the entries of a decoded daemon array: a [[daemon]] table array decodes as []map[string]any, an
// inline `daemon = [{ ... }]` as []any.
func daemonTables(v any) []map[string]any {
	switch t := v.(type) {
	case []map[string]any:
		return t
	case []any:
		var out []map[string]any
		for _, e := range t {
			if m, ok := e.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

// profileHome is a local profile's home as kata resolves it: a leading ~/ expanded, then it must be absolute; empty
// when it is not.
func profileHome(h string) string {
	if strings.HasPrefix(h, "~/") {
		user, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		h = filepath.Join(user, h[2:])
	}
	if !filepath.IsAbs(h) {
		return ""
	}
	return filepath.Clean(h)
}

// homeRest is path without its leading ~/ (or ~\ where that is the separator); ok is false when it has neither.
func homeRest(path string) (rest string, ok bool) {
	rest, ok = strings.CutPrefix(path, "~/")
	if !ok {
		rest, ok = strings.CutPrefix(path, "~"+string(filepath.Separator))
	}
	return rest, ok
}

// expandHome resolves a leading ~/ (and ~\ where that is the separator, as Windows users write it) to the home folder.
func expandHome(path string) (string, error) {
	rest, ok := homeRest(path)
	if !ok {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, rest), nil
}

// samePath says whether a and b are one file. Two files that exist are compared by identity, so a link, a junction or
// a mount point spelling of one file matches. When either does not exist (or cannot be read), they are compared as the
// OS would open them, with links followed as far as the paths exist: a token file kata has not written yet is still
// the one its variable names.
func samePath(a, b string) bool {
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return os.SameFile(ia, ib)
	}
	return sameSpelling(opened(a), opened(b))
}

// foldsCase says whether the OS's usual file systems ignore case (macOS and Windows). Linux file systems are
// case-sensitive unless one is mounted otherwise, which cannot be told from the path, so Linux compares exactly.
var foldsCase = runtime.GOOS == "darwin" || runtime.GOOS == "windows"

// sameSpelling compares two paths of files that are not both on disk, ignoring case where the file system does.
func sameSpelling(a, b string) bool {
	if foldsCase {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// opened is path as the OS opens it, links followed as far as it exists (see insidePath for why Unix keeps `..` as
// spelled); the cleaned path when that cannot be read.
func opened(path string) string {
	if runtime.GOOS == "windows" {
		path = filepath.Clean(path)
	}
	if real, err := pathresolve.EvalSymlinksAllowMissing(path); err == nil {
		return real
	}
	return filepath.Clean(path)
}

// insidePath says whether path is dir or lies below it, by identity: it opens path the way the OS does and compares
// each existing folder on the way with dir, so links, junctions and mount points cannot hide it. A file that is not
// written yet is judged by its nearest existing folder.
//
// The error is for a path whose target cannot be known: a link loop, or `..` after a component that does not exist
// (which could still become a link). Such a path may lead into dir, and it names no file a secret could be read from.
// Any other failure to resolve (a folder it may not read, a mount that is gone) falls back to comparing spellings, as
// the secret's read then fails on its own.
func insidePath(dir, path string) (bool, error) {
	home, homeUnread := os.Stat(dir)
	if homeUnread != nil {
		// No home to compare identities with (missing, or not readable): both paths as the OS would open them.
		return within(opened(dir), opened(path)), nil //nolint:nilerr // a home that cannot be read is no error of the path's
	}
	if runtime.GOOS == "windows" {
		// Win32 removes `..` lexically before it opens a path, so cleaning first matches what it opens.
		path = filepath.Clean(path)
	}
	// On Unix the path goes in as spelled: cleaning would remove `..` before the link in front of it is followed.
	real, err := pathresolve.EvalSymlinksAllowMissing(path)
	if err != nil {
		if unresolvable(err) {
			return false, err
		}
		return within(opened(dir), filepath.Clean(path)), nil
	}
	for cur := real; ; cur = filepath.Dir(cur) {
		if info, err := os.Stat(cur); err == nil && os.SameFile(info, home) {
			return true, nil
		}
		if filepath.Dir(cur) == cur {
			return false, nil
		}
	}
}

// within says whether path is dir or below it, by spelling.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// unresolvable says whether a resolve failed because the path's target cannot be known (a link loop, or `..` after a
// missing component, as pathresolve reports them), not because a folder could not be read.
func unresolvable(err error) bool {
	if errors.Is(err, syscall.ELOOP) {
		return true
	}
	text := err.Error()
	return strings.Contains(text, "too many levels") || strings.Contains(text, "parent traversal after a missing component")
}
