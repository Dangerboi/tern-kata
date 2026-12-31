package codexagent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Codex keeps a subagent's session file and a `codex exec` one open beside the person's conversation.
func TestTheThreadIsTheNewestConversationAPersonSees(t *testing.T) {
	dir := t.TempDir()
	rollout := func(name, id, source string) string {
		path := filepath.Join(dir, name)
		line := `{"type":"session_meta","payload":{"id":"` + id + `","source":` + source + `}}` + "\n"
		if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	thread, _ := newestThread([]string{
		rollout("rollout-2026-01-01T10-00-00-a.jsonl", "first", `"cli"`),
		rollout("rollout-2026-01-01T11-00-00-b.jsonl", "after /new", `"cli"`),
		rollout("rollout-2026-01-01T12-00-00-c.jsonl", "subagent", `{"subagent":{}}`),
		rollout("rollout-2026-01-01T13-00-00-d.jsonl", "nested", `"exec"`),
	}, &openings{})
	if thread != "after /new" {
		t.Fatalf("thread %q", thread)
	}
}

// A message is kept until Codex took it and goes to the thread as one argument.
func TestAQueuedMessageIsKeptUntilCodexTookIt(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the stand-in's thread is found through /proc")
	}
	dir := t.TempDir()
	rollout := filepath.Join(dir, "rollout-2026-01-01T10-00-00-a.jsonl")
	write := func(name, text string, mode os.FileMode) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write(filepath.Base(rollout), `{"type":"session_meta","payload":{"id":"t1","source":"cli"}}`+"\n", 0o600)
	write("kata", `#!/bin/sh
[ "$1" = inbox ] && echo '{"requests":[{"ref":"me","from":"ann","message":"$(touch pwned)"}]}'
[ "$1" = events ] && [ "$2" = --tail ] && sleep 60
exit 0
`, 0o700)
	// The first call is refused.
	codex := write("codex", `#!/bin/sh
cd "$(dirname "$0")"
[ -e refused ] || { touch refused; exit 1; }
printf '%s\n' "$#" "$2" "$3" >queued
`, 0o700)
	held, err := os.Open(rollout)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	prompt := filepath.Join(dir, "prompt-a.md")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	saved := make(chan string, 1)
	go func() {
		defer close(done)
		Watch(ctx, Agent{Program: codex, Env: os.Environ(), PID: os.Getpid(), PromptFile: prompt, Listens: true,
			Config:     Config{Address: "ann/codex-p1", Project: "app", Ref: "app#me"},
			SaveThread: func(id string) bool { saved <- id; return true }})
	}()
	defer func() { cancel(); <-done }()
	for start := time.Now(); queuedFile(dir) != nil; time.Sleep(50 * time.Millisecond) {
		if time.Since(start) > 20*time.Second {
			t.Fatal("never delivered")
		}
	}
	if id := <-saved; id != "t1" {
		t.Errorf("saved thread %q", id)
	}
	queued, err := os.ReadFile(filepath.Join(dir, "queued"))
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(string(queued), "\n"); lines[0] != "3" || lines[1] != "--thread=t1" || !strings.HasPrefix(lines[2], "--message=Message from ann") {
		t.Errorf("codex was called with %q", queued)
	}
	if _, err := os.Stat(filepath.Join(dir, "pwned")); err == nil {
		t.Error("the message was read by a shell")
	}
}

func queuedFile(dir string) error {
	_, err := os.Stat(filepath.Join(dir, "queued"))
	return err
}

// standIn is a Codex with an open thread and a kata that answers from the script answers.
type standIn struct {
	dir, codex, prompt string
	// args are Codex's, which continue the thread t1 unless a test says otherwise; pid holds that thread's file.
	args []string
	pid  int
}

func newStandIn(t *testing.T, kata, codex string) standIn {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the stand-in's thread is found through /proc")
	}
	dir := t.TempDir()
	write := func(name, text string, mode os.FileMode) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	held, err := os.Open(write("rollout-2026-01-01T10-00-00-a.jsonl", `{"type":"session_meta","payload":{"id":"t1","source":"cli"}}`+"\n", 0o600))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held.Close() })
	write("kata", "#!/bin/sh\ncd \"$(dirname \"$0\")\"\n"+kata, 0o700)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return standIn{dir: dir, codex: write("codex", "#!/bin/sh\ncd \"$(dirname \"$0\")\"\n"+codex, 0o700), prompt: write("prompt-a.md", "", 0o600),
		args: []string{"resume", "t1"}, pid: os.Getpid()}
}

// watch runs Watch until done says so.
func (s standIn) watch(t *testing.T, done func(State) bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		Watch(ctx, Agent{Program: s.codex, Args: s.args, Env: os.Environ(), PID: s.pid, PromptFile: s.prompt, Listens: true,
			Config:     Config{Address: "ann/codex-p1", Project: "app", Ref: "app#me", Coordinating: true},
			SaveThread: func(string) bool { return true }})
	}()
	defer func() { cancel(); <-ended }()
	for start := time.Now(); !done(LoadState(s.prompt)); time.Sleep(50 * time.Millisecond) {
		if time.Since(start) > 20*time.Second {
			t.Fatalf("gave up with state %+v", LoadState(s.prompt))
		}
	}
}

func (s standIn) queued() string {
	b, _ := os.ReadFile(filepath.Join(s.dir, "queued"))
	return string(b)
}

// A message no command line can carry is set aside and counted, and the one behind it still arrives.
func TestAMessageCodexCannotBeHandedDoesNotBlockTheNext(t *testing.T) {
	s := newStandIn(t, `[ "$1" = events ] && [ "$2" = --tail ] && sleep 60
exit 0
`, `printf '%s\n' "$3" >>queued
`)
	State{Thread: "t1", Outbox: []Message{{Text: "bad\x00byte"}, {Text: strings.Repeat("x", 200<<10)}, {Text: "behind"}}}.save(s.prompt)
	s.watch(t, func(state State) bool { return len(state.Outbox) == 0 })
	if state := LoadState(s.prompt); state.Undeliverable != 2 || s.queued() != "--message=behind\n" {
		t.Errorf("set aside %d, queued %q", state.Undeliverable, s.queued())
	}
}

// What was heard and not yet taken by Codex is told by the next run, except a slot's message the Issue has since dropped.
func TestWhatCodexHadNotTakenSurvivesARestart(t *testing.T) {
	s := newStandIn(t, `[ "$1" = events ] && [ "$2" = --tail ] && sleep 60
[ "$1" = inbox ] && echo '{"requests":[]}'
exit 0
`, `[ -e up ] || exit 1
printf '%s\n' "$3" >>queued
`)
	State{Thread: "t1", Delivered: map[string]Record{"app#me": {EventID: 4, Value: "v"}},
		Outbox: []Message{{Text: "app#k1 closed"}, {Text: "withdrawn", Ref: "app#me", Value: "v"}}}.save(s.prompt)
	if err := os.WriteFile(filepath.Join(s.dir, "up"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s.watch(t, func(state State) bool { return len(state.Outbox) == 0 })
	if s.queued() != "--message=app#k1 closed\n" {
		t.Errorf("queued %q", s.queued())
	}
}

// A notice Codex refuses to take is written down at once, so that a run that ends then has not lost it.
func TestANoticeCodexRefusesIsKept(t *testing.T) {
	s := newStandIn(t, `case "$1 $2" in
"events --tail") sleep 1; echo '{"event_id":9,"type":"issue.commented","project_name":"app","issue_short_id":"k1","created_at":"2999-01-01T00:00:00Z","payload":{"comment_uid":"U","author":"ann","body":"done"}}'; sleep 60 ;;
"show app#me") echo '{"children":[{"qualified_id":"app#k1","status":"open"}]}' ;;
"events --after") echo '{"reset_required":true}' ;;
esac
exit 0
`, `exit 1
`)
	s.watch(t, func(state State) bool {
		return state.Cursor == 9 && len(state.Outbox) == 1 && strings.Contains(state.Outbox[0].Text, "done")
	})
}

// A stream that was reset goes on from the reset's id, however low.
func TestAResetStartsTheStreamAgainFromItsID(t *testing.T) {
	s := newStandIn(t, `[ "$1 $2" = "events --tail" ] || exit 0
echo "$*" >>streams
if [ ! -e reset ]; then
  touch reset
  echo '{"reset_required":true,"reset_after_id":3}'
else
  sleep 60
fi
`, `exit 0
`)
	State{Cursor: 90}.save(s.prompt)
	s.watch(t, func(State) bool {
		b, _ := os.ReadFile(filepath.Join(s.dir, "streams"))
		return strings.Count(string(b), "\n") >= 2
	})
	b, _ := os.ReadFile(filepath.Join(s.dir, "streams"))
	if lines := strings.Split(string(b), "\n"); !strings.HasSuffix(lines[1], "--last-event-id 3") {
		t.Errorf("streams started as %q", lines)
	}
}

// Codex may have stored a message whose queue command is still running as the agent ends: the command is left to finish, or the
// next run would queue the message again.
func TestAQueueUnderWayOutlivesTheWatch(t *testing.T) {
	s := newStandIn(t, `[ "$1 $2" = "events --tail" ] && sleep 60
exit 0
`, `touch started
sleep 1
printf '%s\n' "$3" >>queued
`)
	State{Thread: "t1", Outbox: []Message{{Text: "once"}, {Text: "after"}}}.save(s.prompt)
	s.watch(t, func(State) bool {
		_, err := os.Stat(filepath.Join(s.dir, "started"))
		return err == nil
	})
	if state := LoadState(s.prompt); len(state.Outbox) != 1 || s.queued() != "--message=once\n" {
		t.Errorf("still waiting %v, queued %q", state.Outbox, s.queued())
	}
}

// A run that starts another conversation has no thread until Codex holds one: nothing goes to the one of the run before.
func TestAThreadTheLineDoesNotContinueIsNotQueuedTo(t *testing.T) {
	s := newStandIn(t, `[ "$1 $2" = "events --tail" ] && sleep 60
exit 0
`, `printf '%s\n' "$3" >>queued
`)
	idle := exec.Command("sleep", "60")
	if err := idle.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idle.Process.Kill(); _ = idle.Wait() })
	s.pid, s.args = idle.Process.Pid, []string{"fork", "old"}
	State{Thread: "old", Outbox: []Message{{Text: "waits"}}}.save(s.prompt)
	start := time.Now()
	s.watch(t, func(State) bool { return time.Since(start) > 2500*time.Millisecond })
	if state := LoadState(s.prompt); state.Thread != "" || len(state.Outbox) != 1 || s.queued() != "" {
		t.Errorf("thread %q, waiting %v, queued %q", state.Thread, state.Outbox, s.queued())
	}
}

// A message Codex keeps refusing is kept and said, and those behind it go past.
func TestARefusedMessageDoesNotHoldTheOthersForEver(t *testing.T) {
	defer func(d time.Duration) { retryUnit = d }(retryUnit)
	retryUnit = time.Millisecond
	s := newStandIn(t, `[ "$1 $2" = "events --tail" ] && sleep 60
exit 0
`, `[ "$3" = --message=bad ] && { echo "no such thing" >&2; exit 1; }
printf '%s\n' "$3" >>queued
`)
	State{Thread: "t1", Outbox: []Message{{Text: "bad"}, {Text: "behind"}}}.save(s.prompt)
	s.watch(t, func(state State) bool { return len(state.Outbox) == 1 && state.Refused != "" })
	if state := LoadState(s.prompt); state.Outbox[0].Text != "bad" || state.Refused != "no such thing" || s.queued() != "--message=behind\n" {
		t.Errorf("waiting %v (%q), queued %q", state.Outbox, state.Refused, s.queued())
	}
}

// The Pane removes a prompt file and then what is beside it: an ending run must not bring its state back.
func TestARemovedAgentsStateIsNotWrittenAgain(t *testing.T) {
	prompt := filepath.Join(t.TempDir(), "prompt-a.md")
	State{Thread: "t1"}.save(prompt)
	if _, err := os.Stat(prompt + StateSuffix); err == nil {
		t.Error("the state was written beside a removed prompt")
	}
}

// A message that fails once holds the ones behind it, however long another one has been refused.
func TestEachMessageHasTriesOfItsOwn(t *testing.T) {
	defer func(d time.Duration) { retryUnit = d }(retryUnit)
	retryUnit = time.Millisecond
	s := newStandIn(t, `[ "$1 $2" = "events --tail" ] && sleep 60
exit 0
`, `[ "$3" = --message=bad ] && exit 1
[ "$3" = --message=once ] && [ ! -e tried ] && { touch tried; exit 1; }
printf '%s\n' "$3" >>queued
`)
	State{Thread: "t1", Outbox: []Message{{Text: "bad"}, {Text: "once"}, {Text: "after"}}}.save(s.prompt)
	s.watch(t, func(state State) bool { return len(state.Outbox) == 1 })
	if got := s.queued(); got != "--message=once\n--message=after\n" {
		t.Errorf("queued %q", got)
	}
}

// A slot the sender replaced while Codex refused its message is not handed on afterwards.
func TestAMessageItsSlotNoLongerHoldsIsNotTriedAgain(t *testing.T) {
	defer func(d time.Duration) { retryUnit = d }(retryUnit)
	retryUnit = time.Millisecond
	s := newStandIn(t, `case "$1 $2" in
"inbox --for") echo '{"requests":[{"ref":"me","from":"ann","message":"withdrawn"}]}' ;;
"events --after") echo '{"reset_required":true,"reset_after_id":1}' ;;
"events --tail")
  while [ ! -e refused ]; do sleep 0.05; done
  echo '{"event_id":5,"type":"issue.metadata_updated","project_name":"app","issue_short_id":"me","actor":"ann","payload":{"diff":{"notify.YW5uL2NvZGV4LXAx":{"to":{"from":"ann","message":"replacement"}}}}}'
  sleep 0.3
  touch ok
  sleep 60 ;;
esac
`, `[ -e ok ] || { touch refused; exit 1; }
printf '%s\n' "$3" >>queued
`)
	s.watch(t, func(state State) bool { return s.queued() != "" && len(state.Outbox) == 0 })
	if got := s.queued(); strings.Contains(got, "withdrawn") || !strings.Contains(got, "replacement") {
		t.Errorf("queued %q", got)
	}
}

// A wrapper killed while `codex queue` ran leaves the message in the outbox with its mark: it is sent again only when neither
// Codex's queue nor its session file has it.
func TestAMessageCodexHasIsNotSentAgain(t *testing.T) {
	s := newStandIn(t, `[ "$1" = events ] && [ "$2" = --tail ] && sleep 60
exit 0
`, `if [ "$1" = app-server ]; then
  read a; read b; read c
  echo '{"id":1,"result":{}}'
  echo '{"id":2,"result":{"data":[{"input":[{"type":"text","text":"still queued"}]}]}}'
  exit 0
fi
[ "$3" = "--message=never handed" ] && cp prompt-a.md.codex seen
printf '%s\n' "$3" >>queued
`)
	handed := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	rollout := filepath.Join(s.dir, "rollout-2026-01-01T10-00-00-a.jsonl")
	said := func(at time.Time, text string) string {
		return `{"timestamp":"` + at.Format(time.RFC3339Nano) + `","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"` + text + `"}]}}` + "\n"
	}
	f, err := os.OpenFile(rollout, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(said(handed.Add(-time.Hour), "said before") + said(handed.Add(time.Second), "delivered"))
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	State{Thread: "t1", Outbox: []Message{
		{Text: "still queued", Handed: handed}, {Text: "delivered", Handed: handed}, {Text: "said before", Handed: handed},
		{Text: "lost", Handed: handed}, {Text: "never handed"},
	}}.save(s.prompt)
	s.watch(t, func(state State) bool { return len(state.Outbox) == 0 })
	if got, want := s.queued(), "--message=said before\n--message=lost\n--message=never handed\n"; got != want {
		t.Errorf("codex queued %q, want %q", got, want)
	}
	seen, err := os.ReadFile(filepath.Join(s.dir, "seen"))
	if err != nil || !strings.Contains(string(seen), `"text":"never handed","handed":`) {
		t.Errorf("no mark was saved before codex queue started: %s %v", seen, err)
	}
}

// Codex ending while its queue is read says nothing of the message: it is not sent again, and the app-server, which here
// outlives its closed stdin, is not waited for.
func TestEndingWhileTheQueueIsReadSendsNothing(t *testing.T) {
	s := newStandIn(t, `[ "$1" = events ] && [ "$2" = --tail ] && sleep 60
exit 0
`, `if [ "$1" = app-server ]; then
  touch asked
  exec sleep 60
fi
printf '%s\n' "$3" >>queued
`)
	State{Thread: "t1", Outbox: []Message{{Text: "once", Handed: time.Now()}}}.save(s.prompt)
	start := time.Now()
	s.watch(t, func(State) bool {
		_, err := os.Stat(filepath.Join(s.dir, "asked"))
		return err == nil
	})
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the watch ended after %s", took)
	}
	if got := s.queued(); got != "" {
		t.Errorf("codex queued %q", got)
	}
}

// An app-server that says nothing holds the watch for the queue's own limit, not a command's, also when the program started
// is a launcher whose child holds the output.
func TestASilentAppServerIsGivenUp(t *testing.T) {
	old := queueReadLimit
	queueReadLimit = 200 * time.Millisecond
	t.Cleanup(func() { queueReadLimit = old })
	s := newStandIn(t, `exit 0
`, `sleep 8
true
`)
	start := time.Now()
	if (Agent{Program: s.codex, Env: os.Environ()}).waitsInQueue(t.Context(), "t1", "there") {
		t.Error("a message was found")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("waited %s for the app-server", took)
	}
}

// An app-server that answers and does not end is killed once it has answered.
func TestTheQueueReadDoesNotWaitForTheAppServerToEnd(t *testing.T) {
	s := newStandIn(t, `exit 0
`, `read a; read b; read c
echo '{"id":2,"result":{"data":[{"input":[{"text":"there"}]}]}}'
exec sleep 60
`)
	start := time.Now()
	if !(Agent{Program: s.codex, Env: os.Environ()}).waitsInQueue(t.Context(), "t1", "there") {
		t.Error("the queued message was not found")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("waited %s for the app-server", took)
	}
}

// A state that cannot be written whole, as on a full disk, is not left behind: it holds message text.
func TestAHalfWrittenStateIsRemoved(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("/dev/full stands for a full disk")
	}
	prompt := filepath.Join(t.TempDir(), "prompt-a.md")
	if err := os.WriteFile(prompt, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/full", prompt+StateTempSuffix); err != nil {
		t.Fatal(err)
	}
	State{Outbox: []Message{{Text: "secret"}}}.save(prompt)
	if _, err := os.Lstat(prompt + StateTempSuffix); err == nil {
		t.Error("the temporary file is still there")
	}
}
