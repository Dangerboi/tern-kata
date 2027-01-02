package model

import (
	"cmp"
	"encoding/json"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/Dangerboi/tern-kata/internal/program"
)

// A Crunch run works through a Project's ready Issues until none is left that can be worked on. Its lead is an interactive agent on
// the run's own Issue; crunch.json, beside teams.json, holds one record per run that has not ended, at most one per Project. The
// drive (a Pane's or the host half's) moves the records; the lead changes them through `tern-kata crunch-lead`.

type CrunchState string

const (
	// CrunchRunning starts Issues as the lead clears them.
	CrunchRunning CrunchState = "running"
	// CrunchPaused starts nothing and never ends by itself; CrunchRun.Pause says why.
	CrunchPaused CrunchState = "paused"
	// CrunchStopping starts nothing and ends once no Issue of the run is being worked and no close waits to be accepted, or its
	// lead is gone, or silent with nothing being worked.
	CrunchStopping CrunchState = "stopping"
)

// CrunchPause is why a run is paused. The two agent_ words are the worker's hold reasons for the same errors (ADR-0005).
type CrunchPause string

const (
	CrunchPauseAsked    CrunchPause = "asked"
	CrunchPauseLeadGone CrunchPause = "lead_gone"
	// CrunchPauseLeadSilent is the one pause that lifts by itself, with the lead's next command.
	CrunchPauseLeadSilent    CrunchPause = "lead_silent"
	CrunchPauseLeadUnreached CrunchPause = "lead_unreached"
	CrunchPauseQuota         CrunchPause = "agent_quota"
	CrunchPauseLogin         CrunchPause = "agent_login"
	CrunchPauseModel         CrunchPause = "agent_model"
	CrunchPauseKata          CrunchPause = "kata_outage"
	CrunchPauseCheckout      CrunchPause = "checkout"
	CrunchPauseSameFailure   CrunchPause = "same_failure"
	CrunchPauseGitHub        CrunchPause = "github_outage"
)

// CrunchDefaultFloor is the lowest priority a run takes without `--priority` or `--all`.
const CrunchDefaultFloor = 3

// CrunchSameFailures is how many Issues in a row that fail for one reason pause the run.
const CrunchSameFailures = 3

// CrunchFlags are the choices a run was started with. Priority is nil without `--priority`; Limit and Parallel are 0 for no cap.
type CrunchFlags struct {
	Label    string `json:"label,omitempty"`
	Priority *int   `json:"priority,omitempty"`
	All      bool   `json:"all,omitempty"`
	Limit    int    `json:"limit,omitempty"`
	Parallel int    `json:"parallel,omitempty"`
	Verify   bool   `json:"verify,omitempty"`
	// PR has the run push finished work and open a pull request for it; Merge, which includes PR, has it merge them.
	PR    bool `json:"pr,omitempty"`
	Merge bool `json:"merge,omitempty"`
	// FullAgents works each Issue with an agent in a terminal of its own instead of a subagent of the lead.
	FullAgents bool `json:"full_agents,omitempty"`
}

// Takes reports whether an Issue of this priority (nil: none) is at or above the floor.
func (f CrunchFlags) Takes(priority *int) bool {
	if f.All {
		return true
	}
	floor := CrunchDefaultFloor
	if f.Priority != nil {
		floor = *f.Priority
	}
	return priority != nil && *priority <= floor
}

// CrunchStage is where an Issue stands in the run.
type CrunchStage string

const (
	// CrunchPrepared: its design passed the list. Without an entry in CrunchRun.Issues an Issue is not prepared yet.
	CrunchPrepared CrunchStage = "prepared"
	// CrunchClaiming is saved before the Issue is claimed in Kata, so a crash between the two leaves a trace to settle.
	CrunchClaiming CrunchStage = "claiming"
	// CrunchWorking: claimed, its worktree made and its agent at work (or stopped with the lead, on a paused run).
	CrunchWorking CrunchStage = "working"
	// CrunchAside: a question came up in the work; its commits wait on its branch for the answer.
	CrunchAside CrunchStage = "aside"

	// CrunchMerging: its pull request is open and the run will merge it; the claim is kept.
	CrunchMerging CrunchStage = "merging"

	// The stages below end the Issue for this run.

	// CrunchParked: it waits on a pull request the person merges.
	CrunchParked CrunchStage = "parked"

	CrunchClosed CrunchStage = "closed"
	// CrunchHanded: handed to the person with a reason; Finished tells finished work that waits for a merge from the rest.
	CrunchHanded CrunchStage = "handed"
	// CrunchSkipped: released after a failed try, or left without an answer.
	CrunchSkipped CrunchStage = "skipped"
	// CrunchPassed: another session has it, or took it before the run did.
	CrunchPassed CrunchStage = "passed"
)

// Ended reports whether the run is through with the Issue.
func (s CrunchStage) Ended() bool {
	return s == CrunchClosed || s == CrunchHanded || s == CrunchSkipped || s == CrunchPassed || s == CrunchParked
}

// Held reports whether the run holds the Issue's claim in Kata.
func (s CrunchStage) Held() bool {
	return s == CrunchClaiming || s == CrunchWorking || s == CrunchAside || s == CrunchMerging
}

// CrunchCloser says who closes an Issue as done: its own agent, or the run once a confirmation, a PR or a merge is there.
type CrunchCloser string

const (
	CrunchAgentCloses CrunchCloser = "agent"
	CrunchRunCloses   CrunchCloser = "run"
)

// CrunchOwed is what the lead of a run still has to do about an Issue that ended.
type CrunchOwed string

const (
	// CrunchOwesAccept: the close waits for the lead to read the report and run `finish`, and keeps the run from ending.
	CrunchOwesAccept CrunchOwed = "accept"
	// CrunchOwesReading: `next` has to say once how the Issue ended, so that the lead stops what still works on it.
	CrunchOwesReading CrunchOwed = "read"
)

// CrunchIssue is an Issue the run prepared or took. Files are the ones its design names; HeldFor are the ids of open questions whose
// answer could affect it. Tried says that its one try was used up. VerifyBefore is `verify.required` as it was before the run set
// it, nil when the run did not set it.
type CrunchIssue struct {
	UID      string       `json:"uid"`
	Ref      string       `json:"ref"`
	Title    string       `json:"title,omitempty"`
	Stage    CrunchStage  `json:"stage"`
	Files    []string     `json:"files,omitempty"`
	HeldFor  []string     `json:"held_for,omitempty"`
	Closer   CrunchCloser `json:"closer,omitempty"`
	Worktree string       `json:"worktree,omitempty"`
	Branch   string       `json:"branch,omitempty"`
	// Checkout and Base are the checkout the worktree was made from and the branch it started at.
	Checkout string `json:"checkout,omitempty"`
	Base     string `json:"base,omitempty"`
	// Agent is the name the lead gives the Issue's subagent; a second try has another one.
	Agent string `json:"agent,omitempty"`
	// StartCommit is where the Issue's branch stood when the work on it began: a finished commit lies past it.
	StartCommit string `json:"start_commit,omitempty"`
	// LeadBlock is the block of the lead that started the Issue's subagent; a lead in another block inherited the work.
	LeadBlock string `json:"lead_block,omitempty"`
	// Owed is what the lead still has to do about how the Issue ended.
	Owed CrunchOwed `json:"owed,omitempty"`
	// ClosedAt is when the close recorded on the Issue was made, which tells it from a later one. Nil when the run did not read it.
	ClosedAt *time.Time `json:"closed_at,omitempty"`
	// ClosedPrepared says that the Issue was closed while it was prepared: open again, it is worked like any other.
	ClosedPrepared bool   `json:"closed_prepared,omitempty"`
	Commit         string `json:"commit,omitempty"`
	Finished       bool   `json:"finished,omitempty"`
	// Fetch is the command, as a code span, that brings the finished branch into Checkout, "" when it is there already, as with a git worktree. It is
	// looked up for the run's summary alone.
	Fetch string `json:"-"`
	// PRPending says that `finish` took the work and no `pr` followed yet. Commit alone does not: a run made before this
	// field kept the finished commit of an Issue it reopened.
	PRPending    bool            `json:"pr_pending,omitempty"`
	Tried        bool            `json:"tried,omitempty"`
	Reason       string          `json:"reason,omitempty"`
	Confirmer    string          `json:"confirmer,omitempty"`
	VerifyBefore *bool           `json:"verify_before,omitempty"`
	PR           *CrunchPR       `json:"pr,omitempty"`
	Progress     *CrunchProgress `json:"progress,omitempty"`
	// Block is the terminal of its own agent in a run with full agents.
	Block string `json:"block,omitempty"`
	// Teammates are the names its agents of their own write under, so that the claim and the close of one are the run's.
	Teammates []string `json:"teammates,omitempty"`
	// Launching says that an agent of its own is being started and no block is recorded yet; one left set by a start that failed
	// or died means an agent may run that nothing names.
	Launching bool `json:"launching,omitempty"`
	// Replaced says that an agent of its own that was gone has had another started in its place, which happens once.
	Replaced  bool       `json:"replaced,omitempty"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	// StartSign is renewed by a `start` while it runs; a claim whose sign is old was left by one that died.
	StartSign *time.Time `json:"start_sign,omitempty"`
	// Reopened says why the close of the Issue was refused and it was reopened. RefusedAt is when that close was made and
	// RefusalTold that the lead was told of it.
	Reopened    string     `json:"reopened,omitempty"`
	RefusedAt   *time.Time `json:"refused_at,omitempty"`
	RefusalTold bool       `json:"refusal_told,omitempty"`
	// Refuted says that the second agent refuted the design, which has to be prepared again. What it was held for stays.
	Refuted bool `json:"refuted,omitempty"`
	// DesignCheck is the comment of the second agent's check of the design under `--verify`.
	DesignCheck string `json:"design_check,omitempty"`

	Extra map[string]json.RawMessage `json:"-"`
}

// CrunchPublished is what was last written on the run's Issue about its progress, and when.
type CrunchPublished struct {
	At    time.Time   `json:"at"`
	State CrunchState `json:"state"`
	Pause CrunchPause `json:"pause,omitempty"`
	Body  string      `json:"body"`
}

// CrunchForm is one form of questions for the person: their ids, and whether nothing else could start when it was shown.
type CrunchForm struct {
	IDs  []string `json:"ids"`
	Last bool     `json:"last,omitempty"`
	// Posed says that the lead's turn ended normally after `next` printed the form, so a lead that asks in its chat has asked.
	Posed bool `json:"posed,omitempty"`
}

// CrunchWait is a wait inside a turn that the lead's program reports: when it began and when it was last reported.
type CrunchWait struct {
	Since time.Time `json:"since"`
	Said  time.Time `json:"said"`
	// Form says that a question form is open, else the lead waits for subagents.
	Form bool `json:"form,omitempty"`
}

type CrunchQuestionState string

const (
	// CrunchWaiting: not asked yet, or asked without an answer. Asked counts the forms it was in.
	CrunchWaiting  CrunchQuestionState = "waiting"
	CrunchAnswered CrunchQuestionState = "answered"
	// CrunchUnanswered: asked again when nothing else could start, without an answer. It is over for this run.
	CrunchUnanswered CrunchQuestionState = "unanswered"
	// CrunchReplaced: another question took its place.
	CrunchReplaced CrunchQuestionState = "replaced"
)

// CrunchQuestion is a question for the person. It and its answer are also comments on its Issue.
type CrunchQuestion struct {
	ID             string              `json:"id"`
	IssueUID       string              `json:"issue_uid"`
	IssueRef       string              `json:"issue_ref"`
	Text           string              `json:"text"`
	Findings       string              `json:"findings,omitempty"`
	Options        []string            `json:"options,omitempty"`
	Recommendation string              `json:"recommendation,omitempty"`
	State          CrunchQuestionState `json:"state"`
	Asked          int                 `json:"asked,omitempty"`
	Answer         string              `json:"answer,omitempty"`
	Replaces       string              `json:"replaces,omitempty"`
	// Comment is the Kata comment that holds the question.
	Comment string `json:"comment,omitempty"`
	// PutOff says the person set it aside on the Crunch Page, so that taking all recommendations leaves it open.
	PutOff bool `json:"put_off,omitempty"`

	Extra map[string]json.RawMessage `json:"-"`
}

// CrunchPR is the pull request of an Issue's pushed work, opened by the run or found open (see Opened). Head is the commit the run pushed last. Behind and Failing say what keeps it
// from its merge and is the lead's to mend; FixRounds counts the rounds after a failing check. Note is why the person has to merge it.
type CrunchPR struct {
	URL       string     `json:"url"`
	Number    int        `json:"number"`
	Repo      string     `json:"repo"`
	Head      string     `json:"head"`
	Behind    bool       `json:"behind,omitempty"`
	Failing   []string   `json:"failing,omitempty"`
	FixRounds int        `json:"fix_rounds,omitempty"`
	Note      string     `json:"note,omitempty"`
	LookedAt  *time.Time `json:"looked_at,omitempty"`
	// PushedAt is when Head was pushed: a PR without checks only counts as passing some minutes after it.
	PushedAt *time.Time `json:"pushed_at,omitempty"`
	// Base is the branch of Repo the pull request goes into, Remote the checkout's remote that has it.
	Base   string `json:"base,omitempty"`
	Remote string `json:"remote,omitempty"`
	// Checks are the names of the checks seen on the pull request, which a later head has to have run too before a merge.
	Checks []string `json:"checks,omitempty"`
	// Opened says this run opened the pull request, which it then may merge. GreenSince is since when looks at Head have found
	// Green, its complete set of passed checks, with nothing running. Refused counts the merges of Head GitHub turned down.
	Opened     bool       `json:"opened,omitempty"`
	Green      []string   `json:"green,omitempty"`
	GreenSince *time.Time `json:"green_since,omitempty"`
	Refused    int        `json:"refused,omitempty"`
	// Claim is the confirmed claim comment on the Issue that names Head, cited when the merged pull request closes it.
	Claim string `json:"claim,omitempty"`
	// Conflict says it cannot be merged into its base; Moved that its branch on GitHub no longer stands at Head; Waits what else a
	// merge waits for; MergingAt since when a merge of it is under way.
	Conflict  bool       `json:"conflict,omitempty"`
	Moved     bool       `json:"moved,omitempty"`
	Waits     string     `json:"waits,omitempty"`
	MergingAt *time.Time `json:"merging_at,omitempty"`
	// ClaimID tells the claim of MergingAt from a later one. CalledAt is set once the merge call under that claim is let out:
	// from then on the run can no longer be held back from merging it.
	ClaimID  string     `json:"claim_id,omitempty"`
	CalledAt *time.Time `json:"called_at,omitempty"`
	// AfterGap says of a look in progress that it follows no other closely: it is the first after a sleep or a resume. It is
	// not saved.
	AfterGap bool `json:"-"`
	// UnfoundSince is since when GitHub has said merged with no merge commit of it in the base.
	UnfoundSince *time.Time `json:"unfound_since,omitempty"`
	// BlockedSince is since when GitHub's rules have blocked the merge with nothing running; DeniedSince since when GitHub has
	// refused to let the run read it. Unwatched says that the run is through with a pull request whose Issue it handed over or
	// skipped.
	BlockedSince *time.Time `json:"blocked_since,omitempty"`
	DeniedSince  *time.Time `json:"denied_since,omitempty"`
	Unwatched    bool       `json:"unwatched,omitempty"`
}

// CrunchProgress is what the drive last saw of the work on an Issue. Mark changes with every sign of work; Still counts the looks in a
// row that found the same one. Running is a tool call that has been going on since then. Recovered says that the one recovery was used.
type CrunchProgress struct {
	Mark      string     `json:"mark,omitempty"`
	Still     int        `json:"still,omitempty"`
	LookedAt  *time.Time `json:"looked_at,omitempty"`
	ActiveAt  *time.Time `json:"active_at,omitempty"`
	Running   *time.Time `json:"running,omitempty"`
	Recovered bool       `json:"recovered,omitempty"`
	// StuckAt is when a look last found the agent stuck; it says nothing while Still is short of that.
	StuckAt *time.Time `json:"stuck_at,omitempty"`
	// Report is the newest comment of the agent at the latest look, "" for none; Told the last one the lead was told of.
	Report string `json:"report,omitempty"`
	Told   string `json:"told,omitempty"`
	// Mend is the head of the pull request the lead was last told to put right, and MendLead the block of that lead.
	Mend     string `json:"mend,omitempty"`
	MendLead string `json:"mend_lead,omitempty"`
	// MendAt is when the lead was first told of Mend: what the agent wrote before is no report on it.
	MendAt *time.Time `json:"mend_at,omitempty"`
}

// CrunchOutage is a row of failed calls: when the first and the latest of them failed.
type CrunchOutage struct {
	Since  time.Time `json:"since"`
	Latest time.Time `json:"latest"`
	// UID is the Issue whose pull request could not be read: only reading that one again ends the row.
	UID string `json:"uid,omitempty"`
}

// CrunchRaise is an Attention request the run raised on an Issue with a waiting question: the address it went to and the sender the
// request reads as.
type CrunchRaise struct {
	IssueUID string `json:"issue_uid"`
	Address  string `json:"address"`
	From     string `json:"from"`
	// Question is the latest question of the Issue when the request was written.
	Question string `json:"question,omitempty"`
}

// Claimant is the actor the run claims its Issues as: the lead's, so that what works beside it in the lead's session, such as
// kata-plugin, sees the claims as the lead's own and can pass them on to its subagents.
func (r CrunchRun) Claimant() string {
	return cmp.Or(r.LeadActor, r.Actor)
}

// CrunchRun is one record of crunch.json.
type CrunchRun struct {
	IssueUID  string `json:"issue_uid"`
	IssueRef  string `json:"issue_ref"`
	ProjectID int64  `json:"project_id"`
	Project   string `json:"project"`
	Actor     string `json:"actor"`
	// LeadActor is the actor the lead and its subagents write as, when agent.toml gives them one; see Claimant.
	LeadActor string `json:"lead_actor,omitempty"`
	// LeadProgram is the lead's program, "" for omp.
	LeadProgram program.Program `json:"lead_program,omitempty"`
	Flags       CrunchFlags     `json:"flags"`
	State       CrunchState     `json:"state"`
	Pause       CrunchPause     `json:"pause,omitempty"`
	PauseNote   string          `json:"pause_note,omitempty"`

	LeadBlock    string `json:"lead_block,omitempty"`
	LeadAddress  string `json:"lead_address,omitempty"`
	LeadTeammate string `json:"lead_teammate,omitempty"`
	// PastTeammates are those of the leads this one replaced, which claims they made may still carry.
	PastTeammates []string `json:"past_teammates,omitempty"`
	// Checkout is the folder the lead works in; CheckoutBefore maps each file that had changes there at the start to its content hash.
	Checkout       string            `json:"checkout,omitempty"`
	CheckoutBefore map[string]string `json:"checkout_before,omitempty"`
	// CheckoutUnread says the checkout could not be read at the start, so what changed since cannot be told.
	CheckoutUnread bool `json:"checkout_unread,omitempty"`
	// LeadStarting is set while a lead is being started; meanwhile a resume starts none.
	LeadStarting *time.Time `json:"lead_starting,omitempty"`
	// Stopped says that the person stopped the run.
	Stopped   bool             `json:"stopped,omitempty"`
	Published *CrunchPublished `json:"published,omitempty"`

	// Offered are the Issues `next` told the lead to prepare, one of which may be closed without ever getting an entry.
	Offered []CrunchOffer `json:"offered,omitempty"`
	// DroveAt is when a drive last looked at the run, to the minute; see Drove.
	DroveAt *time.Time `json:"drove_at,omitempty"`
	// ToldAt is when the first message since the lead's last command reached it; a lead that leaves it unanswered is silent.
	ToldAt *time.Time `json:"told_at,omitempty"`
	// UnsentSince is when messages to the lead began to fail, and UnsentWhy the last reason.
	UnsentSince *time.Time `json:"unsent_since,omitempty"`
	UnsentWhy   string     `json:"unsent_why,omitempty"`
	// Unheard says, on a stopping run, why its lead counts as silent; "" while it does not.
	Unheard string `json:"unheard,omitempty"`
	// LeadSessions are the sessions of its program that `crunch-lead` was run in: kata-plugin names the one that delegated a
	// claim.
	LeadSessions []string `json:"lead_sessions,omitempty"`
	// LeadWait is what the lead's program says of it: it waits inside a turn, for a question form or for its subagents, and
	// runs no command until that ends. LeadExcused says how long that keeps it from counting as silent.
	LeadWait *CrunchWait `json:"lead_wait,omitempty"`
	// WakeAgents says that a provider error reached an agent of its own while the run was paused for another reason, so the
	// agents are told to go on once it runs.
	WakeAgents bool `json:"wake_agents,omitempty"`

	Issues    []CrunchIssue    `json:"issues,omitempty"`
	Questions []CrunchQuestion `json:"questions,omitempty"`
	// Started counts the Issues whose work on the code was started, which `--limit` caps.
	Started int `json:"started,omitempty"`
	// FailReason and FailCount are the current row of Issues that failed for one reason.
	FailReason string `json:"fail_reason,omitempty"`
	FailCount  int    `json:"fail_count,omitempty"`
	// LeadSeen is when the lead last used `crunch-lead`; Nudged is the plan the lead was last told about.
	LeadSeen *time.Time `json:"lead_seen,omitempty"`
	Nudged   string     `json:"nudged,omitempty"`
	// NudgedAt is when it was told, so that a lead that stays idle is told again.
	NudgedAt *time.Time `json:"nudged_at,omitempty"`
	// Asking is the form `next` told the lead to show and `asked` has not yet counted.
	Asking *CrunchForm `json:"asking,omitempty"`
	// Inbox is the address the person reads Attention requests at, "" for their actor. Raised are the requests the run raised there,
	// which are the only ones it clears.
	Inbox  string        `json:"inbox,omitempty"`
	Raised []CrunchRaise `json:"raised,omitempty"`
	// EndingAt is set by the one caller that is ending the run; one that crashed leaves it to another once it is old.
	EndingAt *time.Time `json:"ending_at,omitempty"`

	// MayMerge is GitHub's answer at the start, for the repository MergeRepo the pull requests go to; MergeNote says why not.
	MayMerge  bool   `json:"may_merge,omitempty"`
	MergeRepo string `json:"merge_repo,omitempty"`
	MergeNote string `json:"merge_note,omitempty"`
	// BaseRemote and BaseBranch are what a run that opens pull requests fetches, and starts its new branches from.
	BaseRemote string `json:"base_remote,omitempty"`
	BaseBranch string `json:"base_branch,omitempty"`
	// GitHubDown is the current row of `gh` calls that failed while merging, nil while GitHub answers.
	GitHubDown *CrunchOutage `json:"github_down,omitempty"`

	StartedAt time.Time `json:"started_at"`
	// DaemonUID and DaemonName are the daemon the run was started on, as on a Team.
	DaemonUID  string `json:"daemon_uid,omitempty"`
	DaemonName string `json:"daemon_name,omitempty"`

	Extra map[string]json.RawMessage `json:"-"`
}

// Program is the program of the run's lead.
func (r *CrunchRun) Program() program.Program {
	return cmp.Or(r.LeadProgram, program.Omp)
}

// CrunchOffer is an Issue the lead was told to prepare.
type CrunchOffer struct {
	UID   string `json:"uid"`
	Ref   string `json:"ref"`
	Title string `json:"title,omitempty"`
}

// Issue is the run's entry for the Issue uid, nil when it has none.
func (r *CrunchRun) Issue(uid string) *CrunchIssue {
	i := slices.IndexFunc(r.Issues, func(t CrunchIssue) bool { return t.UID == uid })
	if i < 0 {
		return nil
	}
	return &r.Issues[i]
}

// Question is the run's question id, nil when it has none.
func (r *CrunchRun) Question(id string) *CrunchQuestion {
	i := slices.IndexFunc(r.Questions, func(q CrunchQuestion) bool { return q.ID == id })
	if i < 0 {
		return nil
	}
	return &r.Questions[i]
}

type (
	crunchIssueRecord    CrunchIssue
	crunchQuestionRecord CrunchQuestion
	crunchRunRecord      CrunchRun
)

var (
	crunchIssueFields    = sync.OnceValue(func() map[string]bool { return JSONFieldNames(reflect.TypeFor[crunchIssueRecord]()) })
	crunchQuestionFields = sync.OnceValue(func() map[string]bool { return JSONFieldNames(reflect.TypeFor[crunchQuestionRecord]()) })
	crunchRunFields      = sync.OnceValue(func() map[string]bool { return JSONFieldNames(reflect.TypeFor[crunchRunRecord]()) })
)

func (t *CrunchIssue) UnmarshalJSON(raw []byte) (err error) {
	t.Extra, err = UnmarshalKeepingExtra(raw, (*crunchIssueRecord)(t), crunchIssueFields())
	return err
}

func (t CrunchIssue) MarshalJSON() ([]byte, error) {
	return MarshalWithExtra(crunchIssueRecord(t), t.Extra)
}

func (q *CrunchQuestion) UnmarshalJSON(raw []byte) (err error) {
	q.Extra, err = UnmarshalKeepingExtra(raw, (*crunchQuestionRecord)(q), crunchQuestionFields())
	return err
}

func (q CrunchQuestion) MarshalJSON() ([]byte, error) {
	return MarshalWithExtra(crunchQuestionRecord(q), q.Extra)
}

func (r *CrunchRun) UnmarshalJSON(raw []byte) (err error) {
	r.Extra, err = UnmarshalKeepingExtra(raw, (*crunchRunRecord)(r), crunchRunFields())
	return err
}

func (r CrunchRun) MarshalJSON() ([]byte, error) {
	return MarshalWithExtra(crunchRunRecord(r), r.Extra)
}

// CrunchCandidate is an open Issue of the Project as Kata shows it, with what the order and the scope need.
type CrunchCandidate struct {
	UID       string
	Ref       string
	Title     string
	ParentUID string
	Priority  *int
	Labels    []string
	Owner     string
	// Ready is Kata's own answer: not blocked, not scheduled ahead, not someday.
	Ready     bool
	BlockedBy []string // uids of all its blockers, closed ones and other Projects' included
	// Finished, Merged and ChangesAsked describe the work an earlier run finished on it: that it did, that its commit is where the
	// repo's rules count it as done, and that the person replied on it since.
	Finished     bool
	Merged       bool
	ChangesAsked bool
	// Unpulled says that merged work is not yet in the branch a new worktree starts from.
	Unpulled bool
	PRURL    string
	// Unreadable says why the run cannot read enough of the Issue to take it, "" when it can.
	Unreadable string
	// ClosedBlockers are those of BlockedBy that are closed.
	ClosedBlockers []string
	// Unmerged are the refs of its closed blockers whose finished work is not merged, so work on it would start without their code.
	Unmerged []string
	// UnmergedChildren are the refs of its children closed as done whose finished work is not merged.
	UnmergedChildren []string
	// Unchecked says, by ref, why one of the two could not be checked.
	Unchecked map[string]string
	// RunIssue marks a Crunch run's own Issue, Plan one the todo mirror made, InTeam a child of a parent with a Team here.
	RunIssue bool
	Plan     bool
	InTeam   bool
}

// CrunchLeft is an Issue the run leaves out, or cannot start now, and why.
type CrunchLeft struct {
	UID string `json:"uid"`
	Ref string `json:"ref"`
	Why string `json:"why"`
}

// CrunchPlan is what the run can do now, from its record and the Issues in Kata (PlanCrunch).
type CrunchPlan struct {
	// Message is what `crunch-lead next` says of the message the lead's address held.
	Message string `json:"-"`
	// Prepare are Issues in run order that have no design yet; Start those that may start now, side by side.
	Prepare []CrunchCandidate `json:"prepare,omitempty"`
	Start   []CrunchCandidate `json:"start,omitempty"`
	// Ask are the ids of the questions to ask now, the one that holds up most first; Holds maps each to the refs it holds up.
	Ask   []string            `json:"ask,omitempty"`
	Holds map[string][]string `json:"holds,omitempty"`
	// Close are Issues of earlier runs whose finished work has been merged since.
	Close []CrunchCandidate `json:"close,omitempty"`
	// Check are Issues whose design waits for a second agent's check.
	Check   []CrunchCandidate `json:"check,omitempty"`
	Working []string          `json:"working,omitempty"`
	Waiting []CrunchLeft      `json:"waiting,omitempty"`
	LeftOut []CrunchLeft      `json:"left_out,omitempty"`
	// BelowFloor counts the Issues only the priority floor leaves out.
	BelowFloor int `json:"below_floor,omitempty"`
	// Unlabelled says that the run asks for a label no open Issue has.
	Unlabelled bool `json:"-"`
	// Mend are Issues whose pull request is behind its base or has a failing check, Stuck those whose agent shows no progress.
	Mend  []CrunchLeft `json:"mend,omitempty"`
	Stuck []CrunchLeft `json:"stuck,omitempty"`
	// Merging are the Issues whose pull request the run is still to merge.
	Merging []string `json:"merging,omitempty"`
	// AskLast says that nothing is worked and no merge is to come while Ask is put to the person: an unanswered question
	// that was in an earlier form is then over for this run.
	AskLast bool `json:"ask_last,omitempty"`
	// Unaccepted are the closed Issues whose report the lead has not accepted.
	Unaccepted []string `json:"unaccepted,omitempty"`
	// Done says that nothing is being worked, nothing is left to prepare, ask, start or close, and every close is accepted.
	Done bool `json:"done,omitempty"`
}
