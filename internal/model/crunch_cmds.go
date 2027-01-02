package model

import (
	"errors"
	"strings"
	"time"
)

// StartCrunch asks the gateway to start a run in the Project, or to resume its paused one: the run Issue and the record, then the
// lead where Placement says. Resuming keeps the flags the run was started with; a lead still there is kept, and Placement counts only
// when a new one is needed.
type StartCrunch struct {
	// Connection is the daemon connection the start was asked on (see StartAgent).
	Connection                  int
	Workspace, PaneBlock, Actor string
	ProjectID                   int64
	ProjectName                 string
	Flags                       CrunchFlags
	Placement                   AgentPlacement
	// Resume refuses to start a new run, and its absence to resume one: the caller has read which it is.
	Resume bool
	// Inbox is the address the person reads Attention requests at, "" for Actor.
	Inbox string
}

func (StartCrunch) cmd() {}

// CrunchStarted answers StartCrunch. Existing is the Project's run that kept another from starting.
type CrunchStarted struct {
	// Connection is the command's; an answer from an older one is dropped.
	Connection int
	// NotSent says the daemon connection changed before the start was sent.
	NotSent bool

	Run      CrunchRun
	Resumed  bool
	Lead     AgentEntry
	Existing *CrunchRun
	Runs     []CrunchRun
	// Note is worded for a Notice: something that went wrong after the start and stopped nothing.
	Note string
	Err  error
}

func (CrunchStarted) msg() {}

// SetCrunchState asks the gateway to pause or stop a run. Resuming is StartCrunch, since it may need a new lead.
type SetCrunchState struct {
	Connection                    int
	Workspace, IssueUID, IssueRef string
	Stop                          bool
}

func (SetCrunchState) cmd() {}

// CrunchStateSet answers SetCrunchState. Ended says that a stop found nothing being worked and ended the run at once.
type CrunchStateSet struct {
	Connection int
	NotSent    bool

	IssueRef string
	Stop     bool
	Ended    bool
	Summary  string
	// Merging are the Issues whose merge was already under way, which the pause or stop does not hold back.
	Merging []string
	Runs    []CrunchRun
	Err     error
}

// MergeUnderWay says that in words, "" when no merge was under way.
func (s CrunchStateSet) MergeUnderWay() string {
	if len(s.Merging) == 0 {
		return ""
	}
	return " A merge of " + strings.Join(s.Merging, ", ") + " had already been started: this does not hold it back, and only the pull request says whether it went through."
}

func (CrunchStateSet) msg() {}

// PreviewCrunch asks what a run with these flags would do. It reads Kata only.
type PreviewCrunch struct {
	Connection int
	Workspace  string
	ProjectID  int64
	Flags      CrunchFlags
}

func (PreviewCrunch) cmd() {}

type CrunchPreviewed struct {
	Connection int

	ProjectID int64
	Flags     CrunchFlags
	Plan      CrunchPlan
	// Merging says, for a preview with --merge, whether the person may merge.
	Merging string
	Err     error
}

func (CrunchPreviewed) msg() {}

// DriveCrunch asks the gateway to move every run of crunch.json forward, with no Pane as DriveTeams.Headless (see there for Exited and
// HostLoadedAt) or from a Pane. It starts no agent.
type DriveCrunch struct {
	Connection       int
	Workspace, Actor string
	Exited           []string
	Headless         bool
	HostLoadedAt     time.Time
}

func (DriveCrunch) cmd() {}

// CrunchDriven answers DriveCrunch: the records as they stand, a line for each run that paused or ended, and what went wrong.
type CrunchDriven struct {
	Connection int
	NotSent    bool

	Runs     []CrunchRun
	Lines    []string
	Failures []string
	Err      error
}

func (CrunchDriven) msg() {}

// CrunchLeadVerb is one `tern-kata crunch-lead` command.
type CrunchLeadVerb string

const (
	CrunchLeadState         CrunchLeadVerb = "state"
	CrunchLeadNext          CrunchLeadVerb = "next"
	CrunchLeadPrepared      CrunchLeadVerb = "prepared"
	CrunchLeadQuestion      CrunchLeadVerb = "question"
	CrunchLeadHold          CrunchLeadVerb = "hold"
	CrunchLeadAsked         CrunchLeadVerb = "asked"
	CrunchLeadAnswer        CrunchLeadVerb = "answer"
	CrunchLeadStart         CrunchLeadVerb = "start"
	CrunchLeadFinish        CrunchLeadVerb = "finish"
	CrunchLeadFail          CrunchLeadVerb = "fail"
	CrunchLeadHandOver      CrunchLeadVerb = "hand-over"
	CrunchLeadProviderError CrunchLeadVerb = "provider-error"
	CrunchLeadPR            CrunchLeadVerb = "pr"
	CrunchLeadRecover       CrunchLeadVerb = "recover"
	CrunchLeadActivity      CrunchLeadVerb = "activity"
	// CrunchLeadWaiting is the lead's program saying that the lead waits inside a turn, or with Over that it no longer does.
	CrunchLeadWaiting CrunchLeadVerb = "waiting"
	// CrunchLeadTurnOver is the lead's program saying that the lead's turn ended, with Cut not normally.
	CrunchLeadTurnOver CrunchLeadVerb = "turn-over"
)

// CrunchLeadCall asks the gateway to do what the lead of the run RunUID asked. Only the fields its verb takes are set.
type CrunchLeadCall struct {
	Workspace, RunUID string
	// Session is the omp session the command runs in, "" when it is not known.
	Session string
	Verb    CrunchLeadVerb
	Ref     string
	Files   []string
	Design  string
	// Questions are the ids `--hold` and `--for` name; Question is the one `question` adds.
	Questions   []string
	Question    CrunchQuestion
	QuestionID  string
	Text        string
	Recommended bool
	Closer      CrunchCloser
	Confirmer   string
	Commit      string
	Tests       []string
	Reason      string
	Status      int
	Agent       string
	Title       string
	// Body is the pull request's body, from `pr --body-file`.
	Body  string
	Brief string
	// Worker is the agent name of a run's worker when the call comes from its session, which may only report on itself.
	Worker string
	// Running says that a tool call of the agent has been going on for a while.
	Running bool
	// Over says that the wait a `waiting` reported has ended.
	Over bool
	// Form says that what a `waiting` reports is a question form that is open.
	Form bool
	// Cut says that the turn a `turn-over` reports was cut short, by the person or by an error.
	Cut bool
	// Again redoes a `start` of an Issue being worked; JSON says the answer is read as data, which carries no words.
	Again, JSON bool
}

func (CrunchLeadCall) cmd() {}

// CrunchLeadAnswered answers CrunchLeadCall: Text is what the lead reads, Plan and Run what `--json` prints. Err is a refusal or a failure,
// in a sentence that says what to do.
type CrunchLeadAnswered struct {
	Text string
	Run  CrunchRun
	Plan CrunchPlan
	Err  error
}

func (CrunchLeadAnswered) msg() {}

// ErrNoProjectFolder says that nothing names a folder of this host for the Project.
var ErrNoProjectFolder = errors.New("no checkout is known")
