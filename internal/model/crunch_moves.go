package model

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The moves of a Crunch record. Each one checks the stage it leaves, so that of two processes making the same move on the same
// file one wins and the other is told why it did not.

// CrunchMoveError is a move the record does not allow as it stands; Reason is a sentence for people.
type CrunchMoveError struct{ Reason string }

func (e *CrunchMoveError) Error() string { return e.Reason }

func refused(format string, args ...any) error {
	return &CrunchMoveError{Reason: fmt.Sprintf(format, args...)}
}

// CrunchBegin is what a start of the work on an Issue records. An empty field leaves what the Issue already has.
type CrunchBegin struct {
	Worktree  string
	Branch    string
	Checkout  string
	Base      string
	Agent     string
	Closer    CrunchCloser
	Confirmer string
	// VerifyBefore is `verify.required` as it is now, nil when the run does not set it.
	VerifyBefore *bool
}

// entry is the run's entry for uid when it stands in one of the stages; what is the move, as in "cannot be closed".
func (r *CrunchRun) entry(uid, what string, stages ...CrunchStage) (*CrunchIssue, error) {
	t := r.Issue(uid)
	if t == nil {
		return nil, refused("The run has not prepared that Issue, so it cannot be %s.", what)
	}
	if !slices.Contains(stages, t.Stage) {
		return nil, refused("%s is %s, so it cannot be %s.", t.Ref, t.Stage, what)
	}
	return t, nil
}

// Prepare records that the design of an Issue passed the list. An Issue prepared again takes the new design; what it was held
// for stays.
func (r *CrunchRun) Prepare(uid, ref, title string, files, hold []string) error {
	t := r.Issue(uid)
	if t != nil && t.Stage != CrunchPrepared {
		return refused("%s is %s, so it cannot be prepared.", t.Ref, t.Stage)
	}
	if err := r.holdable(hold); err != nil {
		return err
	}
	if t == nil {
		r.Issues = append(r.Issues, CrunchIssue{UID: uid, Stage: CrunchPrepared})
		t = &r.Issues[len(r.Issues)-1]
	}
	t.Ref, t.Title, t.Files = ref, title, slices.Clone(files)
	t.holdFor(hold)
	return nil
}

// holdable refuses to hold an Issue for a question whose answer cannot come any more.
func (r *CrunchRun) holdable(ids []string) error {
	for _, id := range ids {
		q := r.Question(id)
		switch {
		case q == nil:
			return refused("The run has no question %s.", id)
		case q.State == CrunchAnswered:
			return refused("Question %s is answered already, so nothing has to wait for it.", id)
		case q.State == CrunchReplaced:
			return refused("Question %s was replaced by %s.", id, r.replacement(id))
		}
	}
	return nil
}

func (r *CrunchRun) replacement(id string) string {
	i := slices.IndexFunc(r.Questions, func(q CrunchQuestion) bool { return q.Replaces == id })
	if i < 0 {
		return "another one"
	}
	return r.Questions[i].ID
}

func (t *CrunchIssue) holdFor(ids []string) {
	for _, id := range ids {
		if !slices.Contains(t.HeldFor, id) {
			t.HeldFor = append(t.HeldFor, id)
		}
	}
}

// Hold records that the answers to the questions could affect the Issue too.
func (r *CrunchRun) Hold(uid string, questions []string) error {
	t, err := r.entry(uid, "held for a question", CrunchPrepared, CrunchClaiming, CrunchWorking, CrunchAside)
	if err != nil {
		return err
	}
	if err := r.holdable(questions); err != nil {
		return err
	}
	t.holdFor(questions)
	return nil
}

// AddQuestion saves a question for the person and returns its id. An Issue that is being worked is set aside, its claim kept. The
// question it replaces is over, and whatever was held for that one is held for the new one.
func (r *CrunchRun) AddQuestion(q CrunchQuestion) (string, error) {
	t := r.Issue(q.IssueUID)
	if t != nil && (t.Stage.Ended() || t.Stage == CrunchClaiming) {
		return "", refused("%s is %s, so no question can be asked about it now.", t.Ref, t.Stage)
	}
	var old *CrunchQuestion
	if q.Replaces != "" {
		old = r.Question(q.Replaces)
		if old == nil {
			return "", refused("The run has no question %s.", q.Replaces)
		}
		if old.State != CrunchWaiting {
			return "", refused("Question %s is %s, so it cannot be replaced.", old.ID, old.State)
		}
	}
	// Questions are never removed, so the count gives an id that was not used.
	q.ID = "Q" + strconv.Itoa(len(r.Questions)+1)
	q.State, q.Asked, q.Answer, q.PutOff = CrunchWaiting, 0, "", false
	if old != nil {
		old.State = CrunchReplaced
		for i := range r.Issues {
			held := &r.Issues[i].HeldFor
			if at := slices.Index(*held, old.ID); at >= 0 {
				(*held)[at] = q.ID
			}
		}
	}
	if t != nil && t.Stage == CrunchWorking {
		t.Stage = CrunchAside
	}
	r.Questions = append(r.Questions, q)
	return q.ID, nil
}

// FormShown counts one form that showed the questions for those still waiting. last says that the form was asked when nothing
// else could start: a question that was in an earlier form too is then over for this run.
func (r *CrunchRun) FormShown(ids []string, last bool) {
	for i := range r.Questions {
		q := &r.Questions[i]
		if q.State != CrunchWaiting || !slices.Contains(ids, q.ID) {
			continue
		}
		q.Asked++
		if last && q.Asked >= 2 {
			q.State = CrunchUnanswered
		}
	}
}

// Answer records the person's answer and lets go of everything that was held for the question.
func (r *CrunchRun) Answer(id, text string) error {
	q := r.Question(id)
	switch {
	case q == nil:
		return refused("The run has no question %s.", id)
	case q.State == CrunchAnswered:
		return refused("Question %s is answered already: %s", id, crunchPlain(q.Answer))
	case q.State == CrunchReplaced:
		return refused("Question %s was replaced by %s; answer that one.", id, r.replacement(id))
	case q.State != CrunchWaiting:
		return refused("Question %s is over for this run, as it was asked twice without an answer.", id)
	case strings.TrimSpace(text) == "":
		return refused("The answer to question %s is empty.", id)
	}
	q.State, q.Answer = CrunchAnswered, text
	for i := range r.Issues {
		t := &r.Issues[i]
		t.HeldFor = slices.DeleteFunc(t.HeldFor, func(held string) bool { return held == id })
	}
	return nil
}

// Claim marks a prepared Issue as about to be claimed in Kata. Only a running run starts anything. It checks again what the plan
// the caller read said, as a question or another start may have been recorded since.
func (r *CrunchRun) Claim(uid string) error {
	t, err := r.entry(uid, "claimed", CrunchPrepared)
	if err != nil {
		return err
	}
	if r.State != CrunchRunning {
		return refused("The run is %s, so it starts nothing.", r.State)
	}
	if err := r.answerable(t); err != nil {
		return err
	}
	claiming, busy := 0, 0
	for _, other := range r.Issues {
		switch other.Stage {
		case CrunchClaiming:
			claiming++
			busy++
		case CrunchWorking:
			busy++
		}
	}
	if r.Flags.Parallel > 0 && busy >= r.Flags.Parallel {
		return refused("%d Issues are being worked already, the most this run works at once.", busy)
	}
	// An Issue started before is counted already.
	if r.Flags.Limit > 0 && t.StartedAt == nil && r.Started+claiming >= r.Flags.Limit {
		return refused("The run has started the %d Issues it may start.", r.Flags.Limit)
	}
	t.Stage = CrunchClaiming
	return nil
}

// answerable refuses to start an Issue while a question about it, or one it is held for, has no answer.
func (r *CrunchRun) answerable(t *CrunchIssue) error {
	for _, q := range r.Questions {
		open := q.State == CrunchWaiting || q.State == CrunchUnanswered
		if open && (q.IssueUID == t.UID || slices.Contains(t.HeldFor, q.ID)) {
			return refused("%s waits for the answer to question %s.", t.Ref, q.ID)
		}
	}
	return nil
}

// Unclaim puts an Issue whose claim in Kata did not happen back to prepared.
func (r *CrunchRun) Unclaim(uid string) error {
	t, err := r.entry(uid, "unclaimed", CrunchClaiming)
	if err != nil {
		return err
	}
	t.Stage = CrunchPrepared
	t.StartSign = nil
	return nil
}

// PutBack puts an Issue nobody did anything on back to prepared, and gives back its count under `--limit`.
func (r *CrunchRun) PutBack(uid string) error {
	t, err := r.entry(uid, "put back", CrunchClaiming, CrunchWorking)
	if err != nil {
		return err
	}
	if t.StartedAt != nil && r.Started > 0 {
		r.Started--
	}
	t.Stage = CrunchPrepared
	t.StartedAt, t.StartSign, t.VerifyBefore, t.LeadBlock, t.Reopened = nil, nil, nil, "", ""
	t.Block, t.Progress = "", nil
	t.Launching, t.Replaced = false, false
	return nil
}

// Reopen records that the close of an Issue was refused: it is being worked again, and why says what was missing. An accepted
// close the lead reopened goes back to work the same way. One waiting on its pull request goes on waiting for it.
func (r *CrunchRun) Reopen(uid, why string) error {
	t, err := r.entry(uid, "reopened", CrunchClaiming, CrunchWorking, CrunchAside, CrunchMerging, CrunchClosed)
	if err != nil || t.Stage == CrunchMerging {
		return err
	}
	t.Stage, t.Reopened, t.EndedAt = CrunchWorking, why, nil
	return nil
}

// Begin records the work on an Issue. A claimed Issue is taken in any run state, as its claim is already made in Kata; going on
// with one set aside, or giving a worktree to one that a settled crash left without, needs a running run.
func (r *CrunchRun) Begin(uid string, start CrunchBegin, now time.Time) error {
	t, err := r.entry(uid, "started", CrunchClaiming, CrunchAside, CrunchWorking)
	if err != nil {
		return err
	}
	if t.Stage == CrunchWorking && (t.Worktree != "" || start.Worktree == "") {
		return refused("%s is being worked already.", t.Ref)
	}
	if t.Stage != CrunchClaiming && r.State != CrunchRunning {
		return refused("The run is %s, so it starts nothing.", r.State)
	}
	// Once the work was started, verify.required may read as the run set it, so the first reading stays.
	if t.Stage == CrunchClaiming || t.VerifyBefore == nil {
		t.VerifyBefore = start.VerifyBefore
	}
	t.Stage = CrunchWorking
	t.Worktree = cmp.Or(start.Worktree, t.Worktree)
	t.Branch = cmp.Or(start.Branch, t.Branch)
	t.Checkout = cmp.Or(start.Checkout, t.Checkout)
	t.Base = cmp.Or(start.Base, t.Base)
	t.Agent = cmp.Or(start.Agent, t.Agent)
	t.Closer = cmp.Or(start.Closer, t.Closer)
	t.Confirmer = cmp.Or(start.Confirmer, t.Confirmer)
	if t.StartedAt == nil {
		t.StartedAt = &now
		r.Started++
	}
	return nil
}

func (t *CrunchIssue) end(stage CrunchStage, now time.Time) {
	t.Stage = stage
	t.EndedAt = &now
	t.Reopened, t.StartSign = "", nil
}

func (r *CrunchRun) resetFailures() { r.FailReason, r.FailCount = "", 0 }

// Finish records the finished commit of an Issue whose pull request is still to be opened.
func (r *CrunchRun) Finish(uid, commit string) error {
	t, err := r.entry(uid, "finished", CrunchWorking)
	if err != nil {
		return err
	}
	t.Commit, t.Reopened = commit, ""
	return nil
}

// Await records the pull request of pushed work that now waits for its merge, commit being what was pushed. A later push keeps
// what is known of the pull request and takes away what stood against the earlier head.
func (r *CrunchRun) Await(uid, commit string, pr CrunchPR) error {
	t, err := r.entry(uid, "made to wait for a pull request", CrunchWorking, CrunchMerging)
	if err != nil {
		return err
	}
	if old := t.PR; old != nil {
		pr.FixRounds, pr.Checks = old.FixRounds, old.Checks
		pr.Base, pr.Remote = cmp.Or(pr.Base, old.Base), cmp.Or(pr.Remote, old.Remote)
		if old.Head == pr.Head {
			pr.Failing, pr.PushedAt = old.Failing, old.PushedAt
		}
	}
	t.Stage, t.Commit, t.PR, t.Reopened = CrunchMerging, commit, &pr, ""
	r.resetFailures()
	return nil
}

// Park ends the run's part in an Issue whose pull request the person merges; note says why they have to.
func (r *CrunchRun) Park(uid, note string, now time.Time) error {
	t, err := r.entry(uid, "parked", CrunchWorking, CrunchMerging)
	if err != nil {
		return err
	}
	if t.PR == nil {
		return refused("%s has no pull request to be parked on.", t.Ref)
	}
	t.end(CrunchParked, now)
	t.PR.Note = note
	r.resetFailures()
	return nil
}

// Close records that an Issue the run holds is closed in Kata.
func (r *CrunchRun) Close(uid, commit string, now time.Time) error {
	t, err := r.entry(uid, "closed", CrunchClaiming, CrunchWorking, CrunchAside, CrunchMerging)
	if err != nil {
		return err
	}
	t.end(CrunchClosed, now)
	t.Commit = cmp.Or(commit, t.Commit)
	r.resetFailures()
	return nil
}

// HandOver gives an Issue the run holds to the person; finished tells work that only waits for a merge.
func (r *CrunchRun) HandOver(uid, reason, commit string, finished bool, now time.Time) error {
	t, err := r.entry(uid, "handed over", CrunchClaiming, CrunchWorking, CrunchAside, CrunchMerging, CrunchParked)
	if err != nil {
		return err
	}
	t.end(CrunchHanded, now)
	t.Reason, t.Finished = reason, finished
	t.Commit = cmp.Or(commit, t.Commit)
	r.resetFailures()
	return nil
}

// CloseMerged records that work handed over as finished, or waiting on its pull request, has been merged and its Issue closed as
// done. The entry keeps no commit, which on a closed Issue says it still waits for the merge.
func (r *CrunchRun) CloseMerged(uid string, now time.Time) error {
	t, err := r.entry(uid, "closed as merged", CrunchHanded, CrunchMerging, CrunchParked)
	if err != nil {
		return err
	}
	if t.Stage == CrunchHanded && !t.Finished {
		return refused("%s was not handed over as finished, so it cannot be closed as merged.", t.Ref)
	}
	t.end(CrunchClosed, now)
	t.Finished, t.Reason, t.Commit = false, "", ""
	return nil
}

// Pass records that another session has the Issue.
func (r *CrunchRun) Pass(uid string, now time.Time) error {
	t, err := r.entry(uid, "passed on", CrunchPrepared, CrunchClaiming, CrunchWorking, CrunchAside, CrunchMerging)
	if err != nil {
		return err
	}
	t.end(CrunchPassed, now)
	r.resetFailures()
	return nil
}

// Release ends the run's part in an Issue without a failure: nothing was tried on it, or its question stayed unanswered. It leaves the
// row of failures as it is.
func (r *CrunchRun) Release(uid, reason string, now time.Time) error {
	t, err := r.entry(uid, "released", CrunchPrepared, CrunchClaiming, CrunchWorking, CrunchAside, CrunchMerging)
	if err != nil {
		return err
	}
	t.end(CrunchSkipped, now)
	t.Reason = reason
	return nil
}

// Fail uses up the Issue's one try. paused says that it was the last of CrunchSameFailures Issues in a row to fail for this
// reason: the fault is then not theirs, so they are prepared and untried again and the run is paused, or stays paused for what
// paused it first. A stopping run starts nothing more, so there they stay skipped.
func (r *CrunchRun) Fail(uid, reason, message string, now time.Time) (paused bool, err error) {
	t, err := r.entry(uid, "failed", CrunchClaiming, CrunchWorking, CrunchAside, CrunchMerging)
	if err != nil {
		return false, err
	}
	if reason == "" {
		return false, refused("A failed try of %s needs a reason.", t.Ref)
	}
	t.end(CrunchSkipped, now)
	t.Tried, t.Reason = true, reason
	if message != "" {
		t.Reason = reason + ": " + message
	}
	// The entries stand in the order their tries failed, which is how the Issues of a row are found again.
	failed := *t
	at := slices.IndexFunc(r.Issues, func(other CrunchIssue) bool { return other.UID == uid })
	r.Issues = append(slices.Delete(r.Issues, at, at+1), failed)

	if reason != r.FailReason {
		r.FailReason, r.FailCount = reason, 0
	}
	r.FailCount++
	if r.FailCount < CrunchSameFailures || r.State == CrunchStopping {
		return false, nil
	}
	r.untryLast(CrunchSameFailures)
	r.PauseFor(CrunchPauseSameFailure, fmt.Sprintf("%d Issues in a row failed for the same reason: %s.", CrunchSameFailures, reason))
	r.resetFailures()
	return true, nil
}

// untryLast puts the n Issues that failed last back to prepared, keeping their worktrees and branches.
func (r *CrunchRun) untryLast(n int) {
	for i := len(r.Issues) - 1; i >= 0 && n > 0; i-- {
		t := &r.Issues[i]
		if t.Stage != CrunchSkipped || !t.Tried {
			continue
		}
		t.Stage, t.Tried, t.Reason, t.EndedAt = CrunchPrepared, false, "", nil
		n--
	}
}

// PauseFor pauses a running run. It reports false, and changes nothing, on a run that is paused already or stopping, so the first
// reason stays.
func (r *CrunchRun) PauseFor(why CrunchPause, note string) bool {
	if r.State != CrunchRunning {
		return false
	}
	r.State, r.Pause, r.PauseNote = CrunchPaused, why, note
	return true
}

// Resume runs a paused run again, with no failures counted against it.
func (r *CrunchRun) Resume() error {
	switch r.State {
	case CrunchRunning:
		return refused("The run is running already.")
	case CrunchStopping:
		return refused("The run is stopping and cannot be resumed.")
	}
	r.State, r.Pause, r.PauseNote = CrunchRunning, "", ""
	r.GitHubDown = nil
	r.resetFailures()
	for i := range r.Issues {
		r.Issues[i].ForgetLooks()
	}
	return nil
}

// Stop lets the run end once nothing is being worked.
func (r *CrunchRun) Stop() error {
	if r.State == CrunchStopping {
		return refused("The run is stopping already.")
	}
	r.State, r.Pause, r.PauseNote, r.Stopped = CrunchStopping, "", "", true
	return nil
}
