package data

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/Dangerboi/tern-kata/internal/teammate"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

// AgentConfigFile is agent.toml, beside filters.toml in tern-kata's config folder. The user writes it by hand or through the Config
// Page's e, which checks it with CheckAgentConfig before writing it. The Pane writes it nowhere else.
//
//	actor = "me-agent"
//	host = "laptop"
//	name = "builder"
//	command = ["omp"]
//	forward_comments = true
//	message_from = ["dana", "dana-laptop"]
//	[projects.tern-kata]
//	actor = "..."
//	name = "..."
//	command = ["omp", "--model", "opus"]
//	worktree_dir = "/home/me/worktrees"
//	isolation = "worktree"
//	checkout = "/home/me/Code/tern-kata"
const AgentConfigFile = "agent.toml"

var DefaultAgentCommand = []string{worker.DefaultCommand}

type AgentConfig struct {
	Actor           string   `toml:"actor"`
	Name            string   `toml:"name"`
	Command         []string `toml:"command"`
	ForwardComments *bool    `toml:"forward_comments"`
	// Host is this machine's name on the Agent records it publishes (top level only); unset is the machine's host name.
	Host string `toml:"host"`
	// MessageFrom lists the actors, besides the agent's own, whose messages the agent acts on; unset and empty are none.
	MessageFrom []string `toml:"message_from"`
	// WorktreeDir is where git worktrees go, an absolute folder, with a folder per repository inside it; unset is `<primary checkout>-worktrees`
	// beside the primary checkout. A Project's own WorktreeDir holds them directly.
	WorktreeDir string `toml:"worktree_dir"`
	// Isolation is `auto` (the default) or `worktree`; see AgentSettings.GitOnly.
	Isolation Isolation               `toml:"isolation"`
	Projects  map[string]AgentProject `toml:"projects"`
}

type AgentProject struct {
	Actor           string   `toml:"actor"`
	Name            string   `toml:"name"`
	Command         []string `toml:"command"`
	Checkout        string   `toml:"checkout"`
	ForwardComments *bool    `toml:"forward_comments"`
	// MessageFrom overrides the top-level list when set, an empty list included.
	MessageFrom []string `toml:"message_from"`
	// WorktreeDir overrides the top-level folder when set.
	WorktreeDir string `toml:"worktree_dir"`
	// Isolation overrides the top-level value when set.
	Isolation Isolation `toml:"isolation"`
}

// Isolation is the value of `isolation`.
type Isolation string

// The values of `isolation`.
const (
	IsolationAuto     Isolation = "auto"
	IsolationWorktree Isolation = "worktree"
)

// gitOnly says a worktree a start makes is a git one even where ovnfs is on the PATH.
func (i Isolation) gitOnly() bool { return i == IsolationWorktree }

func checkIsolation(value Isolation) error {
	if value != IsolationAuto && value != IsolationWorktree {
		return fmt.Errorf("%q is not an isolation (%s or %s)", value, IsolationAuto, IsolationWorktree)
	}
	return nil
}

// ReadAgentConfig reads and validates path; a missing file is an empty configuration. Any other failure names the file.
func ReadAgentConfig(path string) (AgentConfig, error) {
	text, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return AgentConfig{}, nil
	}
	if err != nil {
		return AgentConfig{}, fmt.Errorf("%s: %w", path, err)
	}
	return parseAgentConfig(path, string(text))
}

// CheckAgentConfig applies to text every rule an agent start applies to the file, so an edit is written only if the next start
// accepts it. The error names the key.
func CheckAgentConfig(text string) error {
	_, err := parseAgentConfig(AgentConfigFile, text)
	return err
}

func parseAgentConfig(path, text string) (AgentConfig, error) {
	var c AgentConfig
	meta, err := toml.Decode(text, &c)
	if err != nil {
		return AgentConfig{}, fmt.Errorf("%s: %w", path, err)
	}
	if undecoded := meta.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, len(undecoded))
		for i, k := range undecoded {
			keys[i] = k.String()
		}
		return AgentConfig{}, fmt.Errorf("%s: unknown key %s", path, strings.Join(keys, ", "))
	}
	if meta.IsDefined("host") && strings.TrimSpace(c.Host) == "" {
		return AgentConfig{}, fmt.Errorf("%s: host: must not be empty", path)
	}
	if meta.IsDefined("name") {
		if err := checkTeammate(c.Name); err != nil {
			return AgentConfig{}, fmt.Errorf("%s: name: %w", path, err)
		}
	}
	if meta.IsDefined("command") {
		if err := checkAgentCommand(c.Command); err != nil {
			return AgentConfig{}, fmt.Errorf("%s: command: %w", path, err)
		}
	}
	if err := checkMessageFrom(c.MessageFrom); err != nil {
		return AgentConfig{}, fmt.Errorf("%s: message_from: %w", path, err)
	}
	if meta.IsDefined("worktree_dir") && !filepath.IsAbs(c.WorktreeDir) {
		return AgentConfig{}, fmt.Errorf("%s: worktree_dir: %q is not an absolute directory", path, c.WorktreeDir)
	}
	if meta.IsDefined("isolation") {
		if err := checkIsolation(c.Isolation); err != nil {
			return AgentConfig{}, fmt.Errorf("%s: isolation: %w", path, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.Projects)) {
		p := c.Projects[name]
		if meta.IsDefined("projects", name, "name") {
			if err := checkTeammate(p.Name); err != nil {
				return AgentConfig{}, fmt.Errorf("%s: projects.%s.name: %w", path, name, err)
			}
		}
		if meta.IsDefined("projects", name, "command") {
			if err := checkAgentCommand(p.Command); err != nil {
				return AgentConfig{}, fmt.Errorf("%s: projects.%s.command: %w", path, name, err)
			}
		}
		if meta.IsDefined("projects", name, "checkout") && !filepath.IsAbs(p.Checkout) {
			return AgentConfig{}, fmt.Errorf("%s: projects.%s.checkout: %q is not an absolute directory", path, name, p.Checkout)
		}
		if meta.IsDefined("projects", name, "worktree_dir") && !filepath.IsAbs(p.WorktreeDir) {
			return AgentConfig{}, fmt.Errorf("%s: projects.%s.worktree_dir: %q is not an absolute directory", path, name, p.WorktreeDir)
		}
		if meta.IsDefined("projects", name, "isolation") {
			if err := checkIsolation(p.Isolation); err != nil {
				return AgentConfig{}, fmt.Errorf("%s: projects.%s.isolation: %w", path, name, err)
			}
		}
		if err := checkMessageFrom(p.MessageFrom); err != nil {
			return AgentConfig{}, fmt.Errorf("%s: projects.%s.message_from: %w", path, name, err)
		}
	}
	return c, nil
}

// checkMessageFrom refuses an actor that is empty or holds a comma, which TERN_KATA_MESSAGE_FROM uses to separate them.
func checkMessageFrom(actors []string) error {
	for _, actor := range actors {
		if strings.TrimSpace(actor) == "" || strings.ContainsAny(actor, ", \t\r\n") {
			return fmt.Errorf("%q is not an actor (not empty, no commas or spaces)", actor)
		}
	}
	return nil
}

func checkTeammate(name string) error {
	if !teammate.Valid(name) {
		return fmt.Errorf("%q is not a teammate name (letters, digits, . _ -; at most 64)", name)
	}
	return nil
}

func checkAgentCommand(argv []string) error {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return errors.New("must name a program")
	}
	return nil
}

type AgentSettings struct {
	// Actor is "" when agents run as whoever kata resolves in the agent's shell.
	Actor string
	// Name is the teammate the agent's Attention requests carry: the configured name, else the command's program name, "" when that is no valid teammate.
	Name            string
	Command         []string
	Checkout        string
	ForwardComments bool
	MessageFrom     []string
	// WorktreeDir is "" for the default folder beside the primary checkout. WorktreeDirShared says it is the top-level folder, which
	// every Project shares, rather than one a Project names for itself: its worktrees go in a folder per repository inside it.
	WorktreeDir       string
	WorktreeDirShared bool
	// GitOnly is `isolation = "worktree"`: a new Issue worktree is a git one even where ovnfs is on the PATH.
	GitOnly bool
}

// placement is where git worktrees go for these settings.
func (s AgentSettings) placement() worktree.Placement {
	return worktree.Placement{WorktreeDir: s.WorktreeDir, WorktreeDirShared: s.WorktreeDirShared}
}

func (c AgentConfig) For(project string) AgentSettings {
	s := AgentSettings{Actor: c.Actor, Name: c.Name, Command: c.Command, ForwardComments: c.ForwardComments != nil && *c.ForwardComments, MessageFrom: c.MessageFrom, WorktreeDir: c.WorktreeDir, WorktreeDirShared: c.WorktreeDir != "", GitOnly: c.Isolation.gitOnly()}
	if p, ok := c.Projects[project]; ok {
		if p.Actor != "" {
			s.Actor = p.Actor
		}
		if p.Name != "" {
			s.Name = p.Name
		}
		if len(p.Command) > 0 {
			s.Command = p.Command
		}
		s.Checkout = p.Checkout
		if p.WorktreeDir != "" {
			s.WorktreeDir, s.WorktreeDirShared = p.WorktreeDir, false
		}
		if p.Isolation != "" {
			s.GitOnly = p.Isolation.gitOnly()
		}
		if p.ForwardComments != nil {
			s.ForwardComments = *p.ForwardComments
		}
		if p.MessageFrom != nil {
			s.MessageFrom = p.MessageFrom
		}
	}
	if len(s.Command) == 0 {
		s.Command = DefaultAgentCommand
	}
	if s.Name == "" {
		program := filepath.Base(s.Command[0])
		if name := strings.TrimSuffix(program, filepath.Ext(program)); teammate.Valid(name) {
			s.Name = name
		}
	}
	return s
}

// ErrNoAgentDir says that nothing names a folder for the Project.
var ErrNoAgentDir = errors.New("no checkout is known")

// AgentDir is the directory an agent starts in, first match winning: the Binding's workspace (binding, non-empty only when the
// Issue's Project is the Binding), agent.toml's checkout for the Project (settings), the first checkout worker.toml lists for
// the Project at workerConfigPath. None is ErrNoAgentDir. A worker.toml that is missing or does not load has no checkouts.
func AgentDir(binding, project string, settings AgentSettings, workerConfigPath string) (string, error) {
	if binding != "" {
		return binding, nil
	}
	if settings.Checkout != "" {
		return settings.Checkout, nil
	}
	if cfg, err := worker.LoadConfig(workerConfigPath); err == nil {
		for _, p := range cfg.Projects {
			if p.Name == project && len(p.Checkouts) > 0 {
				return cfg.Checkouts[p.Checkouts[0]], nil
			}
		}
	}
	return "", fmt.Errorf("%w for Project %q; add [projects.%s] checkout to %s", ErrNoAgentDir, project, project, AgentConfigFile)
}
