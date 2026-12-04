// Package hc isolates the herdr-core CLI (`hc`): the worker runs a prompt attempt as a terminal in an hc session and
// reads the terminal's state through this package, never through hc's text output.
package hc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrNotFound is hc's exit code 3: the terminal does not exist (any more).
var ErrNotFound = errors.New("terminal not found")

// ErrLive is hc refusing to remove a terminal that is still running.
var ErrLive = errors.New("terminal still live")

// ErrNotSent is hc send refusing the text: the status was not the one asked for, the program is blocked, or the
// terminal is gone or finished. Nothing was typed.
var ErrNotSent = errors.New("terminal did not accept send")

// CallTimeout bounds every hc call except send.
const CallTimeout = 10 * time.Second

// The variables the worker sets in an agent terminal's environment: the result file's absolute path, the run, the step
// (empty for a prompt job), the attempt number and the launch nonce. `worker report` reads them.
const (
	EnvResult  = "TERN_KATA_RESULT"
	EnvRun     = "TERN_KATA_RUN"
	EnvStep    = "TERN_KATA_STEP"
	EnvAttempt = "TERN_KATA_ATTEMPT"
	EnvNonce   = "TERN_KATA_NONCE"
)

// IsTerminalEnv reports whether name is one hc sets for the terminal it starts: TERM, COLORTERM, TERM_PROGRAM,
// TERM_PROGRAM_VERSION, PWD, OSC7577_TOKEN and every HC_* name.
func IsTerminalEnv(name string) bool {
	switch name {
	case "TERM", "COLORTERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "PWD", "OSC7577_TOKEN":
		return true
	}
	return strings.HasPrefix(name, "HC_")
}

// sendTimeout bounds hc send, which waits up to a minute for a person's unfinished draft.
const sendTimeout = 75 * time.Second

// Launched is what `hc run` answers: the new terminal's address.
type Launched struct{ Address string }

// The words hc uses for a terminal's State, how a finished one ended (Reason), and an agent's Status.
const (
	StateLive     = "live"
	StateFinished = "finished"

	ReasonExited = "exited"
	ReasonKilled = "killed"
	ReasonSignal = "signal"

	StatusWorking = "working"
	StatusIdle    = "idle"
	StatusDone    = "done"
	StatusError   = "error"
)

// Terminal is one terminal as `hc get --json` describes it. State is StateLive or StateFinished; Reason, for a finished
// one, is ReasonExited, ReasonKilled or ReasonSignal. Status is the agent status hc detects (a Status constant, or "blocked"
// or empty, which have none).
type Terminal struct {
	Address   string            `json:"address"`
	Name      string            `json:"name"`
	State     string            `json:"state"`
	Reason    string            `json:"reason"`
	Status    string            `json:"-"`
	Turn      uint64            `json:"turn"`
	Reported  bool              `json:"reported"`
	CreatedMs int64             `json:"created_ms"`
	PID       uint32            `json:"pid"`
	Argv      []string          `json:"argv"`
	Labels    map[string]string `json:"labels"`
	// ForegroundPID is the process in the foreground of the terminal, from the nested "foreground" object; zero when
	// hc reports none.
	ForegroundPID uint32 `json:"-"`
}

// RunSpec is a terminal to start: its name, working folder, labels and argv.
type RunSpec struct {
	Name, Cwd string
	Labels    map[string]string
	Argv      []string
}

// ServerInfo is `hc server status --json`.
type ServerInfo struct {
	CoreID, Version string
	UptimeMs        int64
}

// Client is the part of hc the worker uses. Addresses are the ones Run and List return.
type Client interface {
	Run(ctx context.Context, s RunSpec) (Launched, error)
	Get(ctx context.Context, address string) (Terminal, error)
	// List returns the addresses of the live terminals (all: finished ones too) carrying every label given.
	List(ctx context.Context, all bool, labels map[string]string) ([]string, error)
	// Read returns the last lines of the terminal's screen and whether it is the whole scrollback.
	Read(ctx context.Context, address string, lines int) (text string, complete bool, err error)
	Interrupt(ctx context.Context, address string) error
	Kill(ctx context.Context, address string) error
	Remove(ctx context.Context, address string) error
	// Send types text and Enter into a live terminal and returns the turn that send started. ifStatus is "idle"
	// (only if hc sees the terminal idle) or "done" (no status guard; the caller has checked it). Any other value,
	// and a terminal that is blocked, gone, finished or in another status, returns ErrNotSent with nothing typed.
	Send(ctx context.Context, address, text, ifStatus string) (turn uint64, err error)
	// Info fails when the server answers without a core id.
	Info(ctx context.Context) (ServerInfo, error)
}

type cli struct{ bin, session string }

// New returns a Client that runs bin against the hc session, with HC_SESSION set and HC_SOCKET dropped from the
// environment so a worker started inside a terminal still talks to the session it was given.
func New(bin, session string) Client { return &cli{bin, session} }

func (c *cli) call(ctx context.Context, args ...string) ([]byte, error) {
	limit := CallTimeout
	if args[0] == "send" {
		limit = sendTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.bin, args...)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "HC_SOCKET=") && !strings.HasPrefix(e, "HC_SESSION=") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "HC_SESSION="+c.session)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	var body struct{ Error struct{ Kind string } }
	if args[0] == "send" && json.Unmarshal(stderr.Bytes(), &body) == nil &&
		slices.Contains([]string{"status_mismatch", "blocked", "not_found", "finished"}, body.Error.Kind) {
		return nil, ErrNotSent
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 3 {
		return nil, ErrNotFound
	}
	body.Error.Kind = ""
	if json.Unmarshal(stderr.Bytes(), &body) == nil && body.Error.Kind == "live" {
		return nil, ErrLive
	}
	return nil, fmt.Errorf("hc %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
}

func labelsArgs(labels map[string]string) []string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var args []string
	for _, k := range keys {
		args = append(args, "--label", k+"="+labels[k])
	}
	return args
}

func (c *cli) Run(ctx context.Context, s RunSpec) (Launched, error) {
	args := []string{"run", "--json", "--bg", "--no-parent", "--no-notify", "--name", s.Name, "--cwd", s.Cwd}
	args = append(args, labelsArgs(s.Labels)...)
	args = append(args, "--")
	args = append(args, s.Argv...)
	b, err := c.call(ctx, args...)
	if err != nil {
		return Launched{}, err
	}
	var v Launched
	err = json.Unmarshal(b, &v)
	return v, err
}

func (c *cli) Send(ctx context.Context, address, text, ifStatus string) (uint64, error) {
	args := []string{"send", "--json"}
	switch ifStatus {
	case StatusIdle:
		args = append(args, "--if", StatusIdle)
	case StatusDone:
	default:
		return 0, ErrNotSent
	}
	b, err := c.call(ctx, append(args, address, text)...)
	if err != nil {
		return 0, err
	}
	var v struct{ Turn uint64 }
	err = json.Unmarshal(b, &v)
	return v.Turn, err
}

func (c *cli) Get(ctx context.Context, address string) (Terminal, error) {
	b, err := c.call(ctx, "get", "--json", address)
	if err != nil {
		return Terminal{}, err
	}
	var wire struct {
		Terminal
		Status     *struct{ State string } `json:"status"`
		Foreground *struct{ PID uint32 }   `json:"foreground"`
	}
	if err = json.Unmarshal(b, &wire); err != nil {
		return Terminal{}, err
	}
	if wire.Status != nil {
		wire.Terminal.Status = wire.Status.State
	}
	if wire.Foreground != nil {
		wire.Terminal.ForegroundPID = wire.Foreground.PID
	}
	return wire.Terminal, nil
}

func (c *cli) List(ctx context.Context, all bool, labels map[string]string) ([]string, error) {
	args := []string{"ls", "--json"}
	if all {
		args = append(args, "--all")
	}
	args = append(args, labelsArgs(labels)...)
	b, err := c.call(ctx, args...)
	if err != nil {
		return nil, err
	}
	var records struct{ Terminals []struct{ Address string } }
	if err = json.Unmarshal(b, &records); err != nil {
		return nil, err
	}
	addresses := make([]string, 0, len(records.Terminals))
	for _, r := range records.Terminals {
		addresses = append(addresses, r.Address)
	}
	return addresses, nil
}

func (c *cli) Read(ctx context.Context, address string, lines int) (string, bool, error) {
	b, err := c.call(ctx, "read", "--json", "--lines", strconv.Itoa(lines), address)
	if err != nil {
		return "", false, err
	}
	var v struct {
		Text     string
		Complete bool
	}
	err = json.Unmarshal(b, &v)
	return v.Text, v.Complete, err
}

func (c *cli) Interrupt(ctx context.Context, address string) error {
	_, err := c.call(ctx, "interrupt", "--json", "--timeout", "5", address)
	return err
}

func (c *cli) Kill(ctx context.Context, address string) error {
	_, err := c.call(ctx, "kill", "--json", address)
	return err
}

func (c *cli) Remove(ctx context.Context, address string) error {
	_, err := c.call(ctx, "rm", "--json", address)
	return err
}

func (c *cli) Info(ctx context.Context) (ServerInfo, error) {
	b, err := c.call(ctx, "server", "status", "--json")
	if err != nil {
		return ServerInfo{}, err
	}
	var v struct {
		Core     struct{ ID string }
		Version  string
		UptimeMs int64 `json:"uptime_ms"`
	}
	err = json.Unmarshal(b, &v)
	if err == nil && v.Core.ID == "" {
		err = errors.New("hc status has no core id")
	}
	return ServerInfo{CoreID: v.Core.ID, Version: v.Version, UptimeMs: v.UptimeMs}, err
}
