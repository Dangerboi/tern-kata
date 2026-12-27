package worker

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

// Phase is how far a Run has got. The journal is saved before each side effect of the next phase (ADR-0006), so a
// worker restarted on the same state folder continues from the phase it finds and never infers a new attempt.
type Phase string

const (
	// PhasePrepared: the journal exists with its frozen definition; nothing has been sent to kata.
	PhasePrepared Phase = "prepared"
	PhaseAdmitted Phase = "admitted"
	// PhaseLaunching: saved before omp is started. A journal found here has no start record, so the process may exist.
	PhaseLaunching Phase = "launching"
	// PhaseStarted: the start record (pid, process group, kernel start time, session folder) is saved; the worker waits.
	PhaseStarted Phase = "started"
	// PhaseResuming: a resume was accepted and saved; the Run's running observation is not yet confirmed. The attempt
	// counter, session id and fresh expiry are already recorded, so a crash here never repeats the acceptance.
	PhaseResuming Phase = "resuming"
	// PhaseFinished: the process is gone and its Outcome is decided (or the run is held); only reporting remains.
	PhaseFinished Phase = "finished"
	PhaseSettled  Phase = "settled"
)

const (
	HoldAdmissionRejected = "admission_rejected"
	HoldCreateRejected    = "create_rejected"
	// HoldExecutionNotEnabled: this daemon does not execute the job for this member, as kata's `cron_execution_not_enabled`
	// (403) or the execution policy its capabilities report says. Held before admission; the job is set aside until the
	// policy or definition changes.
	HoldExecutionNotEnabled = "execution_not_enabled"
	// HoldObserveDenied: kata may not take the worker's report of the run, as its `cron_permission_denied` or its
	// capabilities' observe grant says (the daemon owner limits who may, a token that cannot write, a spoke that does
	// not push). Held before admission; while the capabilities report the grant missing, every job of the Project is set aside.
	HoldObserveDenied     = "cron_permission_denied"
	HoldSecretUnavailable = "secret_unavailable"
	HoldLaunchUnproven    = "launch_unproven"
	HoldInterrupted       = "interrupted"
	HoldNoReceipt         = "no_receipt"
	HoldGroupUnproven     = "group_unproven"
	HoldInvalidPrompt     = "invalid_prompt"
	HoldExecutionError    = "execution_error"
	// HoldAgentLogin and HoldAgentQuota: omp ended a turn with a provider failure that a retry cannot fix until the
	// user logs in again (401, 403) or the usage limit resets (429). Resume continues the session afterwards.
	HoldAgentLogin = "agent_login"
	HoldAgentQuota = "agent_quota"
	// The hc holds (a profile of kind "hc"): the terminal at the recorded address is no longer the one the worker
	// launched (HoldOccupantChanged), is gone or ended with no valid result (HoldAgentLost), the agent finished its turn
	// without a result (HoldNoResult), sat idle and never started (HoldNoActivity), reports an error (HoldAgentError),
	// asked for a person (HoldNeedsHuman) or could not be proven stopped at its timeout (HoldTimeout); HoldLaunchAmbiguous
	// is a launch whose terminal cannot be found by its nonce or matches more than one.
	HoldOccupantChanged = "occupant_changed"
	HoldAgentLost       = "agent_lost"
	HoldNoResult        = "no_result"
	HoldNoActivity      = "no_activity"
	HoldAgentError      = "agent_error"
	HoldLaunchAmbiguous = "launch_ambiguous"
	HoldNeedsHuman      = "needs-human"
	HoldTimeout         = cronjob.ReasonTimeout
	// HoldWakeUncertain is a wake whose delivery may or may not have happened: the worker never sends the same attempt
	// again, so only abandon is offered.
	HoldWakeUncertain = "wake_uncertain"
	// legacyHoldNeedsHuman is the code earlier journals hold for HoldNeedsHuman.
	legacyHoldNeedsHuman = "needs_human"
)

type IntentKind string

const (
	IntentComment IntentKind = "comment"
	IntentLabel   IntentKind = "label"
	IntentFinal   IntentKind = "final-observation"
	// IntentClose closes the run's own Issue when a command step exited with its skip exit: nothing was done, so there is nothing to review.
	IntentClose IntentKind = "close"
	// IntentNotify is the Attention request a held run, or a succeeded run that left its Issue open, owes the Issue's owner
	// or author (ADR-0005, ADR-0009). Its Recipient is read
	// from the Issue once and saved before the request is sent, so a retry never recomputes it.
	IntentNotify IntentKind = "notify"
	// IntentClearNotify removes the run's own earlier request (its hold) from the owner's or author's slot when the run's
	// outcome sends no request of its own: a resumed run that succeeded quietly, or a run abandoned from a hold. The
	// slot is cleared only while it is still that request. Its Recipient is resolved like IntentNotify's.
	IntentClearNotify IntentKind = "clear-notify"
)

// Intent is one owed kata write, saved with its exact payload before it is sent; a retry reuses it.
type Intent struct {
	Kind      IntentKind `json:"kind"`
	Key       string     `json:"key,omitempty"`
	Text      string     `json:"text,omitempty"`
	Done      bool       `json:"done,omitempty"`
	Error     string     `json:"error,omitempty"`
	Recipient string     `json:"recipient,omitempty"`
	// Inspect says the write cannot be delivered without a person looking: kata holds something a retry would
	// overwrite. The run is settled with it marked and `worker status` and `worker doctor` name it (ADR-0006).
	Inspect string `json:"inspect,omitempty"`
}

type Journal struct {
	Version   int    `json:"version"`
	RunUID    string `json:"run_uid"`
	JournalID string `json:"journal_id"`
	Executor  string `json:"executor"`
	Actor     string `json:"actor"`
	// Generation is the Project lease generation the run was prepared under (ADR-0003).
	Generation int64 `json:"generation"`

	ProjectUID  string `json:"project_uid"`
	ProjectID   int64  `json:"project_id"`
	ProjectName string `json:"project_name"`

	// The job as it was when the run was prepared; later edits never change a prepared run.
	JobUID             string `json:"job_uid"`
	JobName            string `json:"job_name"`
	DefinitionEventUID string `json:"definition_event_uid"`
	Prompt             string `json:"prompt"`
	// Inputs is set when the job or its workflow declares typed inputs: the run resolves them at launch and their
	// values are never stored (ADR-0023).
	Inputs bool `json:"inputs,omitempty"`
	// Launched is set when any attempt or step first reached launching, and never cleared: a later launch is then not the
	// run's first, and its inputs are not checked strictly again.
	Launched       bool                `json:"launched,omitempty"`
	IssuePolicy    cronjob.IssuePolicy `json:"issue_policy"`
	SecretRefs     map[string]string   `json:"secret_refs,omitempty"`
	ProfileName    string              `json:"profile_name"`
	Profile        Profile             `json:"profile"`
	Checkout       string              `json:"checkout,omitempty"`
	TimeoutSeconds int64               `json:"timeout_seconds"`
	// MaxCostUSD is the run's cost cap in US dollars, 0 when it has none: the lowest max_cost of the job and its profiles.
	// A --max-cost in a profile's args is not part of it.
	MaxCostUSD float64 `json:"max_cost_usd,omitempty"`
	// Notify is set for a notify job's run instead of a prompt: the inbox request it sends and nothing else.
	Notify *NotifySpec `json:"notify,omitempty"`
	// Workflow is set for a workflow job's run instead of a prompt: the definition as it was when the run was prepared,
	// and Steps the state of each of its steps, in the same order (ADR-0008).
	Workflow *WorkflowPlan `json:"workflow,omitempty"`
	Steps    []StepRecord  `json:"steps,omitempty"`
	// ExpiresAt is a workflow run's expiry, shared by every step and retry: it starts when the run is prepared and again,
	// from the frozen timeout, when a resume is accepted (ADR-0008), never when a step happens to start.
	ExpiresAt time.Time `json:"expires_at,omitempty"`

	OccurrenceKey string    `json:"occurrence_key"`
	Occurrence    time.Time `json:"occurrence"`
	Manual        bool      `json:"manual,omitempty"`
	// StartCommit is the commit of the job's checkout the run started at, noted when it was prepared for a job with the
	// New commits condition; it becomes the job's saved commit when the run succeeds. NewCommits is the bounded list of
	// the commits since the saved commit that the prompt hands to the agent (ADR-0016).
	StartCommit string `json:"start_commit,omitempty"`
	NewCommits  string `json:"new_commits,omitempty"`

	Phase Phase `json:"phase"`
	// Issue is the run's Issue once resolved; Existing marks a job's own Issue, which the worker never closes or labels.
	Issue *JournalIssue `json:"issue,omitempty"`
	// StartedAt stamps the running observation; Revision is the Run's revision at kata as last seen.
	StartedAt time.Time `json:"started_at,omitempty"`
	Revision  int64     `json:"revision"`
	// Sent is the summary message of the running observation the worker wrote at Revision (admission or reopening). It is
	// kept after the run ends, so a reap of the running run can be told from someone else's observation; it is empty in
	// journals written before it existed.
	Sent string `json:"sent,omitempty"`

	// Attempt counts launches of the run's prompt step: 0 or 1 is the first, each accepted resume adds one.
	Attempt int `json:"attempt,omitempty"`
	// Resume describes the latest accepted resume; nil for a run never resumed.
	Resume *ResumeRecord `json:"resume,omitempty"`
	// HeldRequests are the hold requests the run put in inboxes, one per hold, kept when a resume or an abandon resets
	// the intents, so each is cleared from the slot it went to even if the Issue changed owner during the hold.
	HeldRequests []HeldRequest `json:"held_requests,omitempty"`

	Launch *LaunchRecord `json:"launch,omitempty"`

	// HC is the hc terminal of the current attempt when its profile is of kind "hc": saved with a nonce before the
	// terminal is started, so a restart finds it again. Launch stays nil for such an attempt.
	HC *HCRecord `json:"hc,omitempty"`

	// PersistentAgent is the job's options.persistent_agent as it was when the run was prepared: the name of an agent
	// that is already running, which the run's prompt goes to instead of starting one. Wake is the target and delivery
	// of the current attempt, saved before the prompt is sent.
	PersistentAgent string      `json:"persistent_agent,omitempty"`
	Wake            *WakeRecord `json:"wake,omitempty"`

	Exit    *ExitRecord  `json:"exit,omitempty"`
	Result  *AgentResult `json:"result,omitempty"`
	Outcome *Outcome     `json:"outcome,omitempty"`
	Intents []Intent     `json:"intents,omitempty"`
	// IntentsPartial is set while only the final observation is planned: the Issue read that decides the comment and
	// label failed, so the rest is planned once it succeeds.
	IntentsPartial bool `json:"intents_partial,omitempty"`

	// Cancel is a request to stop the run, saved before the process is signalled (ADR-0008); the run then ends cancelled.
	Cancel *CancelRecord `json:"cancel,omitempty"`
	// CarriedInput and CarriedOutput are the tokens of the earlier attempts of the current prompt step (or prompt job)
	// that a resume continued: each accepted resume adds the held attempt's, so the run's total sums every attempt.
	CarriedInput  *int64 `json:"carried_input_tokens,omitempty"`
	CarriedOutput *int64 `json:"carried_output_tokens,omitempty"`
	// CarriedCost is the same for the cost omp reported.
	CarriedCost *float64 `json:"carried_cost_usd,omitempty"`
}

type CancelRecord struct {
	By string    `json:"by"`
	At time.Time `json:"at"`
}

// addPtr sums two optional counts: nil only when both are nil, else a new value.
func addPtr[T int64 | float64](a, b *T) *T {
	if a == nil && b == nil {
		return nil
	}
	var sum T
	if a != nil {
		sum += *a
	}
	if b != nil {
		sum += *b
	}
	return &sum
}

func (j *Journal) withCarried(o *Outcome) *Outcome {
	o.InputTokens, o.OutputTokens = addPtr(j.CarriedInput, o.InputTokens), addPtr(j.CarriedOutput, o.OutputTokens)
	o.CostUSD = addPtr(j.CarriedCost, o.CostUSD)
	return o
}

// ResumeRecord is a resume the worker accepted: the session to continue and why the run was held.
type ResumeRecord struct {
	Attempt   int       `json:"attempt"`
	SessionID string    `json:"session_id"`
	By        string    `json:"by"`
	At        time.Time `json:"at"`
	// Hold and Detail are the reason of the hold the resume lifted and its summary after the reason.
	Hold   string `json:"hold"`
	Detail string `json:"detail"`
}

func (j *Journal) attempt() int { return max(j.Attempt, 1) }

// NotifySpec is a notify job's request as frozen when the run was prepared. Recipient may still be the alias
// `current-owner-or-author`, resolved from a fresh Issue read when the request is sent.
type NotifySpec struct {
	Recipient string `json:"recipient"`
	Message   string `json:"message,omitempty"`
	// Resolved is the request as the worker first worked it out from the Issue; a retry or a restart sends exactly it.
	Resolved *ResolvedNotice `json:"resolved,omitempty"`
}

type ResolvedNotice struct {
	Recipient string `json:"recipient"`
	Message   string `json:"message"`
}

type JournalIssue struct {
	UID      string `json:"uid"`
	Ref      string `json:"ref"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Existing bool   `json:"existing,omitempty"`
}

// LaunchRecord is the start record: enough to prove the process gone later (ADR-0006 "Settlement proof").
type LaunchRecord struct {
	PID        int       `json:"pid"`
	PGID       int       `json:"pgid"`
	StartTicks uint64    `json:"start_ticks,omitempty"`
	SessionDir string    `json:"session_dir"`
	SessionID  string    `json:"session_id,omitempty"`
	At         time.Time `json:"at"`
}

// session is the omp session the launch recorded, empty for a nil record or one omp had not named yet.
func (l *LaunchRecord) session() string {
	if l == nil {
		return ""
	}
	return l.SessionID
}

type ExitRecord struct {
	Code     int       `json:"code"`
	Signal   string    `json:"signal,omitempty"`
	TimedOut bool      `json:"timed_out,omitempty"`
	At       time.Time `json:"at"`
	// Unrecorded is why the attempt's output was not recorded in full, empty when it was (ADR-0008).
	Unrecorded string `json:"unrecorded,omitempty"`
}

// Outcome is what the run ended as: Status and Summary go to kata, Hold is the reason of a held run.
type Outcome struct {
	Status  cronjob.RunStatus `json:"status"`
	Summary string            `json:"summary"`
	Hold    string            `json:"hold,omitempty"`
	At      time.Time         `json:"at"`
	// Tokens come from omp's JSON output; nil when it reported none.
	InputTokens  *int64 `json:"input_tokens,omitempty"`
	OutputTokens *int64 `json:"output_tokens,omitempty"`
	// CostUSD is the cost omp reported for the run, resumed attempts included; nil when it reported none. It is never an
	// estimate: spend conditions count only this.
	CostUSD *float64 `json:"cost_usd,omitempty"`
}

// holdDetail is what the worker knew when it held the run: the summary after its reason, in either shape it was written in.
func (o *Outcome) holdDetail() string {
	_, detail := cronjob.ReadReason(o.Summary)
	return detail
}

// holdLine is the hold as one sentence for people, "<reason>: <detail>": the Issue comment, the inbox request and the
// abandon summary word it so.
func (o *Outcome) holdLine() string { return o.Hold + ": " + o.holdDetail() }

func (j *Journal) Inspections() []string {
	var out []string
	for _, it := range j.Intents {
		if it.Inspect != "" {
			out = append(out, string(it.Kind)+": "+it.Inspect)
		}
	}
	return out
}

const maxJournalBytes = 1 << 20

// Hooks lets a test observe or kill the worker at named journal points (ADR-0006 "Test seam"). AfterSave is called
// after each save with its point name; an error aborts the run exactly there, as a crash would, and nothing after it
// runs. No build tag: production leaves both nil.
type Hooks struct {
	AfterSave func(point string, j *Journal) error
	// FailSave, when it returns an error for a save point, makes that save fail with it before anything is written.
	FailSave func(point string) error
	// FailDirSync, when it returns an error for a save point, makes that save's folder sync fail with it.
	FailDirSync func(point string) error
	// FailAsideRename, when it returns an error for an attempt's output file path, makes setting that file aside fail with it.
	FailAsideRename func(path string) error
	// GroupProof, when it returns true for a run's launch, supplies the group proof in place of the platform's: present
	// as a process no signal can end would answer, gone, or a group that cannot be checked.
	GroupProof func(l *LaunchRecord) (GroupProof, bool)
	// CaptureWriteLimit, when it returns true for a capture file's path, lets that many bytes through before every
	// further write to it fails.
	CaptureWriteLimit func(path string) (int, bool)
	// RequestListing is called with a run request's uid each time the request lists the Project's jobs itself, which the
	// Project loop's own refreshes do not.
	RequestListing func(requestUID string)
	// RequestWaiting is called with a run request's uid each time it is set to wait for kata, once the time it is tried
	// next has been stamped.
	RequestWaiting func(requestUID string)
	// RequestsPolled is called each time the Project loop has polled the requests and set when it polls next.
	RequestsPolled func()
	// ProjectWoke is called when a Project loop takes a wake an event left (a job or workflow changed), after it has noted
	// the time its job list went dirty.
	ProjectWoke func()
}

// ErrKilled wraps what a Hooks.AfterSave returned: the worker stops all run work at that point, as a crash would.
var ErrKilled = errors.New("worker killed by a test hook")

// Store is the journal folder. One run has one writer at a time: Update locks the uid, reads the file, applies the
// change and replaces the file durably.
type Store struct {
	dirs  Dirs
	hooks Hooks
	locks keyedMutex

	gateMu sync.Mutex
	// closing holds, per job, the runs that close its overlap gate; seen is every run the index has a state for.
	closing map[string]map[string]struct{}
	seen    map[string]struct{}
	// wakers holds, per wake target, the runs that have bound it and still hold it (Journal.wakeTarget).
	wakers map[string]map[string]struct{}
	// last is what is known of the process of each run that is unfinished or held, as last saved: a quarantined run's journal no
	// longer says it.
	last map[string]*Journal
	// moved is every run this store moved to quarantine, or took up from there: it stays quarantined should its folder be taken away.
	moved sync.Map
	// unsaved are the quarantined runs whose lostRunFile could not be written yet.
	unsaved map[string]struct{}
	// onQuarantine, when set, is called with each run a scan moved to quarantine, with no lock held.
	onQuarantine func(uid string)
	// killed is set once a test's AfterSave hook killed the worker: like a crash, nothing is saved after that point.
	killed atomic.Bool
}

func gateKey(projectUID, jobUID string) string { return projectUID + "/" + jobUID }

func (s *Store) noteGate(j *Journal) {
	s.gateMu.Lock()
	defer s.gateMu.Unlock()
	s.noteGateLocked(j)
}

func (s *Store) initGatesLocked() {
	if s.seen == nil {
		s.seen = map[string]struct{}{}
		s.closing = map[string]map[string]struct{}{}
		s.wakers = map[string]map[string]struct{}{}
		s.last = map[string]*Journal{}
	}
}

func (s *Store) noteGateLocked(j *Journal) {
	s.initGatesLocked()
	s.seen[j.RunUID] = struct{}{}
	if j.settled() && !j.held() {
		delete(s.last, j.RunUID)
	} else {
		s.last[j.RunUID] = j.processPart()
	}
	s.noteWakerLocked(j)
	key := gateKey(j.ProjectUID, j.JobUID)
	if j.closesGate() {
		if s.closing[key] == nil {
			s.closing[key] = map[string]struct{}{}
		}
		s.closing[key][j.RunUID] = struct{}{}
		return
	}
	if set := s.closing[key]; set != nil {
		delete(set, j.RunUID)
		if len(set) == 0 {
			delete(s.closing, key)
		}
	}
}

// noteWakerLocked keeps the wake-target index of j: the run holds its target while it has bound it and is neither
// settled nor held for another reason than an uncertain delivery.
func (s *Store) noteWakerLocked(j *Journal) {
	target := j.wakeTarget()
	for key, set := range s.wakers {
		if key != target {
			delete(set, j.RunUID)
			if len(set) == 0 {
				delete(s.wakers, key)
			}
		}
	}
	if target == "" {
		return
	}
	if s.wakers[target] == nil {
		s.wakers[target] = map[string]struct{}{}
	}
	s.wakers[target][j.RunUID] = struct{}{}
}

// processPart is what says whether the run's process may be alive. The hc record, which its watch goes on changing, is copied.
func (j *Journal) processPart() *Journal {
	p := &Journal{RunUID: j.RunUID, Phase: j.Phase, Launch: j.Launch, Wake: j.Wake, Outcome: j.Outcome}
	if j.HC != nil {
		r := *j.HC
		p.HC = &r
	}
	return p
}

// noteProcess changes what is known of the run's process ahead of a save that says the same: should the journal turn out damaged
// then, this is all that is left of it.
func (s *Store) noteProcess(uid string, change func(*Journal)) {
	s.gateMu.Lock()
	defer s.gateMu.Unlock()
	if j := s.last[uid]; j != nil {
		j = j.processPart() // whoever asked lastKnown still reads the old one
		change(j)
		s.last[uid] = j
		if _, moved := s.moved.Load(uid); moved {
			s.saveLostLocked(uid, s.Quarantined(uid))
		}
	}
}

// lastKnown is the process part of the run's journal as last saved, noted or first read, nil when the run was over or never read.
func (s *Store) lastKnown(uid string) *Journal {
	s.gateMu.Lock()
	defer s.gateMu.Unlock()
	return s.last[uid]
}

// TargetHolder names a run other than except that holds the wake target, empty when none does. It reads no file.
func (s *Store) TargetHolder(target, except string) string {
	s.gateMu.Lock()
	defer s.gateMu.Unlock()
	var first string
	for uid := range s.wakers[target] {
		if uid != except && (first == "" || uid < first) {
			first = uid
		}
	}
	return first
}

// SeedGates adds journals read from disk to the overlap index. A run the index already knows keeps its state: a save
// made since the read is newer than the read.
func (s *Store) SeedGates(journals []*Journal) {
	s.gateMu.Lock()
	defer s.gateMu.Unlock()
	for _, j := range journals {
		if _, ok := s.seen[j.RunUID]; !ok {
			s.noteGateLocked(j)
		}
	}
}

// ClosingRun names a run of the job that closes its overlap gate, empty when none does. It reads no file.
func (s *Store) ClosingRun(projectUID, jobUID string) string {
	s.gateMu.Lock()
	defer s.gateMu.Unlock()
	var first string
	for uid := range s.closing[gateKey(projectUID, jobUID)] {
		if first == "" || uid < first {
			first = uid
		}
	}
	return first
}

// readRuns lists the runs folder. Windows reports a file standing where the folder belongs as "path not found",
// which reads as an absent folder, so a listing that claims absence is checked against RunsReadable.
func (s *Store) readRuns() ([]os.DirEntry, error) {
	entries, err := os.ReadDir(s.dirs.Runs())
	if errors.Is(err, fs.ErrNotExist) {
		if rerr := s.RunsReadable(); rerr != nil {
			return nil, rerr
		}
	}
	return entries, err
}

// RunsReadable says whether the runs folder can be listed; a missing folder holds no runs and reads fine.
func (s *Store) RunsReadable() error {
	info, err := os.Stat(s.dirs.Runs())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder", s.dirs.Runs())
	}
	return nil
}

func NewStore(dirs Dirs, hooks Hooks) *Store {
	return &Store{dirs: dirs, hooks: hooks}
}

// RunDir is the run's folder: journal, prompt, session folder and output.
func (s *Store) RunDir(uid string) string { return filepath.Join(s.dirs.Runs(), uid) }

func (s *Store) path(uid string) string { return filepath.Join(s.RunDir(uid), "run.json") }

func (s *Store) lock(uid string) *sync.Mutex { return s.locks.get(uid) }

var ErrNoJournal = errors.New("no journal")

// errDamagedJournal marks a journal that was read but is not a valid one; a read failure is not damage and must not
// quarantine a healthy run.
var errDamagedJournal = errors.New("damaged journal")

func (s *Store) Load(uid string) (*Journal, error) {
	raw, err := readFile(s.path(uid))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoJournal
	}
	if err != nil {
		return nil, err
	}
	var j Journal
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, fmt.Errorf("journal of run %s: %w: %w", uid, errDamagedJournal, err)
	}
	if j.Version != 1 || j.RunUID != uid {
		return nil, fmt.Errorf("journal of run %s: %w: unsupported version or uid", uid, errDamagedJournal)
	}
	// Journals written before kata's shared reason list hold "needs_human".
	if j.Outcome != nil && j.Outcome.Hold == legacyHoldNeedsHuman {
		j.Outcome.Hold = HoldNeedsHuman
	}
	if j.Resume != nil && j.Resume.Hold == legacyHoldNeedsHuman {
		j.Resume.Hold = HoldNeedsHuman
	}
	return &j, nil
}

func (s *Store) Create(j *Journal, point string) error {
	l := s.lock(j.RunUID)
	l.Lock()
	defer l.Unlock()
	if _, err := os.Stat(s.path(j.RunUID)); err == nil {
		return fmt.Errorf("run %s already has a journal", j.RunUID)
	}
	return s.write(j, point)
}

// errUnchanged is what a change returns when it has nothing to save: Update then writes nothing and fires no save point.
var errUnchanged = errors.New("journal unchanged")

// Update loads the journal, applies change under the run's lock and saves it at the named point. A change that returns
// errUnchanged leaves the file as it is, and Update returns the journal and no error.
func (s *Store) Update(uid, point string, change func(*Journal) error) (*Journal, error) {
	l := s.lock(uid)
	l.Lock()
	defer l.Unlock()
	j, err := s.Load(uid)
	if err != nil {
		return nil, err
	}
	if err := change(j); errors.Is(err, errUnchanged) {
		return j, nil
	} else if err != nil {
		return nil, err
	}
	return j, s.write(j, point)
}

func (s *Store) write(j *Journal, point string) error {
	if s.killed.Load() {
		return fmt.Errorf("%w: no save at %s after it", ErrKilled, point) // a crashed worker saves nothing more
	}
	if s.hooks.FailSave != nil {
		if err := s.hooks.FailSave(point); err != nil {
			return err
		}
	}
	// <, > and & are written as they are: escaped, a summary full of them takes six times the room in the file.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(j); err != nil {
		return err
	}
	raw := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	if len(raw) > maxJournalBytes {
		return fmt.Errorf("journal of run %s is %d bytes, over the %d limit", j.RunUID, len(raw), maxJournalBytes)
	}
	dir := s.RunDir(j.RunUID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sync := func(dir string) error {
		s.noteGate(j) // the folder sync runs only once the rename landed, so the index follows the file at once, even if the sync then fails
		if s.hooks.FailDirSync != nil {
			if err := s.hooks.FailDirSync(point); err != nil {
				return err
			}
		}
		return syncDir(dir)
	}
	err := replaceFileSyncing(s.path(j.RunUID), raw, sync)
	if err != nil {
		return err
	}
	if s.hooks.AfterSave != nil {
		if err := s.hooks.AfterSave(point, j); err != nil {
			s.killed.Store(true)
			return fmt.Errorf("%w at %s: %w", ErrKilled, point, err)
		}
	}
	return nil
}

// replaceFile writes path durably: temp file, fsync, rename, folder sync (not on Windows). A failed folder sync fails
// the save though the file may already have been replaced; recovery handles either version (ADR-0006).
func replaceFile(path string, raw []byte) error { return replaceFileSyncing(path, raw, syncDir) }

// saveJSON writes v as the JSON file at path, creating its folder. A state file is plain data, so marshaling it cannot fail.
func saveJSON(path string, v any) error {
	raw, _ := json.Marshal(v)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return replaceFile(path, raw)
}

func replaceFileSyncing(path string, raw []byte, sync func(dir string) error) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(raw)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = renameInDir(dir, filepath.Base(name), filepath.Base(path))
	}
	if err != nil {
		_ = os.Remove(name)
		return err
	}
	return sync(dir)
}

// readFile and renameInDir go through os.Root, which on Windows opens files shareable for deletion and renames with
// POSIX semantics: a journal replaced while another goroutine or process reads it neither fails the write nor the read,
// as on Linux. os.ReadFile and os.Rename there make each refuse the other, and a refused read would quarantine a run.
func readFile(path string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.ReadFile(filepath.Base(path))
}

func renameInDir(dir, from, to string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.Rename(from, to)
}

// Scan reads every journal. A journal that cannot be read moves whole to quarantine/runs/<uid>, which vetoes that
// uid from then on (ADR-0006); the uids moved are returned. A run that fails for any other reason stays in place and
// is named in err, but the journals that could be read are still returned: one bad run must not blind every caller.
func (s *Store) Scan() (journals []*Journal, quarantined []string, err error) {
	entries, rerr := s.readRuns()
	if errors.Is(rerr, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if rerr != nil {
		return nil, nil, rerr
	}
	var failed []error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		j, lerr := s.Load(e.Name())
		if lerr == nil {
			journals = append(journals, j)
			continue
		}
		if errors.Is(lerr, ErrNoJournal) {
			continue
		}
		if !errors.Is(lerr, errDamagedJournal) {
			failed = append(failed, fmt.Errorf("run %s: %w", e.Name(), lerr)) // a read problem may pass; quarantine would veto the run forever
			continue
		}
		moved, qerr := s.quarantine(e.Name())
		if qerr != nil {
			failed = append(failed, fmt.Errorf("run %s: %w", e.Name(), qerr))
			continue
		}
		if moved {
			quarantined = append(quarantined, e.Name())
			if s.onQuarantine != nil {
				s.onQuarantine(e.Name())
			}
		}
	}
	return journals, quarantined, errors.Join(failed...)
}

// quarantine moves a run whose journal is damaged to quarantine, under the run's lock so a save in flight cannot
// write the run back after it moved. A journal that reads fine again under the lock (a save replaced it) stays.
func (s *Store) quarantine(uid string) (moved bool, err error) {
	l := s.lock(uid)
	l.Lock()
	defer l.Unlock()
	if _, lerr := s.Load(uid); !errors.Is(lerr, errDamagedJournal) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(s.Quarantined(uid)), 0o700); err != nil {
		return false, err
	}
	s.gateMu.Lock()
	s.saveLostLocked(uid, s.RunDir(uid)) // before the move, which takes it along: a crash in between loses nothing
	s.gateMu.Unlock()
	if err := os.Rename(s.RunDir(uid), s.Quarantined(uid)); err != nil {
		return false, err
	}
	s.moved.Store(uid, true)
	s.keepLostGate(uid)
	return true, nil
}

// lostRunFile, beside a quarantined journal that closes an overlap gate, holds what the journal no longer says.
const lostRunFile = "lost.json"

type lostRun struct {
	Gate string   `json:"gate"` // gateKey
	Last *Journal `json:"last"` // processPart
}

// keepLostGate keeps a run just moved to quarantine in its job's closing set until openLostGate. Its wake target is free at once.
func (s *Store) keepLostGate(uid string) {
	s.gateMu.Lock()
	defer s.gateMu.Unlock()
	if _, known := s.seen[uid]; known {
		s.saveLostLocked(uid, s.Quarantined(uid))
	} else {
		s.takeUpLostLocked(uid) // an earlier worker wrote the file and ended before the move
	}
	for key, set := range s.wakers {
		delete(set, uid)
		if len(set) == 0 {
			delete(s.wakers, key)
		}
	}
}

// saveLostLocked writes the lostRunFile of a quarantined run that closes a gate, for the next start. A write that fails is noted and
// done again by the next lostGates.
func (s *Store) saveLostLocked(uid, dir string) {
	for key, set := range s.closing {
		if _, ok := set[uid]; !ok {
			continue
		}
		if s.unsaved == nil {
			s.unsaved = map[string]struct{}{}
		}
		s.unsaved[uid] = struct{}{}
		if saveJSON(filepath.Join(dir, lostRunFile), lostRun{Gate: key, Last: s.last[uid]}) == nil {
			delete(s.unsaved, uid)
		}
		return
	}
}

// SeedLostGates takes up the quarantined runs whose gate an earlier worker left closed, with what it knew of their process.
func (s *Store) SeedLostGates() {
	for _, uid := range s.Quarantine() {
		s.gateMu.Lock()
		s.takeUpLostLocked(uid)
		s.gateMu.Unlock()
	}
}

func (s *Store) takeUpLostLocked(uid string) {
	raw, err := readFile(filepath.Join(s.Quarantined(uid), lostRunFile))
	var l lostRun
	if err != nil || json.Unmarshal(raw, &l) != nil || l.Gate == "" {
		return
	}
	s.moved.Store(uid, true)
	s.initGatesLocked()
	s.seen[uid] = struct{}{}
	if l.Last != nil {
		s.last[uid] = l.Last
	}
	if s.closing[l.Gate] == nil {
		s.closing[l.Gate] = map[string]struct{}{}
	}
	s.closing[l.Gate][uid] = struct{}{}
}

// lostGates are the quarantined runs that still close an overlap gate in the Project, or in any with "".
func (s *Store) lostGates(projectUID string) (uids []string) {
	s.gateMu.Lock()
	for uid := range s.unsaved {
		if _, moved := s.moved.Load(uid); moved { // a folder made ahead of the move would stand in its way
			s.saveLostLocked(uid, s.Quarantined(uid))
		}
	}
	for key, set := range s.closing {
		if projectUID == "" || strings.HasPrefix(key, gateKey(projectUID, "")) {
			uids = slices.AppendSeq(uids, maps.Keys(set))
		}
	}
	s.gateMu.Unlock()
	uids = slices.DeleteFunc(uids, func(uid string) bool { return !s.IsQuarantined(uid) })
	slices.Sort(uids)
	return uids
}

// lostProject is the Project uid of a quarantined run that closes a gate, "" when it is not known.
func (s *Store) lostProject(uid string) string {
	s.gateMu.Lock()
	defer s.gateMu.Unlock()
	for key, set := range s.closing {
		if _, ok := set[uid]; ok {
			project, _, _ := strings.Cut(key, "/")
			return project
		}
	}
	return ""
}

// lostNote says for the doctor that an abandoned run still holds its job back, "" when it does not.
func (s *Store) lostNote(uid string) string {
	if _, err := os.Stat(filepath.Join(s.Quarantined(uid), lostRunFile)); err != nil {
		return ""
	}
	return "; its job, if that forbids overlap, waits while its agent runs (`tern-kata worker status`)"
}

// openLostGate takes a quarantined run out of its job's closing set, for good.
func (s *Store) openLostGate(uid string) {
	s.gateMu.Lock()
	defer s.gateMu.Unlock()
	_ = os.Remove(filepath.Join(s.Quarantined(uid), lostRunFile)) // left behind, the next start proves the process again
	delete(s.unsaved, uid)
	for key, set := range s.closing {
		delete(set, uid)
		if len(set) == 0 {
			delete(s.closing, key)
		}
	}
}

func (s *Store) Quarantined(uid string) string { return filepath.Join(s.dirs.Quarantine(), uid) }

func (s *Store) Quarantine() []string {
	entries, _ := os.ReadDir(s.dirs.Quarantine())
	var uids []string
	for _, e := range entries {
		uids = append(uids, e.Name())
	}
	return uids
}

func (s *Store) IsQuarantined(uid string) bool {
	if _, ok := s.moved.Load(uid); ok {
		return true
	}
	_, err := os.Stat(s.Quarantined(uid))
	return err == nil
}

// acknowledgement is the marker saved inside a quarantined run's folder when someone has seen it (ADR-0006): the
// folder keeps vetoing the run, so nothing is deleted to unblock a job.
type acknowledgement struct {
	By string    `json:"by"`
	At time.Time `json:"at"`
}

func (s *Store) acknowledgementPath(uid string) string {
	return filepath.Join(s.Quarantined(uid), "acknowledged.json")
}

// Acknowledge records that by has seen the quarantined run's damaged journal. The folder stays and keeps its veto.
func (s *Store) Acknowledge(uid, by string, at time.Time) error {
	if !s.IsQuarantined(uid) {
		return fmt.Errorf("run %s is not in quarantine", uid)
	}
	return saveJSON(s.acknowledgementPath(uid), acknowledgement{By: by, At: at.UTC()})
}

// Acknowledged says who acknowledged the quarantined run, if anyone did.
func (s *Store) Acknowledged(uid string) (by string, ok bool) {
	raw, err := readFile(s.acknowledgementPath(uid))
	if err != nil {
		return "", false
	}
	var a acknowledgement
	if json.Unmarshal(raw, &a) != nil || a.By == "" {
		return "", false
	}
	return a.By, true
}

// Retain removes the folders of runs that are settled, fully reported and ended before cutoff (ADR-0006 "Retention").
// A held run, one with an unsent write and one still in flight stay, and so does a journal it cannot read (startup
// recovery owns quarantine). So does a run whose omp daemon still holds its lock, or may: removing its folder would take
// the daemon's socket and token from under it. The removed runs' mutexes are retired with them.
func (s *Store) Retain(cutoff time.Time) (removed []string, err error) {
	entries, err := s.readRuns()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if j, lerr := s.Load(e.Name()); lerr != nil || !expired(j, cutoff) {
			continue
		}
		l := s.lock(e.Name())
		l.Lock()
		// Read again under the run's lock: what was settled a moment ago is what is removed.
		if current, lerr := s.Load(e.Name()); lerr == nil && expired(current, cutoff) {
			// Asked right before removing, so a daemon is not missed for being asked about early.
			if held, herr := ompDaemonHeld(s.RunDir(e.Name())); held {
				err = errors.Join(err, herr)
			} else if rerr := os.RemoveAll(s.RunDir(e.Name())); rerr != nil {
				err = errors.Join(err, rerr)
			} else {
				s.locks.retire(e.Name())
				s.forgetGate(e.Name())
				removed = append(removed, e.Name())
			}
		}
		l.Unlock()
	}
	return removed, err
}

func expired(j *Journal, cutoff time.Time) bool {
	if !j.settled() || j.held() || j.Outcome == nil || !j.Outcome.At.Before(cutoff) {
		return false
	}
	for _, it := range j.Intents {
		if !it.Done {
			return false
		}
	}
	return true
}

// forgetGate drops a removed run from the overlap index. Only settled runs are removed, and those close no gate.
func (s *Store) forgetGate(uid string) {
	s.gateMu.Lock()
	defer s.gateMu.Unlock()
	delete(s.seen, uid)
}

// HeldRequest is a hold's inbox request: its exact words and who it went to ("" when it never found a recipient).
type HeldRequest struct {
	Recipient string `json:"recipient,omitempty"`
	Text      string `json:"text"`
}

// rememberHeldRequests saves the hold's request before the intents are reset.
func (j *Journal) rememberHeldRequests() {
	for _, it := range j.Intents {
		if it.Kind != IntentNotify {
			continue
		}
		h := HeldRequest{Recipient: it.Recipient, Text: it.Text}
		if !slices.Contains(j.HeldRequests, h) {
			j.HeldRequests = append(j.HeldRequests, h)
		}
	}
}
