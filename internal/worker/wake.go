package worker

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/hc"
)

// A job with options.persistent_agent does not start an agent: its prompt goes to one that is already running, and the
// run settles from the result that agent reports. The job's profile picks the backend: a profile of kind "hc" wakes the
// terminal labelled tern-kata.agent=<name>, any other profile wakes the Agent a Pane recorded on the job's Issue under
// that name, through an inbox request. Both bind the target, save that binding before anything is sent, send once, and
// then watch for the agent's result. The worker never interrupts, kills or removes the borrowed agent, on any path.

const (
	// wakeOptionKey is the job option that names the agent to wake.
	wakeOptionKey = "persistent_agent"

	wakeBackendHC  = "hc"
	wakeBackendOMP = "omp"

	// wakeSending is saved before the prompt is sent: a worker that finds it knows the prompt may have been delivered.
	// wakeDelivered is saved once the send is known to have worked.
	wakeSending   = "sending"
	wakeDelivered = "delivered"

	// ReasonNotDelivered leads the summary of a wake run that failed because no target could be bound before its deadline.
	ReasonNotDelivered = "not_delivered"

	// hcLabelAgent labels the terminal of a persistent agent with its name.
	hcLabelAgent = "tern-kata.agent"

	// agentRecordPrefix and hostIDFile are the metadata key prefix of a Pane's Agent record (model.AgentRecordPrefix) and
	// the file of this machine's Host id in the state folder (data.HostIDFile). The worker cannot import either package:
	// model and data both import the worker.
	agentRecordPrefix = "tern-kata.agent."
	hostIDFile        = "host-id"

	// wakePoll is how often the worker looks for a target to bind and then at the one it bound.
	wakePoll = hcPoll
	// wakeNoResultWait is how long an hc agent that ended its turn may take to have written its result before the run is
	// held.
	wakeNoResultWait = hcNoResultWait
)

// WakeRecord is a wake attempt's state in the journal: the target it bound, saved with state "sending" before the
// prompt is sent, and what the watch has seen of it since.
type WakeRecord struct {
	Backend string `json:"backend"`
	Name    string `json:"name"`
	// Nonce ties the agent's result to this attempt: the report command in the prompt carries it.
	Nonce string `json:"nonce"`
	// Deadline is when the attempt's run expires.
	Deadline time.Time `json:"deadline"`
	// Text is the one line sent to the agent.
	Text   string    `json:"text"`
	State  string    `json:"state"`
	SentAt time.Time `json:"sent_at,omitempty"`
	// TurnEndedAt times the wait for a result after an hc agent ended its turn.
	TurnEndedAt *time.Time `json:"turn_ended_at,omitempty"`

	// The bound hc terminal: its session, server, address and identity, and the turn it was at when bound.
	Session       string `json:"session,omitempty"`
	CoreID        string `json:"core_id,omitempty"`
	Address       string `json:"address,omitempty"`
	CreatedMs     int64  `json:"created_ms,omitempty"`
	PID           uint32 `json:"pid,omitempty"`
	ForegroundPID uint32 `json:"foreground_pid,omitempty"`
	Turn          uint64 `json:"turn,omitempty"`
	ifStatus      string // the status the terminal had when bound; not saved
	// The bound Agent record: its block, the actor the agent acts for, the Agent address the request went to and the
	// start time that tells a later occupant of the same block apart.
	Block      string    `json:"block,omitempty"`
	AgentActor string    `json:"agent_actor,omitempty"`
	AgentFrom  []string  `json:"agent_message_from,omitempty"`
	Recipient  string    `json:"recipient,omitempty"`
	StartedAt  time.Time `json:"started_at,omitempty"`
}

// target is what two jobs that name the same agent share: they take turns on it.
func (r *WakeRecord) target() string { return r.Backend + "/" + r.Name }

// words names the bound agent for a person.
func (r *WakeRecord) words() string {
	if r.Backend == wakeBackendHC {
		return fmt.Sprintf("agent %q (hc terminal %s)", r.Name, r.Address)
	}
	return fmt.Sprintf("agent %q (Agent address %s)", r.Name, r.Recipient)
}

func validWakeName(name string) bool {
	if name == "" || len(name) > 32 {
		return false
	}
	for i, c := range []byte(name) {
		if !('a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' && i > 0) {
			return false
		}
	}
	return true
}

// wakeProblem reads options.persistent_agent of an execute job: the agent's name ("" when the job wakes none) and why the
// worker sets the job aside, "" when it does not. A wake needs a prompt, overlap "forbid" (two wakes of one agent never
// run at once), a catch-up that is not "all" (a wake per missed occurrence would flood the agent) and an existing Issue
// (the agent is found through it).
func wakeProblem(job cronjob.Job) (name, why string) {
	d := job.Definition
	raw, ok := d.Options[wakeOptionKey]
	if !ok || raw == nil {
		return "", ""
	}
	name, ok = raw.(string)
	switch {
	case !ok || !validWakeName(name):
		return "", fmt.Sprintf("options.%s must be a name of 1 to 32 characters from a-z, 0-9 and -, starting with a letter or digit", wakeOptionKey)
	case d.Action.WorkflowUID != "":
		return "", fmt.Sprintf("options.%s wakes an agent with a prompt, and its action is a workflow", wakeOptionKey)
	case d.Overlap != "forbid":
		return "", fmt.Sprintf(`options.%s needs overlap "forbid", so two wakes of one agent never run at once`, wakeOptionKey)
	case d.Catchup == "all":
		return "", fmt.Sprintf(`options.%s does not go with catchup "all": a wake for every missed occurrence would flood the agent`, wakeOptionKey)
	case d.Issue == nil || d.Issue.Kind != cronjob.IssueExisting:
		return "", fmt.Sprintf("options.%s needs the job to report to an existing Issue, which is where the agent is found", wakeOptionKey)
	}
	return name, ""
}

// wakeReportCommand is the report command a woken agent runs: the tern-kata binary behind the environment the
// agent's own process lacks, each word quoted for a shell.
func wakeReportCommand(bin, resultPath, runUID string, attempt int, nonce string) string {
	words := []string{"env",
		"TERN_KATA_RESULT=" + shellQuote(resultPath), "TERN_KATA_RUN=" + shellQuote(runUID),
		"TERN_KATA_STEP=" + shellQuote(""), "TERN_KATA_ATTEMPT=" + strconv.Itoa(attempt), "TERN_KATA_NONCE=" + shellQuote(nonce), shellQuote(bin)}
	return strings.Join(words, " ")
}

// wakeDeadline is when the attempt's run expires: the timeout counts from the start of the attempt, so a worker that
// restarts while the run waits for its target does not extend it.
func wakeDeadline(j *Journal) time.Time {
	start := j.StartedAt
	if j.attempt() > 1 && j.Resume != nil {
		start = j.Resume.At
	}
	return start.Add(time.Duration(j.TimeoutSeconds) * time.Second)
}

// runWake delivers the attempt's prompt to the agent the job names and watches for its result. It writes the prompt with
// the report command the agent needs, then waits for a target to bind (bindWake).
func (w *Worker) runWake(ctx context.Context, j *Journal, sp attemptSpec) error {
	self, err := os.Executable()
	if err != nil {
		return w.failAttempt(j, "cannot wake the agent: the tern-kata binary cannot be found: "+err.Error())
	}
	dir, err := filepath.Abs(sp.dir)
	if err != nil {
		return w.hold(j, HoldExecutionError, err.Error())
	}
	resultPath := hcResultFile(dir)
	if err := os.Remove(resultPath); err != nil && !errors.Is(err, os.ErrNotExist) { // an earlier attempt's result is not this one's
		return w.hold(j, HoldExecutionError, "an earlier result could not be removed: "+err.Error())
	}
	var entropy [8]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return w.hold(j, HoldExecutionError, err.Error())
	}
	nonce := hex.EncodeToString(entropy[:])
	in, _ := w.promptInput(ctx, j, sp)
	in.Wake = &WakeNote{Command: wakeReportCommand(self, resultPath, j.RunUID, j.attempt(), nonce)}
	prompt, err := BuildPrompt(in)
	if err != nil {
		return w.hold(j, HoldInvalidPrompt, err.Error())
	}
	promptFile := filepath.Join(dir, "prompt.md")
	if err := replaceFile(promptFile, []byte(prompt)); err != nil {
		return w.hold(j, HoldInvalidPrompt, "the prompt could not be written: "+err.Error())
	}
	rec := &WakeRecord{Backend: wakeBackendOMP, Name: j.PersistentAgent, Nonce: nonce, Deadline: wakeDeadline(j), Text: hcPrompt(promptFile)}
	if j.Profile.isHC() {
		rec.Backend, rec.Session = wakeBackendHC, w.opt.Config.HC.session()
	}
	return w.bindWake(ctx, j.RunUID, rec)
}

// bindWake waits for a target it may bind and then sends the prompt, passing by passes every wakePoll on the worker's
// clock. A run whose deadline passes before it bound a target fails with the reason not_delivered; a cancel request ends
// it cancelled. Once the prompt is sent, or its delivery is in doubt, the watch takes over.
func (w *Worker) bindWake(ctx context.Context, uid string, rec *WakeRecord) error {
	cancel := w.cancelSignalOf(uid).ch
	var why, logged string
	for {
		j, err := w.store.Load(uid)
		if err != nil {
			return err
		}
		if j.Phase != PhaseAdmitted {
			return nil
		}
		if j.Cancel != nil {
			return w.concludeCancel(j)
		}
		if !w.clock.Now().Before(rec.Deadline) {
			return w.endAttempt(j, j.withCarried(&Outcome{Status: cronjob.RunFailed,
				Summary: cronjob.ReasonMessage(ReasonNotDelivered, "the run's deadline passed before the prompt could be delivered: "+cmp.Or(why, "no agent could be bound"))}))
		}
		proceed, found, err := w.tryWake(ctx, j, rec)
		if err != nil {
			return err
		}
		if proceed {
			return w.watchWake(ctx, uid)
		}
		if why = found; why != logged {
			logged = why
			w.opt.Log("run %s: waiting to wake agent %q: %s", uid, rec.Name, why)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-cancel:
			cancel = nil // seen: the journal's cancel request is read on the next pass
		case <-w.clock.After(wakePoll):
		}
	}
}

// tryWake is one pass of bindWake: it looks for the target, and binds and sends when one may be woken. proceed says the
// attempt left admitted (sent, held or in doubt), so the watch takes over; otherwise why says what the target lacks. Only
// a failure of the journal, or a worker that stops mid-send, is an error: a target that cannot be looked at is waited for.
func (w *Worker) tryWake(ctx context.Context, j *Journal, rec *WakeRecord) (proceed bool, why string, err error) {
	if holder := w.store.TargetHolder(rec.target(), j.RunUID); holder != "" {
		return false, fmt.Sprintf("run %s holds the agent; the runs naming it take turns", holder), nil
	}
	var plan WakeRecord
	if rec.Backend == wakeBackendHC {
		plan, why = w.probeHCWake(ctx, rec)
	} else {
		plan, why = w.probeOMPWake(ctx, j, rec)
	}
	if why != "" {
		return false, why, nil
	}
	if plan.Backend == wakeBackendHC && plan.ifStatus == "done" { // hc cannot guard a send to a done terminal, so look again right before binding
		if why := w.recheckDoneTerminal(ctx, &plan); why != "" {
			return false, why, ctx.Err()
		}
	}
	plan.State = wakeSending
	w.wakeMu.Lock() // the check that no other run holds the target and the save that binds it are one step
	if holder := w.store.TargetHolder(plan.target(), j.RunUID); holder != "" {
		w.wakeMu.Unlock()
		return false, fmt.Sprintf("run %s holds the agent; the runs naming it take turns", holder), nil
	}
	_, err = w.store.Update(j.RunUID, "wake-sending", func(j *Journal) error { return j.markLaunchingWake(&plan) })
	w.wakeMu.Unlock()
	if err != nil {
		return false, "", err
	}
	if ctx.Err() != nil { // the worker stopped before anything was sent: bind again at the next start
		return true, "", cmp.Or(w.unbindWake(j.RunUID), ctx.Err())
	}
	if plan.Backend == wakeBackendHC {
		return w.sendHCWake(ctx, j, &plan)
	}
	return w.sendOMPWake(ctx, j, &plan)
}

// unbindWake gives the binding back after a send that provably typed nothing: the run is admitted again and looks for a
// target at the next pass.
func (w *Worker) unbindWake(uid string) error {
	_, err := w.store.Update(uid, "wake-unbound", (*Journal).abortWake)
	return err
}

// confirmWake saves that the prompt reached the agent.
func (w *Worker) confirmWake(uid string, turn uint64) error {
	return w.record(uid, "wake-delivered", func(j *Journal, at time.Time) error { return j.markWakeDelivered(at, turn) })
}

// releaseWake removes the inbox request an omp wake wrote, while it is still the worker's own: otherwise the slot would
// stay and block the next wake as busy. A failure is logged and left: the request is the agent's to read.
func (w *Worker) releaseWake(j *Journal) {
	r := j.Wake
	if r == nil || r.Backend != wakeBackendOMP || r.Recipient == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*callTimeout)
	defer cancel()
	if err := w.opt.Kata.ClearInboxRequest(ctx, j.ProjectID, j.Actor, j.Issue.UID, r.Recipient, j.Actor, r.Text); err != nil {
		w.opt.Log("run %s: the wake's inbox request could not be cleared: %v", j.RunUID, err)
	}
}

// uncertainWake holds a run whose delivery may or may not have happened.
func (w *Worker) uncertainWake(j *Journal, detail string) error {
	w.releaseWake(j)
	return w.hold(j, HoldWakeUncertain, detail)
}

// probeHCWake finds the terminal to wake: the one live terminal labelled with the agent's name, which has reported its
// status to hc, is idle or done and shows a foreground process. why says what is missing; the plan is rec with the
// terminal's identity and turn.
func (w *Worker) probeHCWake(ctx context.Context, rec *WakeRecord) (plan WakeRecord, why string) {
	info, err := w.hcli.Info(ctx)
	if err != nil {
		return plan, "hc does not answer: " + err.Error()
	}
	addrs, err := w.hcli.List(ctx, false, map[string]string{hcLabelAgent: rec.Name})
	switch {
	case err != nil:
		return plan, "hc does not answer: " + err.Error()
	case len(addrs) == 0:
		return plan, fmt.Sprintf("no live terminal is labelled %s=%s", hcLabelAgent, rec.Name)
	case len(addrs) > 1:
		return plan, fmt.Sprintf("%d live terminals are labelled %s=%s", len(addrs), hcLabelAgent, rec.Name)
	}
	t, err := w.hcli.Get(ctx, addrs[0])
	switch {
	case err != nil:
		return plan, fmt.Sprintf("terminal %s cannot be read: %v", addrs[0], err)
	case t.State != "live":
		return plan, fmt.Sprintf("terminal %s is not live", t.Address)
	case !t.Reported:
		return plan, fmt.Sprintf("terminal %s has not reported its status to hc", t.Address)
	case t.Status != "idle" && t.Status != "done":
		return plan, fmt.Sprintf("the agent in terminal %s is busy (%s)", t.Address, cmp.Or(t.Status, "no status"))
	case t.ForegroundPID == 0:
		return plan, fmt.Sprintf("terminal %s shows no foreground process", t.Address)
	}
	plan = *rec
	plan.CoreID, plan.Address, plan.CreatedMs, plan.PID, plan.ForegroundPID, plan.Turn, plan.ifStatus = info.CoreID, t.Address, t.CreatedMs, t.PID, t.ForegroundPID, t.Turn, t.Status
	return plan, ""
}

// sendHCWake types the prompt into the bound terminal, once. A terminal that refuses leaves nothing typed and the run
// binds again; any other failure leaves the delivery in doubt.
func (w *Worker) sendHCWake(ctx context.Context, j *Journal, plan *WakeRecord) (proceed bool, why string, err error) {
	turn, serr := w.hcli.Send(ctx, plan.Address, plan.Text, plan.ifStatus)
	switch {
	case errors.Is(serr, hc.ErrNotSent):
		return false, fmt.Sprintf("hc did not accept the send to terminal %s", plan.Address), w.unbindWake(j.RunUID)
	case serr != nil && ctx.Err() != nil:
		return true, "", ctx.Err() // the journal says sending: the next start holds the run
	case serr != nil:
		return true, "", w.uncertainWake(j, fmt.Sprintf("sending the prompt to %s failed: %v; the agent may have it, and the worker never sends it twice", plan.words(), serr))
	}
	return true, "", w.confirmWake(j.RunUID, turn)
}

// recheckDoneTerminal is herdr's check before a send to a terminal that hc cannot guard: it is still the live, reported
// terminal carrying the agent's label, with the identity, status and turn the plan saw. why is empty when all hold.
func (w *Worker) recheckDoneTerminal(ctx context.Context, plan *WakeRecord) (why string) {
	t, err := w.hcli.Get(ctx, plan.Address)
	if err != nil {
		return fmt.Sprintf("terminal %s cannot be read again before the send: %v", plan.Address, err)
	}
	if t.State != "live" || !t.Reported || t.Labels[hcLabelAgent] != plan.Name || t.CreatedMs != plan.CreatedMs || t.PID != plan.PID ||
		t.ForegroundPID != plan.ForegroundPID || t.Status != "done" || t.Turn != plan.Turn {
		return fmt.Sprintf("terminal %s changed before the prompt was sent", plan.Address)
	}
	return ""
}

// wakeAgent is the part of a Pane's Agent record (model.AgentRecord) a wake reads.
type wakeAgent struct {
	Address   string    `json:"address"`
	HostID    string    `json:"host_id"`
	Block     string    `json:"block"`
	Name      string    `json:"name"`
	Actor     string    `json:"actor"`
	StartedAt time.Time `json:"started_at"`
	From      []string  `json:"message_from"`
}

// agentRecords reads the Agent records in an Issue's metadata: the values under tern-kata.agent.<host id>-<block> that
// name the same host and block as their key.
func agentRecords(metadata map[string]any) []wakeAgent {
	var out []wakeAgent
	for key, value := range metadata {
		rest, ok := strings.CutPrefix(key, agentRecordPrefix)
		if !ok {
			continue
		}
		hostID, block, ok := strings.Cut(rest, "-")
		raw, err := json.Marshal(value)
		if !ok || hostID == "" || block == "" || err != nil {
			continue
		}
		var a wakeAgent
		if json.Unmarshal(raw, &a) == nil && a.HostID == hostID && a.Block == block {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b wakeAgent) int { return strings.Compare(a.Block, b.Block) })
	return out
}

// thisHostID is the Host id of this machine's state folder, "" when the Pane has not made one: the Pane makes it, the
// worker only reads it.
func thisHostID(state string) string {
	raw, err := os.ReadFile(filepath.Join(state, hostIDFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// probeOMPWake finds the Agent to wake: the one Agent record of the job's Issue that names the agent, belongs to this
// host and has an address, whose inbox holds no request. why says what is missing.
func (w *Worker) probeOMPWake(ctx context.Context, j *Journal, rec *WakeRecord) (plan WakeRecord, why string) {
	host := thisHostID(w.opt.Dirs.State)
	if host == "" {
		return plan, "this machine has no host id yet (the tern-kata Pane makes it), so its agents cannot be told from another host's"
	}
	issue, err := w.opt.Kata.ShowIssue(ctx, j.ProjectID, j.Issue.UID)
	if err != nil {
		return plan, fmt.Sprintf("Issue %s cannot be read: %v", j.Issue.Ref, err)
	}
	var found []wakeAgent
	for _, a := range agentRecords(issue.Metadata) {
		if a.Name == rec.Name && a.HostID == host && a.Address != "" {
			found = append(found, a)
		}
	}
	switch {
	case len(found) == 0:
		return plan, fmt.Sprintf("Issue %s records no agent named %q with an address on this host", j.Issue.Ref, rec.Name)
	case len(found) > 1:
		return plan, fmt.Sprintf("Issue %s records %d agents named %q on this host", j.Issue.Ref, len(found), rec.Name)
	}
	a := found[0]
	if _, _, busy := issue.InboxRequest(a.Address); busy {
		return plan, fmt.Sprintf("the inbox of %s already holds a request, so the agent is busy", a.Address)
	}
	plan = *rec
	plan.Block, plan.AgentActor, plan.AgentFrom, plan.Recipient, plan.StartedAt = a.Block, a.Actor, a.From, a.Address, a.StartedAt
	return plan, ""
}

// sendOMPWake puts the prompt in the agent's inbox, once. A write that failed is read back: a request with these words
// from this actor is there, so the prompt was delivered; anything else leaves the delivery in doubt.
func (w *Worker) sendOMPWake(ctx context.Context, j *Journal, plan *WakeRecord) (proceed bool, why string, err error) {
	nerr := w.opt.Kata.NotifyIfAbsent(ctx, j.ProjectID, j.Actor, j.Issue.UID, plan.Recipient, plan.Text)
	if nerr == nil {
		return true, "", w.confirmWake(j.RunUID, 0)
	}
	if errors.Is(nerr, ErrSlotHeld) { // another request got there first: nothing was written
		return false, fmt.Sprintf("the inbox of %s took a request since it was read, so the agent is busy", plan.Recipient), w.unbindWake(j.RunUID)
	}
	if ctx.Err() != nil {
		return true, "", ctx.Err()
	}
	if issue, rerr := w.opt.Kata.ShowIssue(ctx, j.ProjectID, j.Issue.UID); rerr == nil {
		if from, text, ok := issue.InboxRequest(plan.Recipient); ok && from == j.Actor && text == plan.Text {
			return true, "", w.confirmWake(j.RunUID, 0)
		}
	}
	return true, "", w.uncertainWake(j, fmt.Sprintf("sending the prompt to %s failed: %v; the agent may have it, and the worker never sends it twice", plan.words(), nerr))
}

// watchWake supervises the journal's wake attempt until it settles, is held or is cancelled, polling every wakePoll on
// the worker's clock. A worker that stops (ctx) returns ctx's error and leaves the agent and the journal as they are; a
// backend that does not answer is waited out.
func (w *Worker) watchWake(ctx context.Context, uid string) error {
	cancel := w.cancelSignalOf(uid).ch
	var unreachable string
	for {
		j, err := w.store.Load(uid)
		if err != nil {
			return err
		}
		if j.Wake == nil || j.Phase != PhaseLaunching && j.Phase != PhaseStarted {
			return nil
		}
		step, err := w.stepWake(ctx, j)
		switch {
		case err != nil && ctx.Err() != nil:
			return ctx.Err()
		case err != nil && isUnreachable(err):
			if msg := err.Error(); msg != unreachable {
				unreachable = msg
				w.opt.Log("run %s: the woken agent cannot be looked at: %v; waiting", uid, err)
			}
		case err != nil:
			return err
		default:
			unreachable = ""
		}
		switch step {
		case hcDone:
			return nil
		case hcAgain:
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-cancel:
			cancel = nil
		case <-w.clock.After(wakePoll):
		}
	}
}

// putWake changes the attempt's WakeRecord, but only while the attempt is still in flight.
func (w *Worker) putWake(uid, point string, change func(*WakeRecord)) error {
	_, err := w.store.Update(uid, point, func(j *Journal) error {
		if j.Wake == nil || j.Phase != PhaseLaunching && j.Phase != PhaseStarted {
			return errUnchanged
		}
		change(j.Wake)
		return nil
	})
	return err
}

// stepWake is one look at a wake attempt. A journal that still says "sending" means the worker stopped mid-send: the
// prompt may be delivered, so the run is held and nothing is sent again. A cancel ends the run cancelled and touches
// nothing of the agent's.
func (w *Worker) stepWake(ctx context.Context, j *Journal) (hcStep, error) {
	r := j.Wake
	if r.State == wakeSending {
		return hcDone, w.uncertainWake(j, fmt.Sprintf("the worker stopped while sending the prompt to %s, so the agent may have it; the worker never sends it twice", r.words()))
	}
	if j.Cancel != nil {
		w.releaseWake(j)
		return hcDone, w.concludeCancel(j)
	}
	dir, step, attempt := w.hcAttemptOf(j)
	result, _, resultErr := hcReadResult(hcResultFile(dir), j.RunUID, step, attempt, r.Nonce)
	now := w.clock.Now()
	if r.Backend == wakeBackendHC {
		return w.stepHCWake(ctx, j, r, now, result, resultErr)
	}
	return w.stepOMPWake(ctx, j, r, now, result, resultErr)
}

// sameWakeOccupant is whether the terminal is the one the wake bound: its creation time and pid, and, while it is idle or
// done, its foreground process.
func sameWakeOccupant(t hc.Terminal, r *WakeRecord) bool {
	return t.CreatedMs == r.CreatedMs && t.PID == r.PID && ((t.Status != "idle" && t.Status != "done") || t.ForegroundPID == r.ForegroundPID)
}

func (w *Worker) stepHCWake(ctx context.Context, j *Journal, r *WakeRecord, now time.Time, result hc.Result, resultErr error) (hcStep, error) {
	if !now.Before(r.Deadline) { // before hc is asked, so an hc that never answers still ends the wake
		return w.holdWake(j, HoldTimeout, fmt.Sprintf("%s did not report before the run's deadline; the worker leaves it running", r.words()))
	}
	info, err := w.hcli.Info(ctx)
	if err != nil {
		return hcWait, hcErr(err)
	}
	if info.CoreID != r.CoreID {
		return w.holdWake(j, HoldAgentLost, fmt.Sprintf("the hc server is not the one %s was on", r.words()))
	}
	t, err := w.hcli.Get(ctx, r.Address)
	if errors.Is(err, hc.ErrNotFound) {
		return w.holdWake(j, HoldAgentLost, fmt.Sprintf("%s no longer exists", r.words()))
	}
	if err != nil {
		return hcWait, hcErr(err)
	}
	switch {
	case !sameWakeOccupant(t, r):
		return w.holdWake(j, HoldOccupantChanged, fmt.Sprintf("the terminal %s is no longer the one that was woken; the worker leaves it alone", r.Address))
	case t.State != "live":
		return w.holdWake(j, HoldAgentLost, fmt.Sprintf("%s ended (%s)", r.words(), cmp.Or(t.Reason, "no reason given")))
	}
	turnEnded := t.Turn > r.Turn && (t.Status == "idle" || t.Status == "done")
	if turnEnded && resultErr == nil {
		return w.wakeSettle(j, result)
	}
	if t.Status == "error" {
		return w.holdWake(j, HoldAgentError, fmt.Sprintf("hc reports %s in an error state", r.words()))
	}
	switch {
	case turnEnded && r.TurnEndedAt == nil:
		return hcWait, w.putWake(j.RunUID, "wake-watch", func(r *WakeRecord) { r.TurnEndedAt = &now })
	case turnEnded && now.Sub(*r.TurnEndedAt) >= wakeNoResultWait:
		return w.holdWake(j, HoldNoResult, fmt.Sprintf("%s finished its turn without writing a result", r.words()))
	case !turnEnded && r.TurnEndedAt != nil:
		return hcWait, w.putWake(j.RunUID, "wake-watch", func(r *WakeRecord) { r.TurnEndedAt = nil })
	}
	if !now.Before(r.Deadline) {
		return w.holdWake(j, HoldTimeout, fmt.Sprintf("%s did not report before the run's deadline; the worker leaves it running", r.words()))
	}
	return hcWait, nil
}

func (w *Worker) stepOMPWake(ctx context.Context, j *Journal, r *WakeRecord, now time.Time, result hc.Result, resultErr error) (hcStep, error) {
	if resultErr == nil {
		return w.wakeSettle(j, result)
	}
	if !now.Before(r.Deadline) {
		return w.holdWake(j, HoldTimeout, fmt.Sprintf("%s did not report before the run's deadline; the worker leaves it running", r.words()))
	}
	issue, err := w.opt.Kata.ShowIssue(ctx, j.ProjectID, j.Issue.UID)
	if err != nil {
		return hcWait, hcUnreachable{err}
	}
	for _, a := range agentRecords(issue.Metadata) {
		if a.Block != r.Block || a.HostID != thisHostID(w.opt.Dirs.State) {
			continue
		}
		if a.Address != r.Recipient || !a.StartedAt.Equal(r.StartedAt) {
			return w.holdWake(j, HoldOccupantChanged, fmt.Sprintf("the Agent record of %s now names another agent; the worker leaves it alone", r.words()))
		}
		return hcWait, nil
	}
	return w.holdWake(j, HoldAgentLost, fmt.Sprintf("the Agent record of %s is gone from %s", r.words(), j.Issue.Ref))
}

// holdWake holds the run and ends the watch.
func (w *Worker) holdWake(j *Journal, reason, detail string) (hcStep, error) {
	w.releaseWake(j)
	return hcDone, w.hold(j, reason, detail)
}

// wakeSettle ends the attempt with the agent's reported result. A needs-human result holds the run; the agent is left
// as it is either way.
func (w *Worker) wakeSettle(j *Journal, res hc.Result) (hcStep, error) {
	summary := strings.TrimSpace(res.Summary)
	if res.Status == "needs-human" {
		return w.holdWake(j, HoldNeedsHuman, cmp.Or(summary, "the agent asked for a person"))
	}
	status, code := cronjob.RunSucceeded, 0
	switch {
	case res.Status != "succeeded":
		status, code = cronjob.RunFailed, 1
		summary = cmp.Or(summary, "the agent reported that it failed")
	case summary == "":
		summary = "(the agent gave no summary)"
	}
	o := j.withCarried(&Outcome{Status: status, Summary: truncate(summary, maxSummaryBytes)})
	o.Summary = maskSecrets(o.Summary, w.secretValues(j))
	w.releaseWake(j)
	return hcDone, w.record(j.RunUID, "finished", func(j *Journal, at time.Time) error {
		j.Exit = &ExitRecord{Code: code, At: at}
		return j.finish(o, at)
	})
}
