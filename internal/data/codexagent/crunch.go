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
}

// rolloutSeen is what was last read of one session file and reported of it.
type rolloutSeen struct {
	// name is who the file's activity is reported as, "" for nobody; agent is whose its errors are, "" for the lead's own.
	name, agent   string
	written, sent time.Time
	pending       bool
	failed        string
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
			name, known := c.nameOf(rollout, rollout == main)
			if !known {
				continue
			}
			seen = &rolloutSeen{name: name, agent: name}
			c.files[rollout] = seen
		}
		info, err := os.Stat(rollout)
		if err != nil {
			continue
		}
		written := info.ModTime()
		changed := !written.Equal(seen.written)
		if changed {
			seen.written, seen.pending = written, toolPending(rollout)
			if turn, err := LastTurn(rollout); err == nil && turn.Message != "" && turn.ID != seen.failed && written.After(c.since) {
				args := []string{"crunch-lead", "provider-error", "--status", strconv.Itoa(turn.Status), "--message", turn.Message}
				if seen.agent != "" {
					args = append(args, "--agent", seen.agent)
				}
				if _, err := run(ctx, c.Bin, args...); err == nil {
					seen.failed = turn.ID
				} else {
					seen.written = time.Time{}
				}
			}
		}
		running := seen.pending && now.Sub(written) >= activityEvery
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

// nameOf is who the session file at rollout is reported as, and whether it is one to look at. A lead's subagents are told by
// the task name their spawn gave them, `crunch_<id>` for `Crunch-<id>`; its own conversation has no name. known is false for a
// file whose first line is not there yet.
func (c *Crunch) nameOf(rollout string, main bool) (name string, known bool) {
	if main {
		return c.Worker, true
	}
	f, err := os.Open(rollout)
	if err != nil {
		return "", false
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil {
		return "", false
	}
	var meta struct {
		Payload struct {
			ID     string          `json:"id"`
			Source json.RawMessage `json:"source"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &meta) != nil {
		return "", false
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
		return "", false
	}
	task := path.Base(source.Subagent.Spawn.Path)
	if c.Worker != "" {
		return c.Worker + "." + task, true
	}
	id, ok := strings.CutPrefix(task, "crunch_")
	if !ok {
		return "", false
	}
	return "Crunch-" + strings.ReplaceAll(id, "_", "-"), true
}
