package codexagent

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
)

// Crunch is how Watch tells a Crunch run what Codex has no hook for: the activity and the provider errors it finds in the
// session files, with `tern-kata crunch-lead`. A lead's are its subagents' and its own errors; a full agent's are its own and,
// under its name, its subagents'.
type Crunch struct {
	// Bin is the tern-kata that started the agent.
	Bin string
	// Worker is the name the run gave a full agent, "" for the lead.
	Worker string

	since time.Time
	files map[string]*rolloutSeen
	// waits is what the run was last told of the lead waiting inside a turn.
	waits bool
}

// rolloutSeen is what was last read of one session file and reported of it.
type rolloutSeen struct {
	// name is who the file's activity is reported as, "" for nobody; agent is whose its errors are, "" for the lead's own.
	name, agent   string
	written, sent time.Time
	pending       bool
	// failed is the turn whose error was reported or given up on; tries counts the reports of the turn trying.
	failed, trying string
	tries          int
}

// reportTries is how often the report of one turn's error is tried: a run that has ended refuses it for good.
const reportTries = 3

// earlierRun is how long before the watch's first look a turn may have failed and still be this Codex's.
const earlierRun = 10 * time.Second

// sayWaits tells the run when the lead starts or stops waiting inside a turn. A report that fails is made again at the
// next write of its session file.
func (c *Crunch) sayWaits(ctx context.Context, run func(ctx context.Context, name string, args ...string) (string, error), waits bool) {
	// A mark an earlier Codex left goes with the lead's next command.
	if c.waits == waits {
		return
	}
	args := []string{"crunch-lead", "waiting"}
	if !waits {
		args = append(args, "--over")
	}
	if _, err := run(ctx, c.Bin, args...); err == nil {
		c.waits = waits
	}
}

// activityEvery is how often one agent's activity is reported at most, and how long a tool call lasts before it is reported as
// running.
const activityEvery = time.Minute

// look reads the session files open now, main the agent's own conversation. It returns the run's lead's address when a report
// of a full agent's activity answered it, else "".
func (c *Crunch) look(ctx context.Context, run func(ctx context.Context, name string, args ...string) (string, error), now time.Time, main string, open []string) (lead string) {
	if c.files == nil {
		c.files, c.since = map[string]*rolloutSeen{}, now
	}
	if main != "" {
		open = append(open, main)
	}
	for _, rollout := range open {
		seen := c.files[rollout]
		if seen == nil {
			name, agent, known := c.nameOf(rollout, rollout == main)
			if !known {
				continue
			}
			seen = &rolloutSeen{name: name, agent: agent}
			c.files[rollout] = seen
		}
		info, err := os.Stat(rollout)
		if err != nil {
			continue
		}
		written := info.ModTime()
		if !written.Equal(seen.written) {
			calls := openCalls(rollout)
			seen.written, seen.pending = written, len(calls) > 0
			if c.Worker == "" && rollout == main {
				c.sayWaits(ctx, run, waitsInTurn(calls))
			}
			// A turn that failed before this watch began is an earlier run's, also when the file was written since.
			if turn, err := LastTurn(rollout); err == nil && turn.Message != "" && turn.ID != seen.failed && written.After(c.since) &&
				(turn.At.IsZero() || turn.At.After(c.since.Add(-earlierRun))) {
				args := []string{"crunch-lead", "provider-error", "--status", strconv.Itoa(turn.Status), "--message", turn.Message}
				if seen.agent != "" {
					args = append(args, "--agent", seen.agent)
				}
				if turn.ID != seen.trying {
					seen.trying, seen.tries = turn.ID, 0
				}
				seen.tries++
				if _, err := run(ctx, c.Bin, args...); err == nil || seen.tries >= reportTries {
					seen.failed = turn.ID
				} else {
					seen.written = time.Time{}
				}
			}
		}
		running := seen.pending && written.After(c.since) && now.Sub(written) >= activityEvery
		// A write before this watch is an earlier run's.
		if seen.name == "" || !running && !(written.After(seen.sent) && written.After(c.since)) || now.Sub(seen.sent) < activityEvery {
			continue
		}
		seen.sent = now
		args := []string{"crunch-lead", "activity", "--agent", seen.name}
		if running {
			args = append(args, "--running")
		}
		if out, err := run(ctx, c.Bin, args...); err == nil && c.Worker != "" {
			lead = strings.TrimSpace(out)
		}
	}
	return lead
}

// nameOf is who the session file at rollout is reported as, whose its errors are, and whether it is one to look at. A
// lead's subagents for Issues are told by the task name their spawn gave them, `crunch_<id>` for `Crunch-<id>`; its others,
// which explore and check, report only errors, under their task name. Its own conversation has no name. known is false for a
// file whose first line is not there yet.
func (c *Crunch) nameOf(rollout string, main bool) (name, agent string, known bool) {
	if main {
		return c.Worker, c.Worker, true
	}
	f, err := os.Open(rollout)
	if err != nil {
		return "", "", false
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil {
		return "", "", false
	}
	var meta struct {
		Payload struct {
			ID     string          `json:"id"`
			Source json.RawMessage `json:"source"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &meta) != nil {
		return "", "", false
	}
	var source struct {
		Subagent struct {
			Spawn struct {
				Path string `json:"agent_path"`
			} `json:"thread_spawn"`
		} `json:"subagent"`
	}
	// Another conversation, such as one the agent's shell started or one left with /new, is not the run's.
	if json.Unmarshal(meta.Payload.Source, &source) != nil || source.Subagent.Spawn.Path == "" {
		return "", "", false
	}
	task := path.Base(source.Subagent.Spawn.Path)
	if c.Worker != "" {
		return c.Worker + "." + task, c.Worker + "." + task, true
	}
	id, ok := strings.CutPrefix(task, "crunch_")
	if !ok {
		return "", task, true
	}
	name = "Crunch-" + strings.ReplaceAll(id, "_", "-")
	return name, name, true
}
