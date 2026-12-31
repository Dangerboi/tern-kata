package data

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
	"go.kenn.io/kata/pkg/client"
	"go.kenn.io/kit/pathresolve"

	ternkata "github.com/Dangerboi/tern-kata"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

// Gateway is the one way commands reach the kata daemon: every Cmd goes in and
// exactly one result Msg comes out, except Subscribe, whose stream sends many.
// It locates the daemon once per workspace and reuses the client, and locates
// again when the daemon cannot be reached.
type Gateway struct {
	locate Locator
	// defaultLocate is the locator the Gateway was made with, which a daemon switch does not replace. kata's discovery, which it is
	// in production, picks KATA_SERVER, a pin or active_daemon before the default local daemon the Config Page's Docbank row
	// describes, so a caller uses it for that daemon only after checking none of those is set (defaultDaemonSelected).
	defaultLocate Locator
	// host is this machine's host name, which the Attachment migration compares old pointers against; empty when unreadable.
	host string
	// workspace is the Pane's folder, which the calls that name no workspace resolve from; empty is the process's working
	// directory. tern-kata serve runs Panes of several folders in one process, so it cannot rely on the working directory.
	workspace string
	deadline  time.Duration
	// gh replaces the `gh` command line in tests; nil runs it (crunch_gh.go).
	gh func(ctx context.Context, dir string, args ...string) ([]byte, error)
	// prSeen is what GitHub last said about the pull requests of Crunch work (crunch_pr.go).
	prSeen crunchPRSeen

	mu      sync.Mutex
	clients map[string]*Client
	// connecting holds, per workspace, a channel closed when the dial in flight for it ends.
	connecting map[string]chan struct{}
	closed     bool
	current    string
	// epoch counts daemon switches, so a connect that raced one is dropped rather than cached against the new daemon.
	epoch uint64
	// connection is the model's number for the daemon connection installed last (0 until a switch): a write that carries a
	// connection and was asked on another one is not sent.
	connection int
	// switches counts the kata runs Close waits for (Docbank switches, daemon restarts); Add happens under mu while closed is false,
	// so Close's Wait never races it.
	switches sync.WaitGroup

	streamMu         sync.Mutex
	streamCancel     context.CancelFunc
	streamGeneration int64

	wakeMu         sync.Mutex
	wakeCancel     context.CancelFunc
	wakeGeneration int64
	now            func() time.Time
	wakePoll       time.Duration

	// callBudget bounds one one-shot daemon call, counted from when it is sent.
	callBudget time.Duration

	workerDirs func() (worker.Dirs, error)
	runTern    func(context.Context, []string) ([]byte, error)
	// dirDevice reads the device of a folder (see held); tests replace it.
	dirDevice func(string) (uint64, bool)
	// runOvnfs runs ovnfs with the arguments it is given; it fails with exec.ErrNotFound when ovnfs is not on the PATH. Callers go
	// through ovnfsOutput, which adds `--json` and a deadline.
	runOvnfs func(context.Context, []string) ([]byte, error)
	// ovnfsOnPath says ovnfs is on the Pane's PATH, which decides the backend of a new Issue worktree.
	ovnfsOnPath func() bool
	// worktrees makes and finds the Issue worktrees of the agents that start in one.
	worktrees worktree.Backend

	// versions is the version check's memory: the Pane's binary as it started, and the versions read from the files as they are.
	versions versionWatch
	// changelog is CHANGELOG.md as this binary carries it, which a new version's first Pane shows the news of.
	changelog string

	liveCache liveBlocksCache

	openFile func(path string) error
	cacheDir func() (string, error)
	// downloadsDir is where "Save to Downloads" puts a copy.
	downloadsDir func() (string, error)
}

func NewGateway(locate Locator) *Gateway {
	g := &Gateway{locate: locate, defaultLocate: locate, deadline: connectDeadline, callBudget: callBudget, clients: map[string]*Client{}, connecting: map[string]chan struct{}{}, now: time.Now, wakePoll: time.Minute, workerDirs: worker.DefaultDirs, runTern: execTern, dirDevice: dirDevice, runOvnfs: execOvnfs, ovnfsOnPath: ovnfsOnPath,
		openFile: openFile, cacheDir: attachmentCacheDir, downloadsDir: downloadsDir, changelog: ternkata.Changelog}
	git := worktree.NewGit()
	g.worktrees = worktree.Auto{Git: git, Ovnfs: worktree.NewOvnfs(git, g.ovnfsOutput), OnPath: func() bool { return g.ovnfsOnPath() }}
	return g
}

// HostName is this machine's host name, or empty when the OS can't say; the program reads it once and hands it to the model and the Gateway.
func HostName() string {
	host, _ := os.Hostname()
	return host
}

func (g *Gateway) WithHost(host string) *Gateway {
	g.host = host
	return g
}

// WithWorkspace sets the folder the Gateway's calls that name no workspace resolve from.
func (g *Gateway) WithWorkspace(dir string) *Gateway {
	g.workspace = dir
	return g
}

// Close stops the streams and drops the clients, then waits for a Docbank switch in flight to finish, restore included.
func (g *Gateway) Close() {
	g.streamMu.Lock()
	if g.streamCancel != nil {
		g.streamCancel()
	}
	g.streamMu.Unlock()
	g.wakeMu.Lock()
	if g.wakeCancel != nil {
		g.wakeCancel()
	}
	g.wakeMu.Unlock()
	g.mu.Lock()
	g.closed = true
	clear(g.clients)
	g.mu.Unlock()
	g.switches.Wait()
}

// Run executes cmd and sends each result to messages until ctx ends.
// A Subscribe replaces the running stream; one older than the running one is ignored.
func (g *Gateway) Run(ctx context.Context, cmd model.Cmd, messages chan<- model.Msg) {
	d := declarationFor(cmd)
	if d.kind == longLived {
		d.stream(g, ctx, cmd, messages)
		return
	}
	result := d.handle(g, ctx, cmd)
	for _, step := range d.after {
		result = step.run(g, ctx, cmd, result)
	}
	// A receiver that is ready gets the result even once ctx has ended: a subcommand waits on a buffered channel for the one
	// answer, and a random pick of ctx.Done() there would leave it waiting for good.
	select {
	case messages <- result:
		return
	default:
	}
	select {
	case messages <- result:
	case <-ctx.Done():
	}
}

// callAs is g.call for a client call that returns its own result type. A failed call has no result to show, so it returns
// the zero result and the error.
func callAs[R model.Msg](g *Gateway, ctx context.Context, workspace string, fn func(context.Context, *Client) (R, error)) (R, error) {
	return callAsWithin(g, ctx, workspace, g.callBudget, fn)
}

// callAsWithin is callAs with its own budget for the call; zero leaves it to ctx alone.
func callAsWithin[R model.Msg](g *Gateway, ctx context.Context, workspace string, budget time.Duration, fn func(context.Context, *Client) (R, error)) (R, error) {
	msg, err := g.callWithin(ctx, workspace, budget, func(ctx context.Context, c *Client) (model.Msg, error) {
		result, err := fn(ctx, c)
		if err != nil {
			return nil, err
		}
		return result, nil
	})
	result, _ := msg.(R)
	return result, err
}

// callBudget is how long one one-shot daemon call may take once connected, when the daemon accepts the request and never
// answers. It is the repo's other one-shot daemon budget (workerAskTimeout, liveBlocksTimeout), above the 15 s the federation
// calls hold themselves to. A timeout leaves a write's outcome unknown, which ambiguousWrite already reports.
const callBudget = 30 * time.Second

// call runs fn against the daemon for workspace within the one-shot budget. When the daemon cannot be
// reached it locates the daemon again and tries once more before giving up.
func (g *Gateway) call(ctx context.Context, workspace string, fn func(context.Context, *Client) (model.Msg, error)) (model.Msg, error) {
	return g.callWithin(ctx, workspace, g.callBudget, fn)
}

// callWithin is call with its own budget for fn; zero (a stream, a transfer of a large file) leaves it to ctx alone.
func (g *Gateway) callWithin(ctx context.Context, workspace string, budget time.Duration, fn func(context.Context, *Client) (model.Msg, error)) (model.Msg, error) {
	for attempt := 0; ; attempt++ {
		c, err := g.client(ctx, workspace)
		if err != nil {
			return nil, err
		}
		callCtx, cancel := ctx, context.CancelFunc(func() {})
		if budget > 0 {
			callCtx, cancel = context.WithTimeout(ctx, budget)
		}
		msg, err := fn(callCtx, c)
		cancel()
		if err == nil || attempt > 0 || ctx.Err() != nil || !unreachable(err) {
			return msg, err
		}
		g.forget(workspace, c)
	}
}

// unreachable reports a failed dial. Nothing was sent, so a write is safe to retry.
func unreachable(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// errGatewayClosed is what a call gets once Close has run: no connection may be cached after it.
var errGatewayClosed = errors.New("gateway closed")

// connectionKey carries, on the context of a write that carries a connection, the daemon connection the write was asked on.
type connectionKey struct{}

// staleFor says ctx names a daemon connection other than the one installed last. It is checked under g.mu in the same hold that
// hands out a client, so a switch cannot land between the check and the client the write gets. Called with g.mu held.
func (g *Gateway) staleFor(ctx context.Context) bool {
	asked, ok := ctx.Value(connectionKey{}).(int)
	return ok && asked != g.connection
}

// checkConnection is errStaleConnection when ctx names a daemon connection other than the one installed last, else nil.
func (g *Gateway) checkConnection(ctx context.Context) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.staleFor(ctx) {
		return errStaleConnection
	}
	return nil
}

// errStaleConnection says a write asked on an earlier daemon connection was not sent.
var errStaleConnection = errors.New("the daemon connection changed before the write was sent")

func (g *Gateway) client(ctx context.Context, workspace string) (*Client, error) {
	// The deadline counts from the call, so a command queued behind another's connect gives up after one deadline in all.
	connectCtx, cancel := context.WithTimeout(ctx, g.deadline)
	defer cancel()
	unavailable := func(err error) error {
		if connectCtx.Err() != nil && ctx.Err() == nil {
			return fmt.Errorf("%w\n%s", client.ErrDaemonUnavailable, noDaemonHint)
		}
		return err
	}
	for {
		g.mu.Lock()
		if g.closed {
			g.mu.Unlock()
			return nil, errGatewayClosed
		}
		if g.staleFor(ctx) {
			g.mu.Unlock()
			return nil, errStaleConnection
		}
		c, locate, current, epoch := g.clients[workspace], g.locate, g.current, g.epoch
		if c != nil {
			g.mu.Unlock()
			return c, nil
		}
		// One dial per workspace: kata's client offers no way to release the connection of a duplicate, so a second
		// caller waits for the first and then reads its client (or retries when that dial failed).
		if wait := g.connecting[workspace]; wait != nil {
			g.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-connectCtx.Done():
				return nil, unavailable(connectCtx.Err())
			}
		}
		done := make(chan struct{})
		if g.connecting == nil {
			g.connecting = map[string]chan struct{}{}
		}
		g.connecting[workspace] = done
		g.mu.Unlock()

		// A dial that panics must still release the entry, or every later caller waits out its deadline.
		panicked := true
		var err error
		func() {
			defer func() {
				if panicked {
					g.mu.Lock()
					delete(g.connecting, workspace)
					close(done)
					g.mu.Unlock()
				}
			}()
			c, err = g.dial(ctx, connectCtx, locate, current, workspace)
			panicked = false
		}()

		g.mu.Lock()
		delete(g.connecting, workspace)
		close(done)
		switch {
		case err != nil:
			g.mu.Unlock()
			return nil, unavailable(err)
		case g.closed:
			g.mu.Unlock()
			return nil, errGatewayClosed
		case g.epoch != epoch:
			// A switch landed while this connected: start over against the new daemon.
			g.mu.Unlock()
			continue
		}
		g.clients[workspace] = c
		g.mu.Unlock()
		return c, nil
	}
}

// dial resolves the entry and connects, outside g.mu: the pin read runs git, so a slow one holds up this workspace only.
func (g *Gateway) dial(ctx, connectCtx context.Context, locate Locator, current, workspace string) (*Client, error) {
	catalog, catalogErr := ReadCatalog()
	// The pin read serves every caller waiting on this dial and its result is cached: one caller's cancellation must not
	// leave an unnamed client behind. resolveEntry bounds it by the deadline.
	name, entry, pinURL, err := resolveCatalogEntry(context.WithoutCancel(ctx), g.deadline, workspace, catalog, catalogErr, current)
	if err != nil {
		return nil, fmt.Errorf("daemon catalog: %w", err)
	}
	c, err := connectLocated(connectCtx, locate, workspace)
	if err != nil {
		return nil, err
	}
	c.name, c.entry, c.pinURL, c.deadline = name, entry, pinURL, g.deadline
	return c, nil
}

func connectLocated(ctx context.Context, locate Locator, workspace string) (*Client, error) {
	target, err := locate(ctx, workspace)
	if err != nil {
		return nil, err
	}
	return connect(ctx, target)
}

// resolveEntry names the catalog entry the located daemon is, as kata's discovery picked it: the entry the Pane switched to
// (current), else KATA_SERVER (no entry), else the workspace's .kata.local.toml pin, else active_daemon. A [server].daemon pin names
// its entry; a [server].url pin stays unnamed, as kata reaches it with the global token and never an entry's. active_daemon counts
// for a remote or a local profile (home and instance_uid); a plain `local = true` entry falls through to the default local daemon,
// so stays unnamed. A pin kata would refuse to resolve leaves the connection unnamed, so no entry's token is ever sent to another
// daemon. It takes no lock: the pin read runs git.
func resolveEntry(ctx context.Context, deadline time.Duration, workspace string, catalog Catalog, current string) (string, CatalogEntry) {
	name, entry, _, _ := resolveCatalogEntry(ctx, deadline, workspace, catalog, nil, current)
	return name, entry
}

// resolveCatalogEntry is resolveEntry for a catalog that may have failed to read (catalogErr). It returns that error only where the
// catalog decides the answer: kata never reads config.toml for KATA_SERVER or a [server].url pin, so neither fails on it. A [server].url
// pin's URL is the third result: the unnamed connection's endpoint.
func resolveCatalogEntry(ctx context.Context, deadline time.Duration, workspace string, catalog Catalog, catalogErr error, current string) (string, CatalogEntry, string, error) {
	if current != "" || os.Getenv("KATA_SERVER") != "" {
		entry, _ := catalog.Entry(current)
		if os.Getenv("KATA_SERVER") != "" {
			catalogErr = nil
		}
		return current, entry, "", catalogErr
	}
	// Its own bounded context: the remainder of the connect's after locate and dial may be too short for git, and a failed
	// tracked-file check inside a worktree would leave a valid pin unnamed.
	pinCtx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	pin, err := workspacePin(pinCtx, workspace)
	if err != nil {
		return "", CatalogEntry{}, "", nil
	}
	if pin.URL != "" {
		return "", CatalogEntry{}, pin.URL, nil
	}
	if catalogErr != nil {
		return "", CatalogEntry{}, "", catalogErr
	}
	name := pin.Daemon
	if name == "" {
		name = catalog.Active
	}
	entry, found := catalog.Entry(name)
	if !found || pin.Daemon == "" && entry.Local && entry.Home == "" {
		return "", CatalogEntry{}, "", nil
	}
	return name, entry, "", nil
}

// workspacePin reads [server] of the .kata.local.toml kata honours for workspace (the working directory when empty), by kata's
// rules: the file counts only at or below the nearest directory holding .kata.toml or .git, never when git tracks it, and a file
// that does not parse (or names both url and daemon) is an error, as it aborts kata's own resolution.
// shortcut: kata's public client does not say which daemon it chose, so the pin is read again here; delete it once it does.
func workspacePin(ctx context.Context, workspace string) (pin struct{ URL, Daemon string }, err error) {
	dir := workspace
	if dir == "" {
		if dir, err = os.Getwd(); err != nil {
			return pin, err
		}
	}
	root := ""
	for {
		if root == "" {
			if _, statErr := os.Stat(filepath.Join(dir, ".kata.local.toml")); statErr == nil {
				root = dir
			}
		}
		if hasMarker(dir, ".kata.toml") || hasMarker(dir, ".git") {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return pin, nil
		}
		dir = parent
	}
	if root == "" {
		return pin, nil
	}
	file := filepath.Join(root, ".kata.local.toml")
	tracked, determined := localConfigTracked(ctx, root)
	switch {
	case determined && tracked:
		return pin, nil
	case !determined && gitWorktreePresent(root):
		return pin, fmt.Errorf("cannot verify the git-tracked status of %s", file)
	}
	var cfg struct {
		Version int `toml:"version"`
		Server  struct {
			URL    string `toml:"url"`
			Daemon string `toml:"daemon"`
		} `toml:"server"`
	}
	if _, err := toml.DecodeFile(file, &cfg); err != nil {
		return pin, err
	}
	pin.URL, pin.Daemon = strings.TrimSpace(cfg.Server.URL), strings.TrimSpace(cfg.Server.Daemon)
	if cfg.Version != 1 || pin.URL != "" && pin.Daemon != "" {
		return pin, fmt.Errorf("%s: unsupported version or both server.url and server.daemon", file)
	}
	return pin, nil
}

func hasMarker(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

// localConfigTracked asks git whether root's .kata.local.toml is committed, as kata does: the same git runner (no inherited GIT_*
// variables, no global or system config, safe.directory honoured) and a case-insensitive pathspec scoped to the one file.
// determined is false when git could not answer, including when ctx ends first.
func localConfigTracked(ctx context.Context, root string) (tracked, determined bool) {
	out, err := projectGit.Output(ctx, root, "ls-files", "-z", "--", ":(icase).kata.local.toml")
	if err != nil {
		return false, false
	}
	for entry := range strings.SplitSeq(string(out), "\x00") {
		if entry != "" && strings.EqualFold(entry[strings.LastIndex(entry, "/")+1:], ".kata.local.toml") {
			return true, true
		}
	}
	return false, true
}

// gitWorktreePresent reports whether dir sits in a git worktree by walking for .git, on both the lexical and symlink-resolved path;
// an unresolvable path counts as inside one.
func gitWorktreePresent(dir string) bool {
	if dotGitInAncestors(dir) {
		return true
	}
	resolved, err := pathresolve.EvalSymlinks(dir)
	if err != nil {
		return true
	}
	return resolved != dir && dotGitInAncestors(resolved)
}

func dotGitInAncestors(dir string) bool {
	for {
		if hasMarker(dir, ".git") {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func (g *Gateway) forget(workspace string, c *Client) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.clients[workspace] == c {
		delete(g.clients, workspace)
	}
}

// refreshVersion reads the daemon's version again for c, within the connect deadline, and reports the release now held. A daemon
// that answers with a release the Pane cannot use drops the connection, so the next call connects again and reports why; any other
// failure (a dial that failed, a cancelled or slow ping, a 5xx or 401) leaves the connection alone and reaches the caller as the
// Pane shows daemon failures.
func (g *Gateway) refreshVersion(ctx context.Context, workspace string, c *Client) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, g.deadline)
	defer cancel()
	version, err := c.refreshVersion(ctx)
	if err != nil {
		if _, refused := errors.AsType[versionRefused](err); refused {
			g.forget(workspace, c)
			return "", err
		}
		return "", daemonError(err)
	}
	return version, nil
}

func (g *Gateway) stream(ctx context.Context, cmd model.Subscribe, messages chan<- model.Msg) {
	g.streamMu.Lock()
	if cmd.Generation <= g.streamGeneration {
		g.streamMu.Unlock()
		return
	}
	if g.streamCancel != nil {
		g.streamCancel()
	}
	g.streamGeneration = cmd.Generation
	ctx, cancel := context.WithCancel(ctx)
	g.streamCancel = cancel
	g.streamMu.Unlock()
	defer cancel()
	send := func(msg model.Msg) bool {
		select {
		case messages <- msg:
			return true
		case <-ctx.Done():
			return false
		}
	}

	if cmd.Delay > 0 {
		timer := time.NewTimer(cmd.Delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return
		}
	}
	_, err := g.callWithin(ctx, cmd.Workspace, 0, func(ctx context.Context, c *Client) (model.Msg, error) {
		// Every subscription reports the daemon's version: it may have been replaced since the Pane last read it, by an older
		// release as well as a newer one, and a reconnect that made the connection anew leaves nothing to compare with. The
		// model keeps it only when the subscription is still the current one.
		version, err := g.refreshVersion(ctx, cmd.Workspace, c)
		if err != nil {
			return nil, err
		}
		if !send(model.DaemonVersionRead{Generation: cmd.Generation, Version: version}) {
			return nil, ctx.Err()
		}
		return nil, c.ReadEvents(ctx, cmd, send)
	})
	if err != nil && ctx.Err() == nil {
		send(model.StreamDropped{Generation: cmd.Generation, Err: err})
	}
}

// wake answers DayEnded once the wall clock reaches cmd.At. It checks the wall clock at least every wakePoll, so a machine that
// slept past At answers soon after resuming, and ends when ctx ends or a newer wake replaces it.
func (g *Gateway) wake(ctx context.Context, cmd model.WakeAt, messages chan<- model.Msg) {
	g.wakeMu.Lock()
	if cmd.Generation <= g.wakeGeneration {
		g.wakeMu.Unlock()
		return
	}
	g.wakeGeneration = cmd.Generation
	if g.wakeCancel != nil {
		g.wakeCancel()
	}
	ctx, cancel := context.WithCancel(ctx)
	g.wakeCancel = cancel
	g.wakeMu.Unlock()
	defer cancel()
	if !g.waitUntil(ctx, cmd.At) {
		return
	}
	select {
	case messages <- model.DayEnded{Day: cmd.Day}:
	case <-ctx.Done():
	}
}

// waitUntil blocks until the wall clock reaches at, re-checking it at least every wakePoll, and reports false if ctx ended first.
func (g *Gateway) waitUntil(ctx context.Context, at time.Time) bool {
	// Round(0) drops the monotonic reading, which does not advance while the machine sleeps.
	at = at.Round(0)
	for {
		left := at.Sub(g.now().Round(0))
		if left <= 0 {
			return true
		}
		timer := time.NewTimer(min(left, g.wakePoll))
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return false
		}
	}
}
