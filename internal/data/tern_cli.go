package data

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"go.kenn.io/kit/consolewindow"
)

// ternTimeout bounds a tern command that has no timeout of its own.
const ternTimeout = 30 * time.Second

// RunTern runs the tern on the PATH and returns its stdout (programCommand with no Gateway).
func RunTern(ctx context.Context, timeout time.Duration, args []string) ([]byte, error) {
	return programCommand(ctx, "tern", execTern, timeout, args)
}

func (g *Gateway) ternOutput(ctx context.Context, timeout time.Duration, args []string) ([]byte, error) {
	return programCommand(ctx, "tern", g.runTern, timeout, args)
}

// programCommand runs one command of the program name with run and returns its stdout. A failure carries what the command printed,
// stderr first: the program's own words say why. timeout bounds the command when it is above zero, and name is the program in the
// deadline's error.
func programCommand(ctx context.Context, name string, run func(context.Context, []string) ([]byte, error), timeout time.Duration, args []string) ([]byte, error) {
	caller := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	out, err := run(ctx, args)
	if err == nil {
		return out, nil
	}
	if timeout > 0 && caller.Err() == nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return out, fmt.Errorf("the %s command did not answer within %s: %w", name, timeout, context.DeadlineExceeded)
	}
	text := string(bytes.TrimSpace(out))
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		if stderr := string(bytes.TrimSpace(exit.Stderr)); stderr != "" {
			text = stderr
		}
	}
	if text != "" {
		err = fmt.Errorf("%w: %s", err, text)
	}
	return out, err
}

// execTern runs the tern on the PATH with the Pane's environment, which carries the window it answers to; with none there (a
// process Tern's daemon started has the PATH of whatever started the daemon), the one TERN_EXE names. A failed exit leaves what
// tern wrote to stderr in the *exec.ExitError.
func execTern(ctx context.Context, args []string) ([]byte, error) {
	program := "tern"
	if _, err := exec.LookPath(program); err != nil {
		program = cmp.Or(os.Getenv("TERN_EXE"), program)
	}
	cmd := exec.CommandContext(ctx, program, args...)
	consolewindow.Hide(cmd)
	cmd.Env = ternEnv(args, os.Environ())
	return cmd.Output()
}

// ternEnv is the environment `tern args` runs with. `tern open` goes to the window that shows the block it runs in, whatever
// --window says, so one that names another window must not know the Pane's block.
func ternEnv(args, env []string) []string {
	if len(args) == 0 || args[0] != "open" || !slices.Contains(args, "--window") {
		return env
	}
	return slices.DeleteFunc(slices.Clone(env), func(v string) bool { return strings.HasPrefix(v, "TERN_PANE=") })
}

// ternSession is a session's blocks in its tabs, and those it has parked.
type ternSession struct {
	name   string
	blocks []string
	parked []string
}

// ternExit is a block's "exited" in `tern ls --json`: null while its program runs, its status once it ended but the block stayed
// open (a non-clean exit).
type ternExit struct{ raw json.RawMessage }

func (e ternExit) is() bool { return len(e.raw) > 0 && string(e.raw) != "null" }

func (e *ternExit) UnmarshalJSON(b []byte) error { e.raw = slices.Clone(b); return nil }

// ternListing is what one window's `tern ls --json` shows: its sessions' blocks, and the ids of its parked blocks, which no
// tab holds but whose programs run on. Tern 1.0.2 and later list them under their session, older versions under the top-level
// detached; on either, a parked block is as alive as one in a tab.
type ternListing struct {
	sessions []ternSession
	parked   []string
	// exited are the listed blocks whose program ended while the block stayed open.
	exited []string
	// asleep are the listed blocks put to sleep (hibernated): no program of theirs runs.
	asleep []string
	// typed are the tab blocks with no command of their own: a shell, which an agent's line is typed into.
	typed []string
}

func (l ternListing) holds(block string) bool {
	return slices.Contains(l.parked, block) || slices.ContainsFunc(l.sessions, func(s ternSession) bool { return slices.Contains(s.blocks, block) })
}

// ternWindowLs reads `tern ls --json` for the window with key window (at most one; the first window's is ""), or with none given for
// the window the Pane is in. Tern shows one window's sessions to each ask, and a block moved to another window is not in this
// window's. Block ids are kept as written, for they carry a host tag and can pass 2^53.
func (g *Gateway) ternWindowLs(ctx context.Context, window ...string) (ternListing, error) {
	args := []string{"ls", "--json"}
	if len(window) > 0 {
		args = []string{"ls", "--window", window[0], "--json"}
	}
	out, err := g.ternOutput(ctx, ternTimeout, args)
	if err != nil {
		return ternListing{}, err
	}
	type block struct {
		ID         json.Number `json:"id"`
		Exited     ternExit    `json:"exited"`
		Hibernated bool        `json:"hibernated"`
		// Command is null for a shell block.
		Command json.RawMessage `json:"command"`
	}
	var ls struct {
		Sessions []struct {
			Name string `json:"name"`
			Tabs []struct {
				Blocks []block `json:"blocks"`
			} `json:"tabs"`
			Parked []block `json:"parked"`
		} `json:"sessions"`
		Detached []block `json:"detached"`
	}
	if err := json.Unmarshal(out, &ls); err != nil {
		return ternListing{}, fmt.Errorf("tern ls --json: %w", err)
	}
	listing := ternListing{sessions: make([]ternSession, 0, len(ls.Sessions))}
	park := func(blocks []block) {
		for _, b := range blocks {
			listing.parked = append(listing.parked, b.ID.String())
			if b.Hibernated {
				listing.asleep = append(listing.asleep, b.ID.String())
			}
			if b.Exited.is() {
				listing.exited = append(listing.exited, b.ID.String())
			}
		}
	}
	for _, s := range ls.Sessions {
		session := ternSession{name: s.Name}
		for _, t := range s.Tabs {
			for _, b := range t.Blocks {
				session.blocks = append(session.blocks, b.ID.String())
				if string(b.Command) == "null" {
					listing.typed = append(listing.typed, b.ID.String())
				}
				if b.Hibernated {
					listing.asleep = append(listing.asleep, b.ID.String())
				}
				if b.Exited.is() {
					listing.exited = append(listing.exited, b.ID.String())
				}
			}
		}
		for _, b := range s.Parked {
			session.parked = append(session.parked, b.ID.String())
		}
		listing.sessions = append(listing.sessions, session)
		park(s.Parked)
	}
	park(ls.Detached)
	return listing, nil
}

// ternWindowKeys is the key of every window Tern shows, from `tern inspect --json`: a client of kind "window", or "remote" (a
// window on another machine attached to this host, with a key of its own). Command-line clients are no window, but the one that
// asks is listed with the key of the Pane's own window. So when every client has the first window's key, that window is the Pane's
// and the only one: the answer is nil. Else the Pane's own window is among the keys. A key that `tern ls --window` refuses fails
// the whole answer (windowListings), so nothing is pruned on a guess; so does a failed or unreadable `tern inspect`, for then it is
// unknown whether other windows exist. An inspect that parses but lists no clients gives nil, and nothing is known of other windows.
func (g *Gateway) ternWindowKeys(ctx context.Context) ([]string, error) {
	out, err := g.ternOutput(ctx, ternTimeout, []string{"inspect", "--json"})
	if err != nil {
		return nil, fmt.Errorf("tern inspect: %w", err)
	}
	var inspected struct {
		Clients []struct {
			Window string `json:"window"`
			Kind   string `json:"kind"`
		} `json:"clients"`
	}
	if err := json.Unmarshal(out, &inspected); err != nil {
		return nil, fmt.Errorf("tern inspect: %w", err)
	}
	var keys []string
	onlyFirst := true
	for _, c := range inspected.Clients {
		onlyFirst = onlyFirst && c.Window == ""
		if (c.Kind == "window" || c.Kind == "remote") && !slices.Contains(keys, c.Window) {
			keys = append(keys, c.Window)
		}
	}
	if onlyFirst {
		return nil, nil
	}
	return keys, nil
}

// windowListing is one window's ls. own marks the one Tern gives a command that names no window: the Pane's.
type windowListing struct {
	window string
	own    bool
	ternListing
}

// windowListings lists the Pane's own window first, then every open window by key, the Pane's own among them. A window that cannot be listed fails the
// whole answer: a block missing from it would look closed.
func (g *Gateway) windowListings(ctx context.Context) ([]windowListing, error) {
	own, err := g.ternWindowLs(ctx)
	if err != nil {
		return nil, err
	}
	others, err := g.otherWindowListings(ctx)
	if err != nil {
		return nil, err
	}
	return append([]windowListing{{own: true, ternListing: own}}, others...), nil
}

// otherWindowListings is windowListings without the first entry, for a caller that has read the Pane's own window.
func (g *Gateway) otherWindowListings(ctx context.Context) ([]windowListing, error) {
	keys, err := g.ternWindowKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("could not tell which Tern windows exist: %w", err)
	}
	all := make([]windowListing, 0, len(keys))
	for _, key := range keys {
		listing, err := g.ternWindowLs(ctx, key)
		if err != nil {
			return nil, fmt.Errorf("window %q: %w", key, err)
		}
		all = append(all, windowListing{window: key, ternListing: listing})
	}
	return all, nil
}

// windowOf is the listing of the window that holds block, and false when no window does or the windows cannot be listed. The
// Pane's own window comes first in the listings, so a block it holds is taken for its own.
func (g *Gateway) windowOf(ctx context.Context, block string) (windowListing, bool) {
	listings, err := g.windowListings(ctx)
	if err != nil {
		return windowListing{}, false
	}
	i := slices.IndexFunc(listings, func(l windowListing) bool { return l.holds(block) })
	if i < 0 {
		return windowListing{}, false
	}
	return listings[i], true
}

// otherWindowOf is windowOf as the key of a window other than the Pane's, and false when the Pane's own window holds the block.
func (g *Gateway) otherWindowOf(ctx context.Context, block string) (string, bool) {
	held, ok := g.windowOf(ctx, block)
	if !ok || held.own {
		return "", false
	}
	return held.window, true
}

// ternOnBlock runs a command that names block. Tern looks for the block in the Pane's window only, so when that fails and
// another window holds the block, the command runs again naming that window. When no other window holds it the first error stands.
func (g *Gateway) ternOnBlock(ctx context.Context, block string, args []string) ([]byte, error) {
	out, err := g.ternOutput(ctx, ternTimeout, args)
	if err == nil {
		return out, nil
	}
	if window, ok := g.otherWindowOf(ctx, block); ok {
		return g.ternOutput(ctx, ternTimeout, append(slices.Clone(args), "--window", window))
	}
	return out, err
}

// ParseTernBlock is the block id in what `tern split|new tab --json` printed: {"session": 1, "tab": 2, "block": 3}. Ids carry a
// host tag and can pass 2^53, so the digits are kept as written.
func ParseTernBlock(out []byte) (string, error) {
	start := bytes.IndexByte(out, '{')
	if start < 0 {
		return "", fmt.Errorf("tern printed no JSON: %q", strings.TrimSpace(string(out)))
	}
	var found struct {
		Block json.Number `json:"block"`
	}
	if err := json.NewDecoder(bytes.NewReader(out[start:])).Decode(&found); err != nil {
		return "", fmt.Errorf("tern's JSON: %w", err)
	}
	if found.Block == "" {
		return "", errors.New("tern's JSON names no block")
	}
	return found.Block.String(), nil
}

const liveBlocksMaxAge = 10 * time.Second

const liveBlocksTimeout = 30 * time.Second

// liveBlocksCache guards live, the blocks the last `tern ls --json` listed, at, when it was asked, and flight, the ask now running.
type liveBlocksCache struct {
	mu     sync.Mutex
	live   map[string]bool
	exited map[string]bool
	at     time.Time
	flight *lsFlight
}

// blockListing is every block Tern lists, and those among them whose program exited.
type blockListing struct {
	live   map[string]bool
	exited map[string]bool
}

type lsFlight struct {
	done   chan struct{}
	begun  time.Time
	listed blockListing
	err    error
}

// liveBlocks is the set of blocks `tern ls --json` lists in every open window (askBlocks). It is cached for liveBlocksMaxAge, read by g.now; fresh asks tern
// again and replaces the cache. cached says the answer may be older than the call: it came from the cache, or from a `tern ls`
// another caller started before this one asked. Callers that need an answer while one `tern ls` runs share it, each waiting
// only until its own ctx ends; a fresh caller never joins a run that began before it asked.
func (g *Gateway) liveBlocks(ctx context.Context, fresh bool) (live map[string]bool, cached bool, err error) {
	listed, cached, err := g.blockListing(ctx, fresh)
	return listed.live, cached, err
}

// blockListing is liveBlocks with the blocks that exited but stayed open.
func (g *Gateway) blockListing(ctx context.Context, fresh bool) (listed blockListing, cached bool, err error) {
	c := &g.liveCache
	c.mu.Lock()
	if !fresh && c.live != nil && g.now().Sub(c.at) < liveBlocksMaxAge {
		listed = blockListing{live: c.live, exited: c.exited}
		c.mu.Unlock()
		return listed, true, nil
	}
	f := c.flight
	joined := f != nil && !fresh
	if !joined {
		f = &lsFlight{done: make(chan struct{}), begun: g.now()}
		c.flight = f
		go g.runLiveBlocks(context.WithoutCancel(ctx), f)
	}
	c.mu.Unlock()
	select {
	case <-f.done:
		return f.listed, joined, f.err
	case <-ctx.Done():
		return blockListing{}, false, ctx.Err()
	}
}

// runLiveBlocks asks tern for the blocks, caches a good answer, stamped with when the run began, unless a later run's answer
// is cached already, and wakes the callers waiting on f.
func (g *Gateway) runLiveBlocks(ctx context.Context, f *lsFlight) {
	ctx, cancel := context.WithTimeout(ctx, liveBlocksTimeout)
	defer cancel()
	f.listed, f.err = g.askBlocks(ctx)
	c := &g.liveCache
	c.mu.Lock()
	if f.err == nil && !f.begun.Before(c.at) {
		c.live, c.exited, c.at = f.listed.live, f.listed.exited, f.begun
	}
	if c.flight == f {
		c.flight = nil
	}
	c.mu.Unlock()
	close(f.done)
}

// askBlocks is every block Tern holds in any open window: in a session, or parked. A block that exited but still shows
// (kept open) counts as live, as it did in `tern ls`, for its entry and badge are the agent's record until the block closes;
// exited names those blocks.
func (g *Gateway) askBlocks(ctx context.Context) (blockListing, error) {
	listings, err := g.windowListings(ctx)
	if err != nil {
		return blockListing{}, err
	}
	live := map[string]bool{}
	exited := map[string]bool{}
	for _, l := range listings {
		for _, b := range l.exited {
			exited[b] = true
		}
		for _, b := range l.parked {
			live[b] = true
		}
		for _, s := range l.sessions {
			for _, b := range s.blocks {
				live[b] = true
			}
		}
	}
	return blockListing{live: live, exited: exited}, nil
}
