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
	t.Ref, t.Title, t.Files, t.Refuted = ref, title, slices.Clone(files), false
	t.holdFor(hold)
	return nil
}

// Refute records that the second agent refuted the design of a prepared Issue.
func (r *CrunchRun) Refute(uid string) error {
	t, err := r.entry(uid, "refuted", CrunchPrepared)
	if err != nil {
		return err
	}
	t.Refuted, t.DesignCheck = true, ""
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
	t, err := r.entry(uid, "held for a question", CrunchPrepared, CrunchClaiming, CrunchWorking, CrunchAside, CrunchMerging)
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
	if t.Refuted {
		return refused("The design of %s was refuted, so it has to be prepared again.", t.Ref)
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
	if q := r.OpenQuestion(*t); q != nil {
		return refused("%s waits for the answer to question %s.", t.Ref, q.ID)
	}
	return nil
}

// OpenQuestion is a question about the Issue, or one it is held for, that has no answer, nil without one. While there is one
// the Issue is neither started nor merged.
func (r *CrunchRun) OpenQuestion(t CrunchIssue) *CrunchQuestion {
	for i := range r.Questions {
		q := &r.Questions[i]
		open := q.State == CrunchWaiting || q.State == CrunchUnanswered
		if open && (q.IssueUID == t.UID || slices.Contains(t.HeldFor, q.ID)) {
			return q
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

// PutBack puts an Issue nobody did anything on back to prepared, and gives back its count under `--limit`. seen is the entry as
// the caller read it: one that another lead or subagent has taken up since is left as it is.
func (r *CrunchRun) PutBack(seen CrunchIssue) error {
	t, err := r.entry(seen.UID, "put back", CrunchClaiming, CrunchWorking)
	if err != nil {
		return err
	}
	if !t.SameHold(seen) {
		return refused("%s was started again meanwhile, so it cannot be put back.", t.Ref)
	}
	if t.StartedAt != nil && r.Started > 0 {
		r.Started--
	}
	t.Stage = CrunchPrepared
	t.StartedAt, t.StartSign, t.VerifyBefore, t.LeadBlock = nil, nil, nil, ""
	t.Block, t.Progress = "", nil
	t.Launching, t.Replaced, t.PRPending = false, false, false
	t.forgetRefusal()
	return nil
}

// SameHold says whether the work on the Issue is still the one seen: the same stage, lead and subagent.
func (t CrunchIssue) SameHold(seen CrunchIssue) bool {
	return t.Stage == seen.Stage && t.LeadBlock == seen.LeadBlock && t.Agent == seen.Agent
}

func (t *CrunchIssue) forgetRefusal() { t.Reopened, t.RefusedAt, t.RefusalTold = "", nil, false }

func (t *CrunchIssue) refuse(why string, closed time.Time) {
	// The same close judged again is no news.
	if t.Reopened != why || t.RefusedAt == nil || !t.RefusedAt.Equal(closed) {
		t.RefusalTold = false
	}
	t.Reopened, t.RefusedAt = why, &closed
}

// RefusePrepared records that a close of a prepared Issue was refused. Nobody holds it: it stays one to start.
func (r *CrunchRun) RefusePrepared(uid, why string, closed time.Time) error {
	t, err := r.entry(uid, "refused", CrunchPrepared)
	if err != nil {
		return err
	}
	t.refuse(why, closed)
	return nil
}

// Reopen records that the close of an Issue made at closed was refused: it is being worked again, or set aside again while a
// question on it is open, and why says what was missing. An accepted close the lead reopened goes back to work the same way.
func (r *CrunchRun) Reopen(uid, why string, closed time.Time) error {
	t, err := r.entry(uid, "reopened", CrunchClaiming, CrunchWorking, CrunchAside, CrunchMerging, CrunchClosed)
	if err != nil {
		return err
	}
	t.refuse(why, closed)
	switch t.Stage {
	// One waiting on its pull request goes on waiting for it.
	case CrunchMerging:
		return nil
	// The pull request that was through with the close takes no more commits.
	case CrunchClosed:
		t.PR, t.Reason, t.Commit = nil, "", ""
	}
	t.PRPending = false
	t.Stage, t.EndedAt, t.Owed = CrunchWorking, nil, ""
	if slices.ContainsFunc(r.Questions, func(q CrunchQuestion) bool {
		return q.IssueUID == uid && (q.State == CrunchWaiting || q.State == CrunchUnanswered)
	}) {
		t.Stage = CrunchAside
	}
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
	// A stopping run finishes a start that was interrupted: that work was begun already.
	interrupted := t.Stage == CrunchWorking && t.Worktree == "" && r.State == CrunchStopping
	if t.Stage != CrunchClaiming && r.State != CrunchRunning && !interrupted {
		return refused("The run is %s, so it starts nothing.", r.State)
	}
	// Once the work was started, verify.required may read as the run set it, so the first reading stays.
	if t.Stage == CrunchClaiming || t.VerifyBefore == nil {
		t.VerifyBefore = start.VerifyBefore
	}
	t.Stage, t.PRPending = CrunchWorking, false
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
	t.Stage, t.Owed, t.ClosedPrepared, t.ClosedAt = stage, "", false, nil
	t.EndedAt = &now
	t.StartSign, t.PRPending = nil, false
	t.forgetRefusal()
}

// Unaccepted are the closed Issues whose report the lead has not accepted.
func (r CrunchRun) Unaccepted() []CrunchIssue {
	var out []CrunchIssue
	for _, t := range r.Issues {
		if t.Stage == CrunchClosed && t.Owed == CrunchOwesAccept {
			out = append(out, t)
		}
	}
	return out
}

// OwnSession says whether session is one the run's leads ran in.
func (r CrunchRun) OwnSession(session string) bool {
	return session != "" && slices.Contains(r.LeadSessions, session)
}

// Unclose takes up an Issue closed while it was prepared that is open again. One without a design, such as an earlier run's,
// is forgotten, so that the plan offers it anew.
func (r *CrunchRun) Unclose(uid string) error {
	t, err := r.entry(uid, "taken up again", CrunchClosed)
	if err != nil {
		return err
	}
	if !t.ClosedPrepared {
		return refused("%s was not closed while it was prepared.", t.Ref)
	}
	if len(t.Files) == 0 {
		r.Issues = slices.DeleteFunc(r.Issues, func(other CrunchIssue) bool { return other.UID == uid })
		return nil
	}
	t.Stage, t.EndedAt, t.Owed, t.ClosedPrepared = CrunchPrepared, nil, "", false
	return nil
}

// OwnTeammate says whether a claim of the run's actor under teammate is the run's: no name, one of its leads', one of the
// Issue's agents of their own, or the name of its subagents, which kata-plugin writes lower-cased with a suffix.
func (r CrunchRun) OwnTeammate(t CrunchIssue, teammate string) bool {
	if teammate == "" || teammate == r.LeadTeammate || slices.Contains(r.PastTeammates, teammate) || slices.Contains(t.Teammates, teammate) {
		return true
	}
	_, short, _ := strings.Cut(t.Ref, "#")
	agent, name := "crunch-"+strings.ToLower(short), strings.ToLower(teammate)
	return short != "" && (name == agent || strings.HasPrefix(name, agent+"-"))
}

func (r *CrunchRun) resetFailures() { r.FailReason, r.FailCount = "", 0 }

// Finish records the finished commit of an Issue whose pull request is still to be opened.
func (r *CrunchRun) Finish(uid, commit string) error {
	t, err := r.entry(uid, "finished", CrunchWorking)
	if err != nil {
		return err
	}
	t.Commit, t.PRPending = commit, true
	t.forgetRefusal()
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
	t.Stage, t.Commit, t.PR = CrunchMerging, commit, &pr
	t.forgetRefusal()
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

// CrunchMergedReason is the Reason of an entry that was closed because its pull request is merged.
const CrunchMergedReason = "its pull request is merged"

// Close records that an Issue of the run is closed in Kata: one it holds, or one closed before it was started. owed is what
// the lead still has to do about it.
func (r *CrunchRun) Close(uid, commit string, owed CrunchOwed, now time.Time) error {
	t, err := r.entry(uid, "closed", CrunchPrepared, CrunchClaiming, CrunchWorking, CrunchAside, CrunchMerging)
	if err != nil {
		return err
	}
	prepared := t.Stage == CrunchPrepared
	// Only work that was started breaks a row of failures.
	if !prepared {
		r.resetFailures()
	}
	t.end(CrunchClosed, now)
	t.Owed, t.ClosedPrepared = owed, prepared
	t.Commit = cmp.Or(commit, t.Commit)
	return nil
}

// SawClose records when the close on a closed entry was made.
func (r *CrunchRun) SawClose(uid string, closed time.Time) {
	if t := r.Issue(uid); t != nil && t.Stage == CrunchClosed && !closed.IsZero() {
		t.ClosedAt = &closed
	}
}

// CloseAgain records another close, made at closed, of an Issue the run has as closed.
func (r *CrunchRun) CloseAgain(uid, commit string, owed CrunchOwed, closed time.Time) error {
	t, err := r.entry(uid, "closed again", CrunchClosed)
	if err != nil {
		return err
	}
	t.Owed = owed
	t.Commit = cmp.Or(commit, t.Commit)
	r.SawClose(uid, closed)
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

// CloseMerged records that work handed over as finished, or in a pull request, has been merged and its Issue closed as
// done. The entry keeps no commit, which on a closed Issue says it still waits for the merge.
func (r *CrunchRun) CloseMerged(uid string, now time.Time) error {
	t, err := r.entry(uid, "closed as merged", CrunchHanded, CrunchSkipped, CrunchMerging, CrunchParked)
	if err != nil {
		return err
	}
	if (t.Stage == CrunchHanded || t.Stage == CrunchSkipped) && !t.Finished && t.PR == nil {
		return refused("%s was not handed over as finished, so it cannot be closed as merged.", t.Ref)
	}
	t.end(CrunchClosed, now)
	// The lead reported the work when it was handed over, so it owes no acceptance.
	t.Finished, t.Reason, t.Commit, t.PRPending = false, "", "", false
	// It is told once that the pull request is through: its subagent may still be at work on it.
	if t.PR != nil {
		t.Reason, t.Owed = CrunchMergedReason, CrunchOwesReading
	}
	return nil
}

// Pass records that another session has the Issue.
func (r *CrunchRun) Pass(uid string, now time.Time) error {
	t, err := r.entry(uid, "passed on", CrunchPrepared, CrunchClaiming, CrunchWorking, CrunchAside, CrunchMerging, CrunchClosed)
	if err != nil {
		return err
	}
	t.end(CrunchPassed, now)
	t.Owed, t.Reason = CrunchOwesReading, ""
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
// reason: the fault is then not theirs, so they are prepared and untried again and the run is paused, as far as PauseFor lets
// that reason in. A stopping run starts nothing more, so there they stay skipped.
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
// reason stays. Only the pause for a silent lead gives way: it lifts with the lead's next command, and any other reason must outlast that.
func (r *CrunchRun) PauseFor(why CrunchPause, note string) bool {
	if r.State != CrunchRunning && !(r.State == CrunchPaused && r.Pause == CrunchPauseLeadSilent && why != CrunchPauseLeadSilent) {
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
	r.forgetUnheard()
	r.resetFailures()
	for i := range r.Issues {
		r.Issues[i].ForgetLooks()
		// The merge's time limits count no time across a pause.
		if pr := r.Issues[i].PR; pr != nil {
			pr.LookedAt = nil
		}
	}
	return nil
}

// Stop lets the run end once nothing is being worked.
func (r *CrunchRun) Stop() error {
	if r.State == CrunchStopping {
		return refused("The run is stopping already.")
	}
	// A silent lead is judged by a message it got after the stop.
	r.State, r.Pause, r.PauseNote, r.Stopped = CrunchStopping, "", "", true
	r.forgetUnheard()
	return nil
}

// forgetUnheard drops what counted toward the lead being silent or out of reach.
func (r *CrunchRun) forgetUnheard() {
	r.ToldAt, r.UnsentSince, r.UnsentWhy, r.Unheard = nil, nil, "", ""
}

// LeadRunsAgain records that the lead's program was started again elsewhere: what it was told or waited for before is void, and a
// run paused because it was gone, silent or out of reach goes on.
func (r *CrunchRun) LeadRunsAgain() {
	if r.State == CrunchPaused && (r.Pause == CrunchPauseLeadGone || r.Pause == CrunchPauseLeadSilent || r.Pause == CrunchPauseLeadUnreached) {
		_ = r.Resume()
	}
	r.forgetUnheard()
	r.LeadWait = nil
}

const (
	// CrunchWaitFresh is how long one report of a wait holds; the lead's program repeats it every minute.
	CrunchWaitFresh = 3 * time.Minute
	// CrunchWaitMost is how long one wait keeps the lead from counting as silent.
	CrunchWaitMost = 4 * time.Hour
)

// Waits records that the lead's program says it waits inside a turn, form for a question form that is open.
func (r *CrunchRun) Waits(now time.Time, form bool) {
	r.forgetSilence()
	if w := r.LeadWait; w != nil && w.Form == form && now.Sub(w.Said) < CrunchWaitFresh {
		w.Said = now
		return
	}
	r.LeadWait = &CrunchWait{Since: now, Said: now, Form: form}
}

// forgetSilence drops the silence a stopping run kept of its lead, which its wait shows to be there. A lead a message
// could not be delivered to stays out of reach.
func (r *CrunchRun) forgetSilence() {
	if r.UnsentSince == nil {
		r.Unheard = ""
	}
}

// WaitOver records that the wait ended, from when a message that reached the lead meanwhile counts anew. It reports
// whether there was a wait.
func (r *CrunchRun) WaitOver(now time.Time) bool {
	if r.LeadWait == nil {
		return false
	}
	r.LeadWait = nil
	r.forgetSilence()
	if r.ToldAt != nil {
		r.ToldAt = &now
	}
	return true
}

// LeadExcused reports whether a wait keeps the lead from counting as silent: it was reported lately, it has not lasted for
// hours, and, unless a form waits for the person, no agent is stuck, which only the lead can see to.
func (r *CrunchRun) LeadExcused(now time.Time) bool {
	w := r.LeadWait
	return w != nil && now.Sub(w.Said) < CrunchWaitFresh && now.Sub(w.Since) < CrunchWaitMost &&
		(w.Form || len(r.stuckIssues()) == 0)
}

// Drove records that a drive looks at the run, at most once a minute, and reports whether that changed the record. Time in
// which no drive looked for more than gap, as while the machine slept, does not count toward any time the lead's silence is
// judged by: those start over.
func (r *CrunchRun) Drove(now time.Time, gap time.Duration) bool {
	if r.DroveAt != nil {
		away := now.Sub(*r.DroveAt)
		if away >= 0 && away < time.Minute {
			return false
		}
		if away > gap {
			if r.ToldAt != nil {
				r.ToldAt = &now
			}
			if r.UnsentSince != nil {
				r.UnsentSince = &now
			}
			if w := r.LeadWait; w != nil {
				w.Since = now
			}
		}
	}
	r.DroveAt = &now
	return true
}

// LeadSilent reports whether a message that reached the lead has gone unanswered for patience, the time it was excused
// apart. A wait whose end was never reported stops counting by itself. A wait for subagents that a stuck agent ends is
// counted until the agent was found stuck, or else until it began, so that the lead is told of the agent first.
func (r *CrunchRun) LeadSilent(now time.Time, patience time.Duration) bool {
	if r.ToldAt == nil || r.LeadExcused(now) {
		return false
	}
	since := *r.ToldAt
	if w := r.LeadWait; w != nil {
		held := w.Said
		if most := w.Since.Add(CrunchWaitMost); held.After(most) {
			held = most
		}
		if stuck := r.stuckIssues(); !w.Form && len(stuck) > 0 {
			held = r.stuckSince(stuck)
			// A wait that began later, as after an answered form, was no silence until then either.
			if w.Since.After(held) {
				held = w.Since
			}
		}
		if held.After(since) {
			since = held
		}
	}
	return now.Sub(since) >= patience
}

// stuckSince is when the first of the stuck Issues was found so, zero when no look recorded it.
func (r *CrunchRun) stuckSince(stuck []CrunchLeft) time.Time {
	var first time.Time
	for _, s := range stuck {
		if t := r.Issue(s.UID); t.Progress.StuckAt != nil && (first.IsZero() || t.Progress.StuckAt.Before(first)) {
			first = *t.Progress.StuckAt
		}
	}
	return first
}

// Heard records a command of the lead. A pause for its silence lifts with it, as nothing else was wrong.
func (r *CrunchRun) Heard(now time.Time) {
	r.LeadSeen, r.LeadWait = &now, nil
	r.forgetUnheard()
	if r.State == CrunchPaused && r.Pause == CrunchPauseLeadSilent {
		r.State, r.Pause, r.PauseNote = CrunchRunning, "", ""
		// As after a resume: nobody looked meanwhile.
		for i := range r.Issues {
			r.Issues[i].ForgetLooks()
		}
	}
}
