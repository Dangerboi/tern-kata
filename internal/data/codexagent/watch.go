package codexagent

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Agent is the running Codex agent Watch serves.
type Agent struct {
	// Program is the codex the agent runs, which also queues for it.
	Program string
	// Args are the arguments of the line Codex was started with.
	Args []string
	// Env is the agent's environment: its Codex home and its kata route.
	Env []string
	// PID is the agent's process, under which its session file is looked for.
	PID        int
	PromptFile string
	// Config is who the agent is to kata; Listens is false for an agent that hears nothing, whose thread is still recorded.
	Config  Config
	Listens bool
	// Crunch is set for the lead and the full agents of a Crunch run.
	Crunch *Crunch
	// SaveThread records the thread in the agent's entry; false tries again later.
	SaveThread func(thread string) bool
}

// retryUnit is doubled for each refused try of a message before its next one.
var retryUnit = time.Second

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
	state.continues(agent.Args)
	var follower *Follower
	var lines chan string
	if agent.Listens {
		follower = NewFollower(agent.Config, state.Delivered, time.Now(), func(args ...string) (string, bool) {
			out, err := agent.run(ctx, "kata", args...)
			return out, err == nil
		}, func(m Message) { state.Outbox = append(state.Outbox, m) })
		follower.cursor = state.Cursor
		if c := agent.Crunch; c != nil && c.Worker != "" {
			// A replaced lead is learned also while the agent writes nothing to its session file.
			follower.CurrentCoordinator = func() string {
				out, _ := agent.run(ctx, c.Bin, "crunch-lead", "activity", "--agent", c.Worker)
				return strings.TrimSpace(out)
			}
		}
		// What an earlier run left waiting goes first.
		follower.Read()
		lines = make(chan string)
		go agent.stream(ctx, follower.Cursor(), lines)
	}
	// save writes what was heard, what still waits and how far the stream was read, together.
	save := func() {
		if follower != nil {
			state.Cursor, state.Delivered = follower.Cursor(), follower.Delivered()
		}
		state.save(agent.PromptFile)
	}
	save()
	saved := ""
	held := &openings{}
	// look finds the thread, which the agent has only after its first message and changes with /new, and hands on what waits.
	look := func() {
		thread, rollout, open := openThread(agent.PID, agent.Crunch != nil, held)
		if thread != "" && thread != state.Thread {
			state.Thread, state.Rollout = thread, rollout
			save()
		}
		if agent.Crunch != nil {
			// A full agent's lead may be replaced while it runs; the report of its activity answers who leads now.
			if lead := agent.Crunch.look(ctx, agent.run, time.Now(), state.Rollout, open); lead != "" && follower != nil {
				follower.config.Coordinator = lead
			}
		}
		if state.Thread == "" {
			save()
			return
		}
		if state.Thread != saved && agent.SaveThread(state.Thread) {
			saved = state.Thread
		}
		if len(state.Outbox) == 0 {
			save()
			return
		}
		// No new command starts once Codex has ended; the one that runs is waited for.
		for i := 0; i < len(state.Outbox) && ctx.Err() == nil; {
			m := &state.Outbox[i]
			// A slot's message goes only while the slot still holds it: the sender may have cleared or replaced it.
			if follower != nil && m.Ref != "" && follower.Delivered()[m.Ref].Value != m.Value {
				state.Outbox = slices.Delete(state.Outbox, i, i+1)
				save()
				continue
			}
			if !time.Now().Before(m.retryAt) {
				// Success means Codex stored the message; the slot itself stays until the agent, having read it, clears it.
				var err error
				if m.Handed.IsZero() || !agent.arrived(ctx, state.Thread, cmp.Or(rollout, state.Rollout), *m) {
					// Codex may have ended while it was asked: the message stays for the next run.
					if ctx.Err() != nil {
						break
					}
					if m.Handed.IsZero() {
						m.Handed = time.Now().Truncate(time.Millisecond)
						save()
					}
					err = agent.queue(ctx, state.Thread, m.Text)
					// A command that ran to its end and refused stored nothing; one that was cut short may have.
					var exit *exec.ExitError
					if errors.As(err, &exit) && exit.ExitCode() >= 0 {
						m.Handed = time.Time{}
					}
				}
				if errors.Is(err, errUndeliverable) {
					state.Undeliverable++
				}
				if err == nil || errors.Is(err, errUndeliverable) {
					state.Outbox = slices.Delete(state.Outbox, i, i+1)
					save()
					continue
				}
				m.tries++
				m.retryAt = time.Now().Add(min(retryUnit<<min(m.tries, 5), maxBackoff))
				m.refused = reason(err)
			}
			// Order holds while the fault may be Codex's own. After that the message may be what it refuses, and those behind it
			// go past.
			if m.tries < passAfter {
				break
			}
			i++
		}
		state.Refused = ""
		for _, m := range state.Outbox {
			state.Refused = cmp.Or(state.Refused, m.refused)
		}
		save()
	}
	tick := time.NewTicker(lookEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case line := <-lines:
			queued := len(state.Outbox)
			// An empty line says the stream was started again, and what happened in between is read.
			if line == "" {
				follower.Read()
			} else {
				follower.Line(line)
			}
			// What must be told is on disk at once: the stream does not bring a notice a second time.
			if len(state.Outbox) > queued {
				save()
			}
		case <-tick.C:
			look()
		}
	}
}

// passAfter is how many refused tries in a row a message holds the ones behind it for.
const passAfter = 3

// reason is what a failed command said of itself, cut to fit the Agent card.
func reason(err error) string {
	text := err.Error()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if said, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n"); said != "" {
			text = said
		}
	}
	if runes := []rune(text); len(runes) > 120 {
		text = string(runes[:120]) + "…"
	}
	return text
}

// errUndeliverable is a message no command line can carry, so no retry will hand it over.
var errUndeliverable = errors.New("codex cannot be handed this message")

// queue hands Codex one message. It is one argument of its own, never a shell's to read. The command outlives ctx, and a
// terminal's Ctrl+C does not reach it: Codex may have stored the message already, and a command cut short would leave it to be
// queued again on the next run.
func (a Agent) queue(ctx context.Context, thread, text string) error {
	_, err := a.output(context.WithoutCancel(ctx), ownGroup(), a.Program, "queue", "--thread="+thread, "--message="+text)
	if errors.Is(err, syscall.E2BIG) || errors.Is(err, syscall.EINVAL) {
		return errUndeliverable
	}
	return err
}

// run runs one command of at most commandLimit with the agent's environment and returns its output.
func (a Agent) run(ctx context.Context, name string, args ...string) (string, error) {
	return a.output(ctx, nil, name, args...)
}

func (a Agent) output(ctx context.Context, attr *syscall.SysProcAttr, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, commandLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = a.Env
	cmd.SysProcAttr = attr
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
				// A reset's cursor may be lower than what was read; a stream started again from the old one only gets reset again.
				if after, ok := resetAfter(line); ok {
					cursor = after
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

func resetAfter(line string) (int64, bool) {
	if !strings.Contains(line, `"reset_required"`) {
		return 0, false
	}
	event := object(line)
	after, ok := number(event["reset_after_id"])
	return after, ok && event["reset_required"] == true
}

func send(ctx context.Context, lines chan<- string, line string) bool {
	select {
	case lines <- line:
		return true
	case <-ctx.Done():
		return false
	}
}
