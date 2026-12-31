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
	// waits says that the lead's session file shows a wait inside a turn, and form that it is for the person; told and
	// toldForm are what the run was last told, at said.
	waits, form    bool
	told, toldForm bool
	said           time.Time
	// over is the report of how the lead's last turn ended.
	over turnReport
}

// rolloutSeen is what was last read of one session file and reported of it.
type rolloutSeen struct {
	// name is who the file's activity is reported as, "" for nobody; agent is whose its errors are, "" for the lead's own.
	name, agent   string
	written, sent time.Time
	pending       bool
	// failed is the report of a turn's error.
	failed turnReport
}

// turnReport is one report about a turn: done is the turn reported or given up on; tries counts the reports of the turn
// trying, and retry is when the next is due, zero for none.
type turnReport struct {
	done, trying string
	tries        int
	retry        time.Time
}

func (r *turnReport) due(now time.Time) bool { return !r.retry.IsZero() && !now.Before(r.retry) }

// send reports turn once, trying again after reportWaits while that fails. turn is "" when the session file shows nothing
// to report any more, which ends the tries.
func (r *turnReport) send(turn string, now time.Time, report func() error) {
	if turn == "" || turn == r.done {
		r.retry = time.Time{}
		return
	}
	if turn != r.trying {
		r.trying, r.tries, r.retry = turn, 0, time.Time{}
	}
	if now.Before(r.retry) {
		return
	}
	r.tries++
	if report() == nil || r.tries > len(reportWaits) {
		r.done, r.retry = turn, time.Time{}
	} else {
		r.retry = now.Add(reportWaits[r.tries-1])
	}
}

// reportWaits are the waits before each further try to make one report about a turn: what refuses it at once may not a little
// later, and a run that has ended refuses it for good.
var reportWaits = []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute}

// earlierRun is how long before the watch's first look a turn may have failed and still be this Codex's.
const earlierRun = 10 * time.Second

// sayWaits tells the run that the lead waits inside a turn, again every minute while it does, and once when it stops. The
// run drops a wait it hears nothing of, so no report here has to arrive.
func (c *Crunch) sayWaits(ctx context.Context, run func(ctx context.Context, name string, args ...string) (string, error), now time.Time) {
	args := []string{"crunch-lead", "waiting"}
	switch {
	case !c.waits && !c.told, c.waits && c.told && c.form == c.toldForm && now.Sub(c.said) < activityEvery:
		return
	case !c.waits:
		args = append(args, "--over")
	case c.form:
		args = append(args, "--form")
	}
	c.told, c.toldForm, c.said = c.waits, c.form, now
	_, _ = run(ctx, c.Bin, args...)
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
		own := c.Worker == "" && rollout == main
		if seen.failed.due(now) || own && c.over.due(now) || !written.Equal(seen.written) {
			calls := openCalls(rollout)
			seen.written, seen.pending = written, len(calls) > 0
			if own {
				// A call left open by a Codex that is gone waits for nothing.
				c.waits, c.form = false, false
				if written.After(c.since) {
					c.waits, c.form = waitsInTurn(calls)
				}
			}
			turn, err := LastTurn(rollout)
			// A turn that ended before this watch began is an earlier run's, also when the file was written since.
			ours := err == nil && written.After(c.since) && (turn.At.IsZero() || turn.At.After(c.since.Add(-earlierRun)))
			if own {
				ended := ""
				if ours && (turn.Event == "task_complete" || turn.Event == "turn_aborted") {
					ended = turn.ID
				}
				c.over.send(ended, now, func() error {
					args := []string{"crunch-lead", "turn-over"}
					if turn.Event == "turn_aborted" || turn.Message != "" {
						args = append(args, "--cut")
					}
					_, err := run(ctx, c.Bin, args...)
					return err
				})
			}
			failed := ""
			if ours && turn.Message != "" {
				failed = turn.ID
			}
			seen.failed.send(failed, now, func() error {
				args := []string{"crunch-lead", "provider-error", "--status", strconv.Itoa(turn.Status), "--message", turn.Message}
				if seen.agent != "" {
					args = append(args, "--agent", seen.agent)
				}
				_, err := run(ctx, c.Bin, args...)
				return err
			})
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
	if c.Worker == "" {
		c.sayWaits(ctx, run, now)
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
