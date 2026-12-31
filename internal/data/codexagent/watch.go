package codexagent

import (
	"bufio"
	"context"
	"os/exec"
	"strconv"
	"time"
)

// Agent is the running Codex agent Watch serves.
type Agent struct {
	// Program is the codex the agent runs, which also queues for it.
	Program string
	// Env is the agent's environment: its Codex home and its kata route.
	Env []string
	// PID is the agent's process, under which its session file is looked for.
	PID        int
	PromptFile string
	// Config is who the agent is to kata; Listens is false for an agent that hears nothing, whose thread is still recorded.
	Config  Config
	Listens bool
	// SaveThread records the thread in the agent's entry; false tries again later.
	SaveThread func(thread string) bool
}

const (
	lookEvery    = time.Second
	commandLimit = 30 * time.Second
	minBackoff   = time.Second
	maxBackoff   = 30 * time.Second
)

// Watch records the agent's thread and delivers what it must hear until ctx ends. It writes nothing to the terminal, which is
// the agent's.
func Watch(ctx context.Context, agent Agent) {
	state := LoadState(agent.PromptFile)
	var outbox []Message
	var follower *Follower
	var lines chan string
	if agent.Listens {
		follower = NewFollower(agent.Config, state.Delivered, time.Now(), func(args ...string) (string, bool) {
			out, err := agent.run(ctx, "kata", args...)
			return out, err == nil
		}, func(m Message) { outbox = append(outbox, m) })
		follower.cursor = state.Cursor
		follower.Read()
		lines = make(chan string)
		go agent.stream(ctx, follower.Cursor(), lines)
	}
	saved := ""
	// look finds the thread, which the agent has only after its first message and changes with /new, and hands on what waits.
	look := func() {
		if thread, rollout := openThread(agent.PID); thread != "" && thread != state.Thread {
			state.Thread, state.Rollout = thread, rollout
			state.save(agent.PromptFile)
		}
		if state.Thread == "" {
			return
		}
		if state.Thread != saved && agent.SaveThread(state.Thread) {
			saved = state.Thread
		}
		for len(outbox) > 0 {
			m := outbox[0]
			// The message is one argument of its own, never a shell's to read. Success means Codex stored it, so only then is
			// its slot remembered as delivered; the slot itself stays until the agent, having read it, clears it.
			if _, err := agent.run(ctx, agent.Program, "queue", "--thread="+state.Thread, "--message="+m.Text); err != nil {
				return
			}
			outbox = outbox[1:]
			if m.Ref != "" {
				state.Delivered[m.Ref] = m.Record
				state.save(agent.PromptFile)
			}
		}
		// The cursor moves only with nothing waiting, so that a killed agent reads again what was never queued.
		if follower != nil && follower.Cursor() != state.Cursor {
			state.Cursor = follower.Cursor()
			state.save(agent.PromptFile)
		}
	}
	tick := time.NewTicker(lookEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case line := <-lines:
			// An empty line says the stream was started again, and what happened in between is read.
			if line == "" {
				follower.Read()
			} else {
				follower.Line(line)
			}
		case <-tick.C:
			look()
		}
	}
}

// run runs one command of at most commandLimit with the agent's environment and returns its output.
func (a Agent) run(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, commandLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = a.Env
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	return string(out), err
}

// stream sends the lines of `kata events --tail` from after cursor, starting it again with backoff when it ends.
func (a Agent) stream(ctx context.Context, cursor int64, lines chan<- string) {
	backoff := minBackoff
	for first := true; ; first = false {
		args := []string{"events", "--tail", "--json", "--all"}
		if cursor > 0 {
			args = append(args, "--last-event-id", strconv.FormatInt(cursor, 10))
		}
		cmd := exec.CommandContext(ctx, "kata", args...)
		cmd.Env = a.Env
		cmd.WaitDelay = time.Second
		out, err := cmd.StdoutPipe()
		if err == nil && cmd.Start() == nil {
			if !first && !send(ctx, lines, "") {
				return
			}
			r := bufio.NewReader(out)
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					break
				}
				if m := eventIDPattern.FindStringSubmatch(line); m != nil {
					if id, err := strconv.ParseInt(m[1], 10, 64); err == nil {
						cursor, backoff = max(cursor, id), minBackoff
					}
				}
				if len(line) > 1 && !send(ctx, lines, line) {
					break
				}
			}
			_ = cmd.Wait()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func send(ctx context.Context, lines chan<- string, line string) bool {
	select {
	case lines <- line:
		return true
	case <-ctx.Done():
		return false
	}
}
