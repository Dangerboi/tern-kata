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

// callTimeout bounds every hc call.
const callTimeout = 10 * time.Second

// Launched is what `hc run` answers: the new terminal's address, name and state.
type Launched struct{ Address, Name, State string }

// Terminal is one terminal as `hc get --json` describes it. State is "live" or "finished"; Reason says how a finished
// one ended ("exited", "killed", "signal"). Status and App come from the agent status hc detects ("working", "idle",
// "done", "blocked", "error", or empty).
type Terminal struct {
	Address   string            `json:"address"`
	Name      string            `json:"name"`
	State     string            `json:"state"`
	Reason    string            `json:"reason"`
	Status    string            `json:"-"`
	App       string            `json:"-"`
	Turn      uint64            `json:"turn"`
	Reported  bool              `json:"reported"`
	CreatedMs int64             `json:"created_ms"`
	PID       uint32            `json:"pid"`
	Argv      []string          `json:"argv"`
	Labels    map[string]string `json:"labels"`
	ExitCode  *int              `json:"exit_code"`
	Signal    *int              `json:"signal"`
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
	PID             int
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
	// Info fails when the server answers without a core id.
	Info(ctx context.Context) (ServerInfo, error)
}

type cli struct{ bin, session string }

// New returns a Client that runs bin against the hc session, with HC_SESSION set and HC_SOCKET dropped from the
// environment so a worker started inside a terminal still talks to the session it was given.
func New(bin, session string) Client { return &cli{bin, session} }

func (c *cli) call(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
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
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 3 {
		return nil, ErrNotFound
	}
	var body struct{ Error struct{ Kind string } }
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

func (c *cli) Get(ctx context.Context, address string) (Terminal, error) {
	b, err := c.call(ctx, "get", "--json", address)
	if err != nil {
		return Terminal{}, err
	}
	var wire struct {
		Terminal
		Status *struct{ State, App string } `json:"status"`
	}
	if err = json.Unmarshal(b, &wire); err != nil {
		return Terminal{}, err
	}
	if wire.Status != nil {
		wire.Terminal.Status = wire.Status.State
		wire.Terminal.App = wire.Status.App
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
	_, err := c.call(ctx, "interrupt", "--json", address)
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
		PID      int
		UptimeMs int64 `json:"uptime_ms"`
	}
	err = json.Unmarshal(b, &v)
	if err == nil && v.Core.ID == "" {
		err = errors.New("hc status has no core id")
	}
	return ServerInfo{CoreID: v.Core.ID, Version: v.Version, PID: v.PID, UptimeMs: v.UptimeMs}, err
}
