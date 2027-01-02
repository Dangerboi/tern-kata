package data

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Dangerboi/tern-kata/internal/atomicfile"
	"github.com/Dangerboi/tern-kata/internal/data/codexagent"
	"github.com/Dangerboi/tern-kata/internal/guardedfile"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

const (
	AgentsFile         = "agents.json"
	AgentPromptsFolder = "agent-prompts"
)

// AgentWrapperProgram is the program that sets the actor and Issue ref around an agent's command. It is found on PATH, as the plugin finds
// tern-kata itself; the running executable's path would go stale (Linux appends " (deleted)") when the binary is replaced.
const AgentWrapperProgram = "tern-kata"

// AgentCommandLine is the command an agent block runs: command with @promptFile appended (omp reads it as the first message),
// run through `tern-kata agent [--as actor] [--address-prefix prefix [--forward-comments] [--message-from actor]... [--coordinator address | --coordinating]] [--crunch run] [route flags] --ref ref --`. ref is the Issue's qualified
// ref, which the wrapper sets as the agent's KATA_REF; --as is left out when no actor is set, so KATA_AUTHOR stays as inherited.
// Messaging adds --address-prefix and the flag that loads the extension (ompext.Argv) before the prompt, so omp loads it even under
// --no-extensions.
// The route flags are what AgentRoute.Args writes: none for a Pane on the default daemon, so that line is the one it always was.
func AgentCommandLine(actor, ref string, messaging AgentMessaging, route AgentRoute, command []string, promptFile string) []string {
	line := []string{AgentWrapperProgram, "agent"}
	if actor != "" {
		line = append(line, "--as="+actor)
	}
	if messaging.AddressPrefix != "" {
		line = append(line, "--address-prefix="+messaging.AddressPrefix)
		if messaging.ForwardComments {
			line = append(line, "--forward-comments")
		}
		for _, actor := range messaging.MessageFrom {
			line = append(line, "--message-from="+actor)
		}
		if messaging.Coordinator != "" {
			line = append(line, "--coordinator="+messaging.Coordinator)
		}
		if messaging.Coordinating {
			line = append(line, "--coordinating")
		}
	}
	// The run is the lead's whether or not a message can reach it.
	if messaging.CrunchRun != "" {
		line = append(line, "--crunch="+messaging.CrunchRun)
	}
	if messaging.CrunchWorker != "" {
		line = append(line, "--crunch-worker="+messaging.CrunchWorker)
	}
	for _, pair := range messaging.Env {
		line = append(line, "--env="+pair)
	}
	line = append(line, route.Args()...)
	line = append(line, "--ref="+ref, "--")
	line = append(line, command...)
	line = append(line, messaging.ExtensionArgs...)
	return append(line, "@"+promptFile)
}

// Tern quotes each word after -- for the login shell, so the words go as they are.
func launchArgs(dir string, commandLine []string) []string {
	return append([]string{"--cwd", dir, "--json", "--"}, commandLine...)
}

// AgentSplitArgs names the focused block when the Pane cannot name its own (paneBlock is "").
func AgentSplitArgs(paneBlock, dir string, commandLine []string) []string {
	return append([]string{"split", cmp.Or(paneBlock, "@focused"), "right"}, launchArgs(dir, commandLine)...)
}

func AgentTabArgs(dir string, commandLine []string) []string {
	return append([]string{"new", "tab"}, launchArgs(dir, commandLine)...)
}

func agentNewArgs(sessionExists bool, rest ...string) []string {
	kind := "session"
	if sessionExists {
		kind = "tab"
	}
	return append([]string{"new", kind, model.AgentSession}, rest...)
}

// RenameAgentArgs names the tab of an agent's block; Tern keeps the name only while the tab lives, so it runs after every move.
func RenameAgentArgs(block, name string) []string { return []string{"rename", block, name} }

// KeepAwakeArgs pins a block against Tern's automatic sleep, or unpins it; Tern saves the pin with the block, over restarts too.
func KeepAwakeArgs(block string, on bool) []string {
	state := "off"
	if on {
		state = "on"
	}
	return []string{"keep-awake", block, state}
}

// agentPinTimeout bounds the pin of a started agent, the look in other windows included: the agent's record and a team's wait for it.
const agentPinTimeout = 10 * time.Second

// keepAwake pins an agent's block, in whichever window holds it by now.
func (g *Gateway) keepAwake(ctx context.Context, block string) error {
	bound, cancel := context.WithTimeout(ctx, agentPinTimeout)
	defer cancel()
	_, err := g.ternOnBlock(bound, block, KeepAwakeArgs(block, true))
	if err != nil && ctx.Err() == nil && bound.Err() != nil {
		return fmt.Errorf("tern did not answer within %s", agentPinTimeout)
	}
	return err
}

// nameHiddenTab names the tab of an agent's block in the hidden session. The session is given a name of its own first: Tern renames
// a session without one along with its only tab, and later starts and send backs would then miss it. It runs on every call: another
// Pane may have made the session and not named it yet. When that fails the tab keeps the title it has.
func (g *Gateway) nameHiddenTab(ctx context.Context, block, ref string) error {
	if _, err := g.ternOutput(ctx, ternTimeout, []string{"rename", "session", model.AgentSession, model.AgentSession}); err != nil {
		return err
	}
	_, err := g.ternOutput(ctx, ternTimeout, RenameAgentArgs(block, ref))
	return err
}

// MoveRightOfArgs moves a block right of another (target "" names the focused block, as w does).
func MoveRightOfArgs(block, target string) []string {
	return []string{"move", block, "right-of", cmp.Or(target, "@focused"), "--json"}
}

func MoveNewTabArgs(block string) []string { return []string{"move", block, "new-tab", "--json"} }

// UnparkArgs brings a parked block back into a new last tab of the session that parked it; with focus the window shows it there,
// without it the window goes on showing what it showed.
func UnparkArgs(block string, focus bool) []string {
	if focus {
		return []string{"unpark", block}
	}
	return []string{"unpark", block, "--no-focus"}
}

// unparkError is a refused unpark that the window's plugin did not do either (askWindowToUnpark).
func unparkError(err error) error {
	return fmt.Errorf("the agent is parked and could not be brought back (take it from the parked panes of its Tern window; if that window is on another machine, tern-kata may need an update there): %w", err)
}

const (
	// unparkAskFolder is the folder in tern-kata's state folder of the files askWindowToUnpark opens. promptfile.luau has its name too.
	unparkAskFolder = "unpark-agent"
	unparkAskText   = "The kata Pane asked this Tern window to bring back a parked agent, but tern-kata could not do that here.\n" +
		"Take the agent from this window's parked panes yourself. If tern-kata on this machine is older than the Pane's, update it.\n" +
		"You can close this file.\n"
	// windowActLimit bounds the wait for a remote window's layout to reach the session host after it has answered the open.
	windowActLimit    = 2 * time.Second
	windowActInterval = 100 * time.Millisecond
)

// unparkAskFile is the file that asks for the agent of promptFile, in a folder beside the prompt files' own.
func unparkAskFile(promptFile string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(promptFile)), unparkAskFolder, filepath.Base(promptFile))
}

// askWindowToUnpark has the plugin of the window that shows the block bring it back. Tern hands `tern unpark` to windows on this
// machine alone, but `tern open` to one attached from another machine as well, where window.luau's `tern.route.open` claims the file.
// The file is named like the agent's prompt file, which tells the agent apart in a window that numbers panes in its own way. A
// window that does not claim it shows the file, whose text says what to do: the file goes with the prompt file (removePrompt). False
// when the agent has no prompt file to name. An answered open does not say that the window did it: the caller's own act does.
func (g *Gateway) askWindowToUnpark(ctx context.Context, block string, window []string) (asked bool, err error) {
	file, err := g.agentsFile()
	if err != nil {
		return false, err
	}
	list, err := ReadAgents(file)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(list, func(e model.AgentEntry) bool { return e.Block == block && e.PromptFile != "" })
	if i < 0 {
		return false, nil
	}
	ask := unparkAskFile(list[i].PromptFile)
	if err := os.MkdirAll(filepath.Dir(ask), 0o700); err != nil {
		return false, err
	}
	if err := os.WriteFile(ask, []byte(unparkAskText), 0o600); err != nil {
		return false, err
	}
	return true, g.ternOpen(ctx, append([]string{"--preview", ask}, window...)...)
}

func CloseBlockArgs(block string) []string { return []string{"close", block, "--json"} }

func hiddenSession(l ternListing) (exists bool, blocks []string) {
	for _, s := range l.sessions {
		if s.name == model.AgentSession {
			exists = true
			blocks = append(blocks, s.blocks...)
		}
	}
	return exists, blocks
}

type agentsDoc struct {
	Agents []model.AgentEntry `json:"agents"`
	// Pending are the record removals, HandOffs the hand-offs, Exits the agents that went (their exit requests are due), Clears the
	// clears of raised requests and Branches the work.branch writes, that wait for the daemon they belong to.
	Pending  []model.PendingRemoval `json:"pending_removals,omitempty"`
	HandOffs []model.PendingHandOff `json:"pending_handoffs,omitempty"`
	Exits    []model.PendingExit    `json:"pending_exits,omitempty"`
	Clears   []model.PendingClear   `json:"pending_clears,omitempty"`
	Branches []model.PendingBranch  `json:"pending_branches,omitempty"`
	// Extra keeps the fields of the document this binary does not know, so a rewrite does not lose what a newer Pane wrote.
	Extra map[string]json.RawMessage `json:"-"`
}

// agentsRecord is agentsDoc without its JSON methods.
type agentsRecord agentsDoc

var agentsDocFields = sync.OnceValue(func() map[string]bool { return model.JSONFieldNames(reflect.TypeFor[agentsRecord]()) })

func (d *agentsDoc) UnmarshalJSON(raw []byte) error {
	extra, err := model.UnmarshalKeepingExtra(raw, (*agentsRecord)(d), agentsDocFields())
	d.Extra = extra
	return err
}

func (d agentsDoc) MarshalJSON() ([]byte, error) {
	return model.MarshalWithExtra(agentsRecord(d), d.Extra)
}

func jsonDoc[D any](path string, token guardedfile.Token) (D, error) {
	var doc D
	if token.Text() == "" {
		return doc, nil
	}
	if err := json.Unmarshal([]byte(token.Text()), &doc); err != nil {
		var zero D
		return zero, fmt.Errorf("%s: %w", path, err)
	}
	return doc, nil
}

func readJSONDoc[D any](path string) (D, error) {
	token, err := guardedfile.Read(path)
	if err != nil {
		var zero D
		return zero, err
	}
	return jsonDoc[D](path, token)
}

// updateJSONDoc reads the JSON file at path again, lets change return the next document from what the read saw, and writes it
// indented under guardedfile.Update: only while the file is still what was read, change running again when it is not.
func updateJSONDoc[D any](path string, change func(guardedfile.Token) (D, error)) error {
	return guardedfile.Update(path, 0o700, func(token guardedfile.Token) ([]byte, error) {
		doc, err := change(token)
		if err != nil {
			return nil, err
		}
		raw, err := json.MarshalIndent(doc, "", "  ")
		return append(raw, '\n'), err
	})
}

func ReadAgents(path string) ([]model.AgentEntry, error) {
	doc, err := readJSONDoc[agentsDoc](path)
	return doc.Agents, err
}

// UpdateAgents reads agents.json again, lets change return the new list, and writes it only while the file is still what was
// read. When another Pane changed the file in between, the whole change runs again on the new list, so change must tolerate
// being called more than once and must start its own results afresh. A file that keeps changing is an error wrapping
// guardedfile.ErrChanged, with the other writer's file left as it is.
func UpdateAgents(path string, change func([]model.AgentEntry) []model.AgentEntry) ([]model.AgentEntry, error) {
	doc, err := updateAgentsDoc(path, func(d *agentsDoc) { d.Agents = change(d.Agents) })
	return doc.Agents, err
}

// updateAgentsDoc is UpdateAgents over the whole document: change edits the entries and the pending lists in place. A change that
// edits only the entries leaves the lists and the fields it does not know as they were.
func updateAgentsDoc(path string, change func(*agentsDoc)) (agentsDoc, error) {
	var next agentsDoc
	err := updateJSONDoc(path, func(token guardedfile.Token) (agentsDoc, error) {
		current, err := jsonDoc[agentsDoc](path, token)
		if err != nil {
			return agentsDoc{}, err
		}
		current.Agents, current.Pending, current.HandOffs = slices.Clone(current.Agents), slices.Clone(current.Pending), slices.Clone(current.HandOffs)
		current.Exits, current.Clears, current.Branches = slices.Clone(current.Exits), slices.Clone(current.Clears), slices.Clone(current.Branches)
		current.dropStale(time.Now())
		change(&current)
		next = current
		return current, nil
	})
	if err != nil {
		return agentsDoc{}, err
	}
	return next, nil
}

// ReadPending is the record removals and hand-offs agents.json holds for daemons the Pane was not on when they were due.
func ReadPending(path string) ([]model.PendingRemoval, []model.PendingHandOff, error) {
	doc, err := readJSONDoc[agentsDoc](path)
	doc.dropStale(time.Now())
	return doc.Pending, doc.HandOffs, err
}

func (g *Gateway) agentsFile() (string, error) {
	state, err := g.stateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(state, AgentsFile), nil
}

// reconcileAgents is what the Pane does to agents.json once Tern has said which blocks are alive. An entry goes, with its prompt
// file, when suspect names its block and Tern does not list it; an entry whose starting Pane is not a live block is adopted by
// paneBlock (never when it is ""). Only entries that were in the file before tern was asked can change: one another Pane wrote
// since was never checked, and the write adopts an entry only if it still names the Pane it named when read, so two Panes
// do not both take it. A decision that rests on a cached block set is confirmed with a fresh one first, for a Pane or an agent
// that started after the cache would look gone. live is the set of blocks Tern listed, nil when it was not asked (no entries, or
// nothing to decide). When tern cannot be asked nothing changes: current is the file as read and askErr says why.
func (g *Gateway) reconcileAgents(ctx context.Context, file, paneBlock string, fresh bool, suspect func(block string) bool) (current []model.AgentEntry, live map[string]bool, askErr, err error) {
	return g.reconcileAgentsWith(ctx, file, paneBlock, fresh, false, suspect)
}

// reconcileAgentsWith is reconcileAgents; distrustEmpty makes a listing that shows no block at all (the first or the one that confirms
// a drop) an askErr, errNoBlocksListed, with nothing changed: the headless drive has no window to vouch that Tern is attached.
func (g *Gateway) reconcileAgentsWith(ctx context.Context, file, paneBlock string, fresh, distrustEmpty bool, suspect func(block string) bool) (current []model.AgentEntry, live map[string]bool, askErr, err error) {
	current, listed, askErr, err := g.reconcileAgentsListed(ctx, file, paneBlock, fresh, distrustEmpty, suspect)
	return current, listed.live, askErr, err
}

// reconcileAgentsListed is reconcileAgentsWith with the whole listing its decision rested on, the exited blocks too: the zero listing
// when tern was not asked.
func (g *Gateway) reconcileAgentsListed(ctx context.Context, file, paneBlock string, fresh, distrustEmpty bool, suspect func(block string) bool) (current []model.AgentEntry, listed blockListing, askErr, err error) {
	g.retryBusyLeaving(ctx)
	current, err = ReadAgents(file)
	if err != nil || len(current) == 0 {
		return current, blockListing{}, nil, err
	}
	if !fresh && paneBlock == "" && !slices.ContainsFunc(current, func(e model.AgentEntry) bool { return suspect(e.Block) }) {
		return current, blockListing{}, nil, nil
	}
	read := make(map[string]string, len(current))
	for _, e := range current {
		read[e.Block] = e.PaneBlock
	}
	var cached bool
	var live map[string]bool // listed.live, read by verdict
	// A Pane never adopts an agent of another daemon: its kata writes belong to that daemon. The daemon is asked only when an entry
	// is up for adoption, so a refresh with nothing to adopt sends the daemon nothing.
	var daemon string
	var daemonRead bool
	adoptable := func(e model.AgentEntry) bool {
		if e.DaemonUID == "" {
			return true
		}
		if !daemonRead {
			daemon, daemonRead = g.currentDaemonUID(ctx), true
		}
		return !e.OnOtherDaemon(daemon)
	}
	verdict := func(e model.AgentEntry) (drop, adopt bool) {
		if starter, ok := read[e.Block]; !ok || starter != e.PaneBlock {
			return false, false
		}
		if suspect(e.Block) && !live[e.Block] {
			return true, false
		}
		return false, paneBlock != "" && e.PaneBlock != paneBlock && !live[e.PaneBlock] && adoptable(e)
	}
	changes := func() bool {
		return slices.ContainsFunc(current, func(e model.AgentEntry) bool { drop, adopt := verdict(e); return drop || adopt })
	}
	if listed, cached, err = g.blockListing(ctx, fresh); err != nil {
		return current, blockListing{}, err, nil
	}
	live = listed.live
	if distrustEmpty && len(live) == 0 {
		return current, blockListing{}, errNoBlocksListed, nil
	}
	// A suspect block still in a cached answer may have closed since it: only a fresh answer can say.
	if cached && (changes() || slices.ContainsFunc(current, func(e model.AgentEntry) bool { return suspect(e.Block) })) {
		if listed, _, err = g.blockListing(ctx, true); err != nil {
			return current, blockListing{}, err, nil
		}
		live = listed.live
		if distrustEmpty && len(live) == 0 {
			return current, blockListing{}, errNoBlocksListed, nil
		}
	}
	if !changes() {
		return current, listed, nil, nil
	}
	// The locks of the worktrees the dropped entries leave are taken before the write that drops them (see leavingLocks).
	var leaving []model.AgentEntry
	for _, e := range current {
		if drop, _ := verdict(e); drop {
			leaving = append(leaving, e)
		}
	}
	locks := g.lockLeaving(ctx, leaving)
	defer locks.release()
	var gone []model.AgentEntry
	kept, err := g.dropEntries(ctx, file, current, func(list []model.AgentEntry) ([]model.AgentEntry, []model.AgentEntry) {
		var dropped []model.AgentEntry
		list = slices.DeleteFunc(list, func(e model.AgentEntry) bool {
			if drop, _ := verdict(e); drop {
				dropped = append(dropped, e)
				return true
			}
			return false
		})
		for i, e := range list {
			if _, adopt := verdict(e); adopt {
				list[i].PaneBlock = paneBlock
			}
		}
		return list, dropped
	}, &gone)
	if err != nil {
		return current, blockListing{}, nil, err
	}
	return kept, listed, nil, g.retireAgents(ctx, gone, locks)
}

// dropEntries is UpdateAgents for a change that removes entries: it returns, in gone, the entries change dropped (as the write that landed
// saw them), and keeps the exit request of each that has a daemon in the same guarded write, before anything else is done for it: a
// Pane that confirms the exit from its memory always finds it kept, and none is kept after its confirmation has passed.
func (g *Gateway) dropEntries(ctx context.Context, file string, before []model.AgentEntry, change func([]model.AgentEntry) (kept, dropped []model.AgentEntry), gone *[]model.AgentEntry) ([]model.AgentEntry, error) {
	now := time.Now().UTC() // wall clock: dropStale ages items by it
	// Only the exit of an agent of another daemon, or of one the Pane cannot place while it does not know its own, is kept: an agent of the
	// daemon the Pane is on, or one with no daemon, goes as it always did. The daemon is read before the write, and only when an entry of
	// before (the list as read) has a daemon.
	var current string
	if slices.ContainsFunc(before, func(e model.AgentEntry) bool { return e.DaemonUID != "" }) {
		current, _, _ = g.daemonOf(ctx, g.workspace)
	}
	doc, err := updateAgentsDoc(file, func(d *agentsDoc) {
		var dropped []model.AgentEntry
		d.Agents, dropped = change(d.Agents)
		*gone = dropped
		for _, e := range dropped {
			p := model.PendingExit{Entry: e, HeldAt: now}
			if e.OnOtherDaemon(current) && e.ProjectID != 0 && e.IssueUID != "" && !slices.ContainsFunc(d.Exits, func(q model.PendingExit) bool { return sameExit(p, q) }) {
				d.Exits = append(d.Exits, p)
			}
		}
	})
	return doc.Agents, err
}

func (g *Gateway) pruneAgents(ctx context.Context, cmd model.PruneAgents) model.AgentsPruned {
	file, err := g.agentsFile()
	if err != nil {
		return model.AgentsPruned{Seq: cmd.Seq, Err: err}
	}
	forks := g.forkFilesNow()
	agents, live, askErr, err := g.reconcileAgents(ctx, file, cmd.PaneBlock, true, func(string) bool { return true })
	var exited []model.AgentEntry
	var uid string
	if askErr == nil && err == nil {
		exited, uid = g.syncAgentRecordsAtStart(ctx, cmd.Workspace, cmd.PaneBlock, file)
		g.retireForkFiles(ctx, forks, live)
	}
	return model.AgentsPruned{Seq: cmd.Seq, Agents: agents, Exited: exited, UID: uid, Err: cmp.Or(askErr, err)}
}

// syncAgentRecordsAtStart reconciles the Pane's records with the agents that remain (syncAgentRecords). Only a read of the blocks
// that succeeded gets here: an entry whose block is gone for good must not be published. A failure waits for the next start.
func (g *Gateway) syncAgentRecordsAtStart(ctx context.Context, workspace, paneBlock, file string) ([]model.AgentEntry, string) {
	dirs, err := g.workerDirs()
	if err != nil || dirs.State == "" {
		return nil, ""
	}
	// One connection for all of it: the uid read on it is the daemon every write below goes to, or is refused.
	ctx = g.pinned(ctx)
	uid, _, err := g.daemonOf(ctx, workspace)
	if err != nil {
		return nil, ""
	}
	// What is held stays held: kata would refuse each write of a read-only connection.
	// A daemon whose uid could not be read is not asked again: a second dial would wait out another deadline.
	if uid != "" {
		if readOnly, err := g.readOnlyConnection(ctx, workspace); err == nil && readOnly {
			return nil, ""
		}
	}
	// What is held for this daemon runs first, so the sync finds the records the removals leave.
	exited, pendingErr := g.runPending(ctx, workspace, uid, paneBlock)
	syncErr := g.syncAgentRecords(ctx, workspace, agentDirs{config: dirs.Config, state: dirs.State}, file, uid, nil)
	if pendingErr != nil || syncErr != nil || uid == "" {
		// A sync that failed is tried again when the uid becomes known (or at the next reconcile): the answer names no synced uid.
		return exited, ""
	}
	return exited, uid
}

// forkFilesNow lists, by full path, the fork copies (forkFilePrefix) that exist now. A prune reads it before it asks Tern which
// blocks live, so a copy a fork makes after that listing is never in the list, and the fork's block missing from the answer cannot
// retire it.
func (g *Gateway) forkFilesNow() []string {
	dirs, err := g.workerDirs()
	if err != nil || dirs.State == "" {
		return nil
	}
	folder := filepath.Join(dirs.State, AgentPromptsFolder)
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var files []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), forkFilePrefix) {
			files = append(files, filepath.Join(folder, e.Name()))
		}
	}
	return files
}

// retireForkFiles removes those of files, the copies forked chats made of the Pane's secret files (AgentRoute.Forked), whose block
// Tern no longer lists: a fork has no agents.json entry, so its copies go with its block. files were read before Tern was asked.
// live is the set of blocks the prune's reconcile asked for, nil when it asked none (no entries): Tern is then asked here, and
// only when a copy exists. Nothing is removed when Tern cannot be asked. Prompt and secret files that no entry owns stay: another
// Pane's start writes them before it records its entry (startAgent), with no lock held in between, so a file with no entry may
// be one that is about to have it.
func (g *Gateway) retireForkFiles(ctx context.Context, files []string, live map[string]bool) {
	if len(files) == 0 {
		return
	}
	if live == nil {
		var err error
		if live, _, err = g.liveBlocks(ctx, true); err != nil {
			return
		}
	}
	for _, file := range files {
		if block, _, ok := strings.Cut(strings.TrimPrefix(filepath.Base(file), forkFilePrefix), "-"); ok && blockID(block) && !live[block] {
			_ = os.Remove(file)
		}
	}
}

// removePrompt removes a prompt file and the secret files and session path file beside it, if the agent was started with them.
func removePrompt(path string) {
	if path == "" {
		return
	}
	_ = os.Remove(path)
	for _, s := range SecretFiles {
		_ = os.Remove(path + s.Suffix)
	}
	_ = os.Remove(path + AgentSessionSuffix)
	_ = os.Remove(path + codexagent.StateSuffix)
	_ = os.Remove(path + codexagent.StateTempSuffix)
	_ = os.Remove(path + ClaudeStateSuffix)
	_ = os.Remove(path + ClaudeStateSuffix + claudeSessionSuffix)
	_ = os.Remove(path + AgentSentSuffix)
	_ = os.Remove(path + AgentRunSuffix)
	_ = os.Remove(path + AgentPidSuffix)
	_ = os.Remove(unparkAskFile(path))
}

// checkoutRefusal is the error of a start the Issue's checkout refused (a worktree.CheckoutError): the checkout cannot host a worktree,
// whatever Issue asks. A team pauses on it, for the next child would fail the same way; a refusal that belongs to one Issue (its
// branch name, a folder in its way) is that start's failure alone.
type checkoutRefusal struct{ error }

func (e checkoutRefusal) Unwrap() error { return e.error }

func teamRole(cmd model.StartAgent) model.TeamRole {
	role := cmd.Role
	role.Coordinating, role.Coordinator = cmd.Coordinating, cmd.Coordinator
	return role
}

// agent.toml is read on every start.
func (g *Gateway) startAgent(ctx context.Context, cmd model.StartAgent) model.AgentStarted {
	failed := func(err error) model.AgentStarted {
		return model.AgentStarted{Placement: cmd.Placement, IssueRef: cmd.IssueRef, Err: err}
	}
	site, err := g.issueCheckout(cmd.Workspace, cmd.ProjectName)
	if err != nil {
		return failed(err)
	}
	dir, settings, dirs := site.dir, site.settings, site.dirs
	agent := program.Of(settings.Command)
	if cmd.Lead != nil && !agent.Abilities().Has(program.LeadsCrunch) {
		return failed(errors.New(agent.Missing(program.LeadsCrunch)))
	}
	// Its provider errors and its messages come through its program's adapter, which needs an address.
	if cmd.Worker != nil && (!agent.Abilities().Has(program.Messages) || agentNoAddress(settings.Command) != "" || cmd.Actor == "" || settings.Name == "") {
		return failed(fmt.Errorf("an agent of a Crunch run needs an address: the agent command %q or agent name %q gives it none", settings.Command[0], settings.Name))
	}
	// The agent belongs to the daemon the start was asked on: its uid and name are read there, and a start asked on a connection the
	// Pane has left is refused before it makes anything.
	daemonUID, daemonName, err := g.daemonOf(ctx, cmd.Workspace)
	if err != nil {
		return failed(err)
	}
	route, err := g.CurrentAgentRoute()
	if err != nil {
		return failed(err)
	}
	if err := g.checkConnection(ctx); err != nil {
		return failed(err)
	}
	// An agent could neither claim nor comment, so none starts on a read-only connection. A read that fails refuses nothing: kata
	// answers the writes itself.
	if readOnly, err := g.readOnlyConnection(ctx, cmd.Workspace); err == nil && readOnly {
		return failed(model.ErrReadOnly)
	}
	if route, err = route.Preflight(ctx, dir); err != nil {
		return failed(err)
	}
	// The route is checked on the Issue's checkout, before anything is made: a refused start creates no worktree and no branch. The
	// Issue worktree's lock is held from before the worktree is found or made until the agent's entry is written, so the cleanup after
	// another agent's exit cannot take it away in between. A start that wants no worktree waits for the lock whenever its file exists
	// (the Issue has had a worktree here that no removal has deleted the file of), and is refused after worktreeLockWait when a start
	// or removal holds it that long; when there is no lock file it takes none until it finds a worktree, and looks again under it.
	var wt *worktree.Result
	var lock *worktreeLock
	defer func() { lock.release() }()
	issue := issueWorktree{workspace: cmd.Workspace, actor: cmd.Actor, issueUID: cmd.IssueUID, ref: cmd.IssueRef, title: cmd.IssueTitle,
		projectID: cmd.ProjectID, projectName: cmd.ProjectName, workBranch: cmd.WorkBranch, teammate: settings.Name, placement: settings.placement()}
	key := issue.key()
	req := issue.request(site)
	switch {
	case cmd.Lead != nil:
		// The lead of a Crunch run stays in the checkout: it works no Issue's code itself, and its subagents have worktrees of their own.
	case cmd.Worker != nil:
		// The run made the worktree and holds it while it holds the Issue, so this start takes no lock and never removes it.
		held := cmd.Worker.Worktree
		held.Made = false
		wt, dir = &held, held.StartDir
	case cmd.Worktree:
		made, madeLock, err := g.makeWorktree(ctx, dirs.State, key, req)
		if err != nil {
			return failed(err)
		}
		wt, lock, dir = &made, madeLock, made.StartDir
	case cmd.Coordinating:
		// The Coordinator stays in the checkout: it never joins an Issue worktree, and its prompt has no worktree section.
	default:
		// Once an Issue has a worktree on this host every start goes there, so every agent on the Issue sees the work in progress. A start
		// or removal under way holds the Issue's lock, whose file exists once the Issue has had a worktree: wait for it before deciding
		// the Issue has none. A worktree with no lock file (made by hand) is looked at again under the lock.
		if key != "" && worktreeLockExists(dirs.State, key) {
			// The file may be deleted by the removal this waits on: then the Issue has no worktree and the start makes no lock file.
			var err error
			if lock, err = lockExistingWorktree(ctx, dirs.State, key, worktreeLockWait); err != nil {
				return failed(fmt.Errorf("another start or removal is using the Issue's worktree: %w", err))
			}
		}
		found, ok := g.worktrees.Find(ctx, req)
		if ok && lock == nil {
			var err error
			if lock, err = lockIssueWorktree(ctx, dirs.State, key); err != nil {
				return failed(err)
			}
			found, ok = g.worktrees.Find(ctx, req)
		}
		if ok && found.Refusal != "" {
			return failed(errors.New(found.Refusal))
		}
		if ok {
			wt, dir = &found, found.StartDir
		} else {
			if lock != nil && lock.created {
				lock.forget()
			}
			lock.release()
			lock = nil
		}
	}
	// A start that fails after it made the worktree removes it, as it removes its prompt file; one that already existed stays.
	abortWorktree := func(err error) model.AgentStarted {
		return failed(g.undoWorktree(ctx, wt, lock, err))
	}
	// A background agent names its starter too: the window half finds the kata Pane to open it beside from the prompt file's name.
	var starter string
	if cmd.Placement == model.AgentTab || cmd.Placement == model.AgentBackground {
		starter = cmd.PaneBlock
	}
	noAddress := agentNoAddress(settings.Command)
	var messaging AgentMessaging
	sender := ""
	if noAddress == "" && cmd.Actor != "" && settings.Name != "" {
		messaging = AgentMessaging{AddressPrefix: cmd.Actor + "/" + settings.Name, ForwardComments: settings.ForwardComments,
			MessageFrom: settings.MessageFrom, Coordinator: cmd.Coordinator, Coordinating: cmd.Coordinating}
		sender = cmd.Actor
	}
	if cmd.Worker != nil {
		messaging.CrunchWorker = cmd.Worker.RunUID + ":" + cmd.Worker.Name
	}
	if cmd.Lead != nil {
		messaging.CrunchRun = cmd.Lead.RunUID
	}
	var prompt string
	switch {
	case cmd.Lead != nil:
		prompt = CrunchLeadPrompt(cmd, sender, messaging.MessageFrom, agent)
	case cmd.Worker != nil:
		prompt = crunchWorkerPrompt(cmd, sender, messaging.MessageFrom)
	default:
		prompt = AgentPrompt(cmd.IssueRef, cmd.IssueTitle, sender, messaging.MessageFrom, teamRole(cmd), wt)
	}
	promptFile, err := writeAgentPrompt(filepath.Join(dirs.State, AgentPromptsFolder), starter, prompt)
	if err != nil {
		return abortWorktree(err)
	}
	abort := func(err error) model.AgentStarted {
		removePrompt(promptFile)
		return abortWorktree(err)
	}
	launch, err := g.adapterFor(agent).prepareStart(ctx, programStart{folder: dirs.State, args: settings.Command[1:], listens: messaging.AddressPrefix != "", lead: cmd.Lead != nil, crunch: cmd.Lead != nil || cmd.Worker != nil, prompt: promptFile})
	if err != nil {
		return abort(err)
	}
	messaging.ExtensionArgs, messaging.Env = launch.args, launch.env
	if route, err = route.withSecretFiles(promptFile); err != nil {
		return abort(err)
	}
	block, err := g.launchAgent(ctx, cmd, dir, AgentCommandLine(settings.Actor, cmd.IssueRef, messaging, route, settings.Command, promptFile))
	if err != nil {
		if agentMayRun(ctx, err) {
			// The agent may run, with no entry to say so: its prompt and secret files and its worktree stay, and the worktree is held so
			// that the cleanup and Shift+W leave it. The person closes the agent by hand.
			return failed(g.keepWorktree(dirs.State, wt, err))
		}
		return abort(err)
	}
	entry := model.AgentEntry{IssueUID: cmd.IssueUID, IssueRef: cmd.IssueRef, ProjectID: cmd.ProjectID, Block: block, StartedAt: g.now().UTC().Truncate(time.Second),
		Teammate: settings.Name, PromptFile: promptFile, PaneBlock: cmd.PaneBlock, Placement: cmd.Placement, Background: cmd.Placement == model.AgentBackground,
		NoAddress: noAddress, Actor: cmd.Actor, Coordinator: cmd.Coordinator, DaemonUID: daemonUID, DaemonName: daemonName}
	if wt != nil {
		entry.Worktree, entry.Branch, entry.Backend = wt.Path, wt.Branch, wt.Backend
		entry.WorktreeCheckout = wt.Checkout
	}
	// An omp agent's entry names no program, as one written before programs were told apart.
	if agent != program.Omp {
		entry.Program = agent
	}
	entry.SessionID = launch.sessionID
	if messaging.AddressPrefix != "" {
		entry.Address = AgentAddress(messaging.AddressPrefix, block)
		entry.MessageFrom = strings.Join(messaging.MessageFrom, ",")
	}
	agentsFile := filepath.Join(dirs.State, AgentsFile)
	if _, err := UpdateAgents(agentsFile, func(list []model.AgentEntry) []model.AgentEntry {
		return append(slices.DeleteFunc(list, func(e model.AgentEntry) bool { return e.Block == block }), entry)
	}); err != nil {
		// An agent without a mapping entry cannot be messaged, focused or closed from the Pane.
		_, closeErr := g.ternOutput(ctx, ternTimeout, CloseBlockArgs(block))
		if closeErr != nil {
			// The agent may run on, in its worktree: its files and the worktree stay, and the worktree is held.
			return failed(launchedError{g.keepWorktree(dirs.State, wt, closeStartError("agent", block, "agents.json could not be written", err, closeErr))})
		}
		return abort(closeStartError("agent", block, "agents.json could not be written", err, closeErr))
	}
	// The entry is written: a removal that looks now finds the worktree in use. An earlier agent's leaving record for it goes, under the
	// lock still, so its failed removals are not counted against this agent's worktree.
	if wt != nil {
		clearLeaving(dirs.State, entry)
	}
	lock.release()
	started := model.AgentStarted{Placement: cmd.Placement, IssueRef: cmd.IssueRef, Entry: entry}
	var notes, problems []string
	// A problem goes on in the drive's sentence about a child, so there it is the reason's first line alone.
	problem := func(what string, err error) {
		notes, problems = append(notes, what+": "+err.Error()), append(problems, what+": "+model.Reason(err))
	}
	// Every agent is pinned, wherever it runs: sleep stops what hears kata for it, so it would miss comments and closes on
	// children and blockers. The kata daemon's calls come after it, since a Pane that quits during them
	// ends the start there.
	if err := g.keepAwake(ctx, block); err != nil {
		err = errors.New(model.Reason(err)) // tern's own words can span lines
		problem("cannot keep it awake, so Tern may put it to sleep while idle", err)
	}
	if wt != nil && wt.BranchRemade {
		if slices.Contains(cmd.RemoteBranches, wt.Branch) {
			notes = append(notes, "new branch here; "+wt.Branch+" also exists on another host")
		} else {
			notes = append(notes, "new branch here; "+wt.Branch+" was not found on this host")
		}
	}
	if published, err := g.publishAgent(ctx, cmd.Workspace, agentDirs{config: dirs.Config, state: dirs.State}, agentsFile, entry); err != nil {
		if notSent(err) {
			return failed(g.rollBackStart(ctx, agentsFile, entry, err))
		}
		problem("cannot publish its agent record", err)
	} else {
		started.Entry = published
	}
	// The branch is recorded after the record is published: a start refused for a switch has then written nothing to roll back, and one
	// refused here is the agent's own daemon's, which stays correct: the branch is kept for that daemon.
	if wt != nil && wt.Branch != cmd.WorkBranch {
		if err := g.recordBranch(ctx, issue, wt.Branch); err != nil {
			// A branch the agent's daemon did not take is kept for it and written when the Pane is next on it; an agent that has no
			// daemon to keep it for says so.
			held := daemonUID != "" && branchRetryable(err) && g.holdBranch(model.PendingBranch{DaemonUID: daemonUID, DaemonName: daemonName, ProjectID: cmd.ProjectID,
				IssueUID: cmd.IssueUID, Actor: cmd.Actor, Branch: wt.Branch, Was: cmd.WorkBranch}) == nil
			if held {
				notes = append(notes, "could not record its branch yet; it is written when the daemon answers")
			} else {
				problem("cannot record its branch", err)
			}
		}
	}
	if entry.Background {
		if err := g.nameHiddenTab(ctx, block, cmd.IssueRef); err != nil {
			problem("cannot name its tab", errors.New(model.Reason(err)))
		}
	}
	if wt != nil && wt.OvnfsName != "" {
		notes = append(notes, ovnfsNote(*wt))
	}
	started.Note, started.Problem = strings.Join(notes, "; "), strings.Join(problems, "; ")
	return started
}

// rollBackStart undoes a start the Pane switched daemons under: the agent's route and tag are the old daemon's, and its record could not
// be written there, so the agent is closed again and its entry and prompt files go. No record was written, so none is held for a
// removal. The Issue's worktree stays, as it does for any agent that exits. cause is the refusal, which the answer carries as not
// sent; when the block cannot be closed the agent runs on, and the error says so instead.
func (g *Gateway) rollBackStart(ctx context.Context, agentsFile string, entry model.AgentEntry, cause error) error {
	if _, err := g.ternOnBlock(ctx, entry.Block, CloseBlockArgs(entry.Block)); err != nil {
		return launchedError{fmt.Errorf("the Pane switched daemons while the agent started in block %s, and the block could not be closed (%w): close block %s by hand", entry.Block, err, entry.Block)}
	}
	_, _ = UpdateAgents(agentsFile, func(list []model.AgentEntry) []model.AgentEntry {
		return slices.DeleteFunc(list, func(e model.AgentEntry) bool { return e.Block == entry.Block })
	})
	removePrompt(entry.PromptFile)
	return cause
}

// launchedError is the error of a start whose agent runs but whose block is not known: nothing the agent uses (its prompt and secret
// files, its worktree) may be taken away, and the person closes it by hand. startAgent keeps both and holds the worktree.
type launchedError struct{ error }

func (e launchedError) Unwrap() error { return e.error }

// notLaunchedError is the error of a start that failed before it asked tern to launch anything (the listing of the hidden session ran
// out of time): no agent runs, whatever the error says.
type notLaunchedError struct{ error }

func (e notLaunchedError) Unwrap() error { return e.error }

// agentMayRun says a failed launch may have left an agent running in a block: tern did not name the block, or did not answer in time, or
// the start was cancelled while tern ran. A start that failed before it launched anything left none.
func agentMayRun(ctx context.Context, err error) bool {
	if _, before := errors.AsType[notLaunchedError](err); before {
		return false
	}
	_, launched := errors.AsType[launchedError](err)
	return launched || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil
}

// keepWorktree marks the worktree the start used (when it used one) as held, since an agent may run in it with no entry, and says so in
// err.
func (g *Gateway) keepWorktree(state string, wt *worktree.Result, err error) error {
	if wt == nil {
		return err
	}
	if holdErr := g.holdWorktree(state, wt.Path); holdErr != nil {
		return fmt.Errorf("%w (and the worktree %s could not be marked as in use: %w)", err, wt.Path, holdErr)
	}
	return err
}

func (g *Gateway) launchAgent(ctx context.Context, cmd model.StartAgent, dir string, line []string) (string, error) {
	var out []byte
	var err error
	switch cmd.Placement {
	case model.AgentTab:
		out, err = g.ternOutput(ctx, ternTimeout, AgentTabArgs(dir, line))
	case model.AgentBackground:
		out, err = g.startBackground(ctx, dir, line)
	default:
		out, err = g.ternOutput(ctx, ternTimeout, AgentSplitArgs(cmd.PaneBlock, dir, line))
	}
	if err != nil {
		return "", err
	}
	block, err := ParseTernBlock(out)
	if err != nil {
		return "", launchedError{fmt.Errorf("the agent started but tern did not name its block, so it was not closed: %w", err)}
	}
	return block, nil
}

// crunchAgentConfig is the omp config overlay of an agent a Crunch run started. omp turns a question in the text of an answer into a
// form of its own that has no time limit and holds messages back until somebody types, so that is off.
const crunchAgentConfig = "features:\n  yieldToAsk: \"off\"\n"

// crunchLeadConfig is that of its lead: a question it puts to the person also closes by itself after ten minutes, so that an
// unattended run goes on.
const crunchLeadConfig = "ask:\n  timeout: 600\n" + crunchAgentConfig

// writeCrunchConfig puts the overlay of a run's lead, or of its other agents, in folder and returns its absolute path, as
// ompext.Install does with the extension.
func writeCrunchConfig(folder string, lead bool) (string, error) {
	name, config := "crunch-agent.yml", crunchAgentConfig
	if lead {
		name, config = "crunch-lead.yml", crunchLeadConfig
	}
	path, err := filepath.Abs(filepath.Join(folder, name))
	if err != nil {
		return "", err
	}
	if held, err := os.ReadFile(path); err == nil && string(held) == config {
		return path, nil
	}
	if err := atomicfile.Write(path, []byte(config), atomicfile.Options{Mode: 0o600, DirMode: 0o700}); err != nil {
		return "", err
	}
	return path, nil
}

// shortIDOf is the short id of a qualified ref, `project#short`; a ref with no '#' is its own.
func shortIDOf(ref string) string {
	_, short, found := strings.Cut(ref, "#")
	if !found {
		return ref
	}
	return short
}

// branchRetryable says a branch write failed in a way another try may mend: refused as not sent, or the daemon was not reached or failed
// (no answer, or a 5xx). A refusal the daemon answered with a 4xx is permanent: its note stands.
func branchRetryable(err error) bool {
	status := statusOf(err)
	return notSent(err) || status == 0 || status >= http.StatusInternalServerError
}

// recordBranch writes the Issue's work.branch through the metadata patch the Agent records use. A failure is the caller's note, not a refusal:
// the next start finds the worktree by the branch's derived name.
func (g *Gateway) recordBranch(ctx context.Context, w issueWorktree, branch string) error {
	return g.withDaemon(ctx, w.workspace, func(c *Client) error {
		return c.patchRecords(ctx, w.projectID, w.issueUID, w.actor, map[string]any{model.WorkBranchKey: branch})
	})
}

// closeStartError is the error of a start whose agent could not be recorded: closeErr is the result of closing its block, which keeps
// an agent the Pane cannot reach from running, and a retry from starting a second one.
func closeStartError(who, block, failure string, cause, closeErr error) error {
	if closeErr != nil {
		return fmt.Errorf("the %s started in block %s but %s (%w), and the block could not be closed (%w): close block %s by hand", who, block, failure, cause, closeErr, block)
	}
	return fmt.Errorf("the %s was stopped because %s: %w", who, failure, cause)
}

// retireAgents removes the prompt files of entries that left agents.json, clears what is left at their Agent address (nobody reads
// it again) and removes their records. A record that stays (daemon unreachable) is removed by the next reconcile, which removes every record of
// this host with no entry; the removal of an agent of another daemon is kept for it, and the error is that keeping failing.
//
// Then, for each Issue worktree of an entry whose lock the caller holds (locks, which includes entries another Pane's write dropped
// first) that no entry of agents.json uses (read again under the lock), it removes the worktree when it is clean and merged, and lets the
// locks go. A worktree that stays or whose removal fails is a leftover on the Agent card, never the caller's failure.
func (g *Gateway) retireAgents(ctx context.Context, gone []model.AgentEntry, locks leavingLocks) error {
	for _, e := range gone {
		removePrompt(e.PromptFile)
	}
	// A worktree goes before its agents' records do, so a Pane that reads the card's worktree line after the records are gone finds the
	// worktree's final state (the removal and that read take the same lock).
	g.removeFinishedWorktrees(ctx, locks)
	locks.release()
	return g.removeAgentRecordsOf(ctx, gone)
}

// startBackground starts the agent in the hidden session: a new tab when `tern ls --json` lists the session, a new session when
// not, and a new tab after all when a failed new session leaves `tern ls --json` listing it (another Pane made it in between).
func (g *Gateway) startBackground(ctx context.Context, dir string, line []string) ([]byte, error) {
	listing, err := g.ternWindowLs(ctx)
	if err != nil {
		return nil, notLaunchedError{err}
	}
	launch := func(exists bool) ([]byte, error) {
		return g.ternOutput(ctx, ternTimeout, agentNewArgs(exists, launchArgs(dir, line)...))
	}
	if exists, _ := hiddenSession(listing); exists {
		return launch(true)
	}
	out, err := launch(false)
	if err == nil {
		return out, nil
	}
	if again, lsErr := g.ternWindowLs(ctx); lsErr == nil {
		if exists, _ := hiddenSession(again); exists {
			return launch(true)
		}
	}
	return out, err
}

// inOtherWindowError adds to a failed placement that the agent is in another Tern window: `tern move` places a block beside
// another of its own window only, so the Pane cannot do it from here, and Tern's words alone say no block is called so.
func inOtherWindowError(err error) error {
	return fmt.Errorf("the agent is in another Tern window, so it cannot be placed from this one (focus it there, or use Move pane to window): %w", err)
}

// The open flag is read from agents.json as it stands now.
func (g *Gateway) setAgentOpenFlag(cmd model.SetAgentOpen) model.AgentOpenSet {
	out := model.AgentOpenSet{Block: cmd.Block, Open: cmd.Open, Background: cmd.Background}
	file, err := g.agentsFile()
	if err != nil {
		out.Err = err
		return out
	}
	_, out.Err = UpdateAgents(file, func(list []model.AgentEntry) []model.AgentEntry {
		for i := range list {
			if list[i].Block == cmd.Block {
				list[i].Open = cmd.Open
				list[i].Background = list[i].Background || cmd.Background
			}
		}
		return list
	})
	return out
}

// errStaysParked is showOrPlace's answer for a parked block it was not to take out.
var errStaysParked = errors.New("the agent stays parked")

// showOrPlace runs act, which is a focus of block or a move of it right of another. Tern does neither to a parked block, and looks
// for a block in the Pane's window only. The person may park the block or bring it back at any moment, so nothing listed earlier
// decides what follows a refusal: the windows are asked where the block is then. A parked block is unparked only with takeOut; a
// focus reaches another window, a move does not. parkedBy names the session that had parked a block `tern unpark` took out, which is
// where the block sits since; a block the window's plugin took out sits in a tab in view.
func (g *Gateway) showOrPlace(ctx context.Context, block string, act []string, takeOut bool) (parkedBy string, err error) {
	run := func(args []string) error {
		_, err := g.ternOutput(ctx, ternTimeout, args)
		return err
	}
	if err = run(act); err == nil {
		return "", nil
	}
	held, ok := g.windowOf(ctx, block)
	if !ok {
		return "", err
	}
	parked := slices.Contains(held.parked, block)
	if parked && !takeOut {
		return "", errStaysParked
	}
	focus := act[0] == "focus"
	var window []string
	if !held.own {
		if !focus {
			return "", inOtherWindowError(err)
		}
		window = []string{"--window", held.window}
		act = append(act, window...)
	}
	if !parked {
		return "", run(act)
	}
	if unparkErr := run(append(UnparkArgs(block, focus), window...)); unparkErr != nil {
		// Tern also refuses to unpark a block the person has brought back since the listing.
		if run(act) == nil {
			return "", nil
		}
		asked, askErr := g.askWindowToUnpark(ctx, block, window)
		unparkErr = errors.Join(unparkErr, askErr)
		if !asked {
			return "", unparkError(unparkErr)
		}
		deadline := time.Now()
		if askErr == nil {
			deadline = deadline.Add(windowActLimit)
		}
		// Also after a failed open, once: the window may have done it and its answer got lost.
		for {
			if err = run(act); err == nil {
				return "", nil
			}
			if ctx.Err() != nil || !time.Now().Before(deadline) {
				break
			}
			time.Sleep(windowActInterval)
		}
		// Back in a tab, the agent is where the window put it, and what failed is the act.
		if held, ok := g.windowOf(ctx, block); ok && !slices.Contains(held.parked, block) {
			return "", err
		}
		return "", unparkError(unparkErr)
	}
	for _, s := range held.sessions {
		if slices.Contains(s.parked, block) {
			parkedBy = s.name
		}
	}
	// An unpark that does not pass --no-focus has shown the block already.
	if focus {
		return parkedBy, nil
	}
	return parkedBy, run(act)
}

func (g *Gateway) openAgent(ctx context.Context, cmd model.OpenAgent) model.AgentPlaced {
	if _, err := g.showOrPlace(ctx, cmd.Block, MoveRightOfArgs(cmd.Block, cmd.PaneBlock), true); err != nil {
		return model.AgentPlaced{Block: cmd.Block, Err: err}
	}
	if err := g.setAgentOpenFlag(model.SetAgentOpen{Block: cmd.Block, Open: true}).Err; err != nil {
		return model.AgentPlaced{Block: cmd.Block, Err: fmt.Errorf("the agent moved but agents.json could not be written: %w", err)}
	}
	return model.AgentPlaced{Block: cmd.Block, Moved: true, Open: true}
}

// sendAgentBack moves an agent in view (or an open background agent) into a tab of the hidden session and clears its open flag and marks it a background agent. It goes right of a block
// the session still holds and then into a tab of its own; with none left it goes beside a shell opened for the purpose, which is
// closed again. The tab is named last, for Tern drops a tab's name when its block moves. A parked agent is taken out only when the
// person asked for the move: one that goes back by itself stays where the person parked it, in any window, which is no failure and
// makes no shell.
func (g *Gateway) sendAgentBack(ctx context.Context, cmd model.SendAgentBack) model.AgentPlaced {
	failed := func(err error) model.AgentPlaced { return model.AgentPlaced{Block: cmd.Block, Back: true, Err: err} }
	stays := model.AgentPlaced{Block: cmd.Block, Back: true}
	listing, err := g.ternWindowLs(ctx)
	if err != nil {
		return failed(err)
	}
	if !cmd.Asked && slices.Contains(listing.parked, cmd.Block) {
		return stays
	}
	exists, blocks := hiddenSession(listing)
	blocks = slices.DeleteFunc(blocks, func(b string) bool { return b == cmd.Block })
	step := func(args []string) error {
		_, err := g.ternOutput(ctx, ternTimeout, args)
		return err
	}
	// hidden answers for a block that has left the view and sits in the hidden session, whatever step failed after: the entry is
	// written with the move, so agents.json, the badge and the card say where the block is, and err still reaches the Pane.
	hidden := func(stepErr error) model.AgentPlaced {
		placed := model.AgentPlaced{Block: cmd.Block, Back: true, Moved: true, Err: stepErr}
		if err := g.setAgentOpenFlag(model.SetAgentOpen{Block: cmd.Block, Background: true}).Err; err != nil {
			placed.Err = errors.Join(stepErr, fmt.Errorf("the agent moved but agents.json could not be written: %w", err))
		}
		return placed
	}
	// unmoved answers for a move that did not happen. A block unparked into the hidden session, which had parked it, sits there all
	// the same.
	unmoved := func(parkedBy string, err error) model.AgentPlaced {
		switch {
		case errors.Is(err, errStaysParked):
			return stays
		case parkedBy == model.AgentSession:
			return hidden(err)
		}
		return failed(err)
	}
	if len(blocks) > 0 {
		if parkedBy, err := g.showOrPlace(ctx, cmd.Block, MoveRightOfArgs(cmd.Block, blocks[0]), cmd.Asked); err != nil {
			return unmoved(parkedBy, err)
		}
		if err := step(MoveNewTabArgs(cmd.Block)); err != nil {
			return hidden(err)
		}
	} else {
		// An agent the Pane's window does not list may be parked in another one, so the others are asked before anything is made
		// for it. When they cannot be listed it stays as well: no move reaches a block outside the Pane's window.
		if !cmd.Asked && !listing.holds(cmd.Block) {
			others, err := g.otherWindowListings(ctx)
			if err != nil || slices.ContainsFunc(others, func(l windowListing) bool { return slices.Contains(l.parked, cmd.Block) }) {
				return stays
			}
		}
		// A shell (no command) holds the place of an agent that goes back to a session with no block left.
		out, err := g.ternOutput(ctx, ternTimeout, agentNewArgs(exists, "--json"))
		if err != nil {
			return failed(err)
		}
		shell, err := ParseTernBlock(out)
		if err != nil {
			return failed(err)
		}
		if parkedBy, err := g.showOrPlace(ctx, cmd.Block, MoveRightOfArgs(cmd.Block, shell), cmd.Asked); err != nil {
			_ = step(CloseBlockArgs(shell))
			return unmoved(parkedBy, err)
		}
		if err := step(CloseBlockArgs(shell)); err != nil {
			return hidden(err)
		}
	}
	placed := hidden(nil)
	if placed.Err != nil {
		return placed
	}
	if err := g.nameHiddenTab(ctx, cmd.Block, cmd.IssueRef); err != nil {
		placed.Err = fmt.Errorf("cannot name its tab: %w", err)
	}
	return placed
}

// closeAgent closes the agent's block with `tern close`, then drops its entry and prompt file from agents.json as it stands now.
// When tern fails the entry stays, and so does an agent whose entry reads open now (another Pane opened it since this one decided)
// or is no background agent (this Pane asks about a split or tab agent, which another Pane may have sent to the background).
func (g *Gateway) closeAgent(ctx context.Context, cmd model.CloseAgent) model.AgentClosed {
	file, err := g.agentsFile()
	if err != nil {
		return model.AgentClosed{Block: cmd.Block, Err: fmt.Errorf("cannot tell whether the agent is a background agent: %w", err)}
	}
	list, err := ReadAgents(file)
	if err != nil {
		return model.AgentClosed{Block: cmd.Block, Err: fmt.Errorf("cannot tell whether the agent is a background agent: %w", err)}
	}
	// An agent with no entry in the block is not there: its line was run in another shell, and this block may be the person's.
	if i := slices.IndexFunc(list, func(e model.AgentEntry) bool { return e.Block == cmd.Block && e.PromptFile == cmd.PromptFile }); i < 0 || list[i].Open || !list[i].Background {
		return model.AgentClosed{Block: cmd.Block, Agents: list, Kept: true}
	}
	agents, err := g.closeAndForget(ctx, file, cmd.Block)
	if err != nil {
		return model.AgentClosed{Block: cmd.Block, Err: err}
	}
	return model.AgentClosed{Block: cmd.Block, Agents: agents}
}

func (g *Gateway) closeAndForget(ctx context.Context, file, block string) ([]model.AgentEntry, error) {
	if _, err := g.ternOnBlock(ctx, block, CloseBlockArgs(block)); err != nil {
		return nil, err
	}
	// The locks of the worktrees the entry leaves are taken before the write that drops it (see leavingLocks).
	var leaving []model.AgentEntry
	if list, err := ReadAgents(file); err == nil {
		leaving = slices.DeleteFunc(list, func(e model.AgentEntry) bool { return e.Block != block })
	}
	locks := g.lockLeaving(ctx, leaving)
	defer locks.release()
	var gone []model.AgentEntry
	kept, err := g.dropEntries(ctx, file, leaving, func(list []model.AgentEntry) ([]model.AgentEntry, []model.AgentEntry) {
		var dropped []model.AgentEntry
		list = slices.DeleteFunc(list, func(e model.AgentEntry) bool {
			if e.Block != block {
				return false
			}
			dropped = append(dropped, e)
			return true
		})
		return list, dropped
	}, &gone)
	if err != nil {
		return nil, fmt.Errorf("the block closed but agents.json could not be written: %w", err)
	}
	if err := g.retireAgents(ctx, gone, locks); err != nil {
		return kept, fmt.Errorf("the block closed but the removal of its agent record could not be kept for its daemon: %w", err)
	}
	return kept, nil
}

// stopAgent is the Agent card's Stop: it reads agents.json again, so an agent another Pane started or moved is stopped as it now
// stands, then closes the block and forgets the entry. Any Pane may stop any mapped agent; the rule that only the starting Pane
// closes a finished Background agent by itself is closeAgent's.
func (g *Gateway) stopAgent(ctx context.Context, cmd model.StopAgent) model.AgentStopped {
	file, err := g.agentsFile()
	if err != nil {
		return model.AgentStopped{Block: cmd.Block, Err: err}
	}
	list, err := ReadAgents(file)
	if err != nil {
		return model.AgentStopped{Block: cmd.Block, Err: err}
	}
	i := slices.IndexFunc(list, func(e model.AgentEntry) bool {
		return e.Block == cmd.Block && (cmd.PromptFile == "" || e.PromptFile == cmd.PromptFile)
	})
	if i < 0 {
		return model.AgentStopped{Block: cmd.Block, Agents: list, Gone: true, PromptFile: cmd.PromptFile, Connection: cmd.Connection}
	}
	stopped := list[i]
	agents, err := g.closeAndForget(withConnection(ctx, cmd.Connection), file, cmd.Block)
	if err != nil {
		return model.AgentStopped{Block: cmd.Block, Err: err}
	}
	// The Pane decides, from its own view of the daemons, whether the hand-off is written now or kept for the agent's daemon; the
	// Gateway keeps it exactly when asked to, so the two never both write it or both leave it.
	// A stop whose connection was left meanwhile holds it too: the Pane builds none for an answer of an older connection.
	hold := cmd.HoldHandOff || g.checkConnection(withConnection(ctx, cmd.Connection)) != nil
	if hold && stopped.DaemonUID != "" && stopped.ProjectID != 0 && stopped.IssueUID != "" {
		if err := g.holdHandOff(model.PendingHandOff{DaemonUID: stopped.DaemonUID, DaemonName: stopped.DaemonName, ProjectID: stopped.ProjectID, IssueUID: stopped.IssueUID,
			Block: stopped.Block, Actor: stopped.Actor, StoppedAt: g.now().UTC().Truncate(time.Second)}); err != nil {
			return model.AgentStopped{Block: cmd.Block, Agents: agents, HoldHandOff: hold, Connection: cmd.Connection, Err: fmt.Errorf("the agent stopped but its hand-off to a person could not be kept for its daemon: %w", err)}
		}
	}
	return model.AgentStopped{Block: cmd.Block, Agents: agents, HoldHandOff: hold, Connection: cmd.Connection}
}

// PaneTitle is the title that identifies a kata Pane to the window half (window.luau); the Pane writes it at startup.
const PaneTitle = "tern-kata"

// FallbackTitle is the title tern-kata writes before it hands its Pane to `kata tui`, so the window half (panewatch.luau
// FALLBACK_TITLE, the same text) tells the fallback, which never draws a tern-kata surface, from a tern-kata that has not drawn yet.
const FallbackTitle = "kata tui"

// interruptAgent ends the agent's current turn the way its program is interrupted.
func (g *Gateway) interruptAgent(ctx context.Context, cmd model.InterruptAgent) model.AgentInterrupted {
	return model.AgentInterrupted{Block: cmd.Block, Err: g.adapterFor(cmd.Program).interrupt(ctx, cmd.Block)}
}

// AgentPromptName is the pattern of a prompt file's name for os.CreateTemp. A tab's or background agent carries the block id of the kata Pane
// that started it (`prompt-<block>-<random>.md`), which the plugin's window half reads from the new tab's command line to put
// the tab right of the Pane's, or to open a background agent beside it; a split agent, or a Pane that cannot name its block, gets `prompt-<random>.md`. A block that
// is not all digits is left out, so the name stays one the window half parses.
func AgentPromptName(starter string) string {
	if !blockID(starter) {
		return "prompt-*.md"
	}
	return "prompt-" + starter + "-*.md"
}

func writeAgentPrompt(folder, starter, text string) (string, error) {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(folder, AgentPromptName(starter))
	if err != nil {
		return "", err
	}
	name := f.Name()
	if _, err := f.WriteString(text); err != nil {
		f.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

// refreshAgents reads agents.json again, so an agent another kata Pane started is in the answer. The blocks in cmd.Suspects were
// listed by some relay and are missing from the latest: an entry of theirs goes, with its prompt file, only when `tern ls --json`
// does not list the block, and an entry whose starting Pane is not a live block is adopted by cmd.PaneBlock (reconcileAgents).
// Tern's answer is cached for liveBlocksMaxAge, so a stream of relays costs few `tern ls`. When tern cannot be asked the file is
// returned as it is.
func (g *Gateway) refreshAgents(ctx context.Context, cmd model.RefreshAgents) model.AgentsRefreshed {
	file, err := g.agentsFile()
	if err != nil {
		return model.AgentsRefreshed{Seq: cmd.Seq, Err: err}
	}
	agents, _, _, err := g.reconcileAgents(ctx, file, cmd.PaneBlock, false, func(block string) bool { return slices.Contains(cmd.Suspects, block) })
	return model.AgentsRefreshed{Seq: cmd.Seq, Agents: agents, Err: err}
}

// focusAgent shows the agent's block, taking it out if it is parked.
func (g *Gateway) focusAgent(ctx context.Context, cmd model.FocusAgent) model.AgentFocused {
	_, err := g.showOrPlace(ctx, cmd.Block, []string{"focus", cmd.Block}, true)
	return model.AgentFocused{Err: err}
}

// ovnfsNote tells where the merge of an agent in a worktree lands when the Issue's checkout is an ovnfs checkout; the folder is left out when ovnfs could not name it.
func ovnfsNote(wt worktree.Result) string {
	note := "the merge lands in ovnfs checkout " + wt.OvnfsName
	if wt.OvnfsFolder != "" {
		note += "; " + codeSpan("ovnfs land "+wt.OvnfsName) + " brings it to " + codeSpan(wt.OvnfsFolder)
	}
	return note
}
