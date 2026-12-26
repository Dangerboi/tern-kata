package worker

import (
	"fmt"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

// The Run lifecycle (ADR-0005, ADR-0006, ADR-0007): every question the Worker asks about a Run is answered here, from
// its Journal and, where liveness matters, from the group proof of its process. Nothing outside this file (and the
// Journal's own storage) compares a Journal's Phase or its Outcome's hold. The questions that need no outside fact are
// methods of the Journal; the ones that need the group, a saved session or the agent's saved output are methods of
// lifecycle, whose probes the caller supplies, so a test can give any answer.

// holdClass says what kind of hold a Run is in (ADR-0005).
type holdClass int

const (
	notHeld holdClass = iota
	// holdBeforeAdmission: the Run ended before kata saw it (no Outcome status). Nothing ran, it never resumes, and
	// it frees its slot and its job's gate at once.
	holdBeforeAdmission
	// holdUncertain: the Outcome is `unknown`. The gate stays closed until the user resumes or abandons the Run, and
	// the slot stays only while a process may be alive.
	holdUncertain
)

func (j *Journal) holdClass() holdClass {
	switch {
	case j.Outcome == nil || j.Outcome.Hold == "":
		return notHeld
	case j.Outcome.Status == "":
		return holdBeforeAdmission
	}
	return holdUncertain
}

func (j *Journal) settled() bool { return j.Phase == PhaseSettled }

func (j *Journal) held() bool { return j.holdClass() != notHeld }

// owes is whether the Run is accepted, not held and not yet settled, so a report or its settlement is still due. An
// idle stop waits for such a Run. A held Run never owes, even while its hold is still being reported: the Project loop
// retries that report but a drain does not wait for it (ADR-0005: held runs are not in flight).
func (j *Journal) owes() bool { return !j.settled() && !j.held() }

// closesGate is whether the Run closes its job's overlap gate (ADR-0007): it is not settled, or it settled as a hold
// that needs the user. A settled Run, and a hold from before admission, close none.
func (j *Journal) closesGate() bool { return !j.settled() || j.holdClass() == holdUncertain }

func (j *Journal) reportDue() bool { return j.Phase == PhaseFinished }

// admitted is whether the Run is admitted and its attempt not yet launched: a wake still looking for its target is here.
func (j *Journal) admitted() bool { return j.Phase == PhaseAdmitted }

// attemptLive is whether the Run's attempt is launching or started, so a watch still has work on it.
func (j *Journal) attemptLive() bool { return j.Phase == PhaseLaunching || j.Phase == PhaseStarted }

// hcWatched is whether the Run is an hc attempt whose terminal is still to be watched.
func (j *Journal) hcWatched() bool { return j.HC != nil && j.attemptLive() }

// wakeWatched is whether the Run is a wake attempt whose agent is still to be watched.
func (j *Journal) wakeWatched() bool { return j.Wake != nil && j.attemptLive() }

type driveStep int

const (
	driveNone driveStep = iota
	driveAdmit
	driveReopen
	driveLaunch
	driveReport
	// driveWatch: an hc or wake attempt launching or started, whose terminal the worker finds again and watches; the
	// terminal outlives the worker, so a restart simply continues here.
	driveWatch
	// driveRecover: a launching or started Run, which only recovery may classify.
	driveRecover
)

func (j *Journal) driveStep() driveStep {
	switch j.Phase {
	case PhasePrepared:
		return driveAdmit
	case PhaseResuming:
		return driveReopen
	case PhaseAdmitted:
		return driveLaunch
	case PhaseFinished:
		return driveReport
	case PhaseSettled:
		return driveNone
	case PhaseLaunching, PhaseStarted:
		if j.HC != nil || j.Wake != nil {
			return driveWatch
		}
	}
	return driveRecover
}

// startsNothing is whether driving the Run cannot start an agent or a command: its report is due, or its attempt runs outside the
// worker, in a terminal whose address is known or by a prompt sent to an agent, and is the Run's last. A workflow goes on to its
// next step.
func (j *Journal) startsNothing() bool {
	switch j.driveStep() {
	case driveReport:
		return true
	case driveWatch:
		return j.Workflow == nil && (j.Wake != nil || j.HC.Address != "")
	}
	return false
}

// stateName is the Run's state as `worker status` and the answers to requests show it: held with its reason, the
// Outcome's status, cancelling, running, or the Phase's name.
func (j *Journal) stateName() string {
	switch {
	case j.held():
		return "held: " + j.Outcome.Hold
	case j.Outcome != nil:
		return string(cronjob.ShownStatus(j.Outcome.Status, j.Outcome.Summary))
	case j.Cancel != nil:
		return "cancelling"
	case j.Phase == PhaseStarted, j.Phase == PhaseLaunching:
		return "running"
	}
	return string(j.Phase)
}

// mayCancel is why a Run that is not held cannot be asked to stop now, empty when it can: it is admitted or running
// with its process not yet reported over, and nobody asked yet.
func (j *Journal) mayCancel() string {
	switch {
	case j.Cancel != nil:
		return fmt.Sprintf("%s already asked to cancel it", j.Cancel.By)
	case j.Outcome != nil || j.Phase == PhaseFinished || j.Phase == PhaseSettled:
		return "it is " + j.stateName() + ", not held"
	case j.Notify != nil:
		return "its notification is being sent and it ends in a moment"
	case j.Phase == PhasePrepared:
		return "it is still being admitted; try again in a moment"
	case j.Phase == PhaseResuming:
		return "its resume is still being confirmed; try again in a moment"
	case j.Exit != nil:
		return "its process has already ended and its outcome is being decided"
	}
	return ""
}

// lifecycle answers the questions that need an outside fact. Group is the group proof of a launch (HCGroup the one of an
// hc attempt's terminal), SessionKnown whether the held attempt left an omp session to continue and FinishedTurn whether
// its saved agent output shows a finished turn; a probe a question never needs may be nil.
type lifecycle struct {
	Group        func(*LaunchRecord) GroupProof
	HCGroup      func(*HCRecord) GroupProof
	SessionKnown func(*Journal) bool
	FinishedTurn func(*Journal) bool
}

// life is the lifecycle with the Worker's own probes, for Run j: its group answers are logged once per change of reason.
func (w *Worker) life(j *Journal) lifecycle {
	return lifecycle{
		Group: func(l *LaunchRecord) GroupProof {
			proof := w.proveGroup(l)
			w.noteGroup(j.RunUID, l, proof)
			return proof
		},
		HCGroup:      func(r *HCRecord) GroupProof { return w.proveHCGroup(j.RunUID, r) },
		SessionKnown: func(j *Journal) bool { return w.sessionID(j) != "" },
		FinishedTurn: w.finishedItsTurn,
	}
}

// mayBeAlive is the settlement proof for a Run the Worker spawned: its recorded process group is not proven gone
// (ADR-0006). With no start record the process cannot be ruled out when the Run was launching or the hold says the
// launch is unproven.
func (l lifecycle) mayBeAlive(j *Journal) bool {
	alive, _ := l.groupAnswer(j)
	return alive
}

// wakeTarget is the target a wake attempt holds, empty when the run holds none. A run holds its target from the save
// that binds it until it is settled, or held for a reason that says the prompt reached the agent or the agent is gone;
// an uncertain delivery keeps it, since the agent may be working on the prompt.
func (j *Journal) wakeTarget() string {
	switch {
	case j.Wake == nil:
		return ""
	case j.held():
		if j.Outcome.Hold != HoldWakeUncertain {
			return ""
		}
	case j.Outcome != nil || j.settled():
		return ""
	}
	return j.Wake.target()
}

// groupAnswer is mayBeAlive with the group proof it rests on: a Run with no start record has no proof to show (the
// zero GroupProof), a started one has the platform's answer, which may be that the group cannot be checked. An hc attempt
// is started once its terminal's address is saved, and its proof is the terminal's.
func (l lifecycle) groupAnswer(j *Journal) (alive bool, proof GroupProof) {
	if j.HC != nil && j.HC.Address != "" {
		proof = l.HCGroup(j.HC)
		return !proof.Gone(), proof
	}
	if j.Launch == nil {
		return j.Phase == PhaseLaunching || (j.Outcome != nil && (j.Outcome.Hold == HoldLaunchUnproven || j.Outcome.Hold == HoldLaunchAmbiguous)), GroupProof{}
	}
	proof = l.Group(j.Launch)
	return !proof.Gone(), proof
}

// hasProcess is whether the attempt has a start record to prove gone: an omp process group, or an hc terminal whose
// address is saved.
func (j *Journal) hasProcess() bool {
	return j.Launch != nil || j.HC != nil && j.HC.Address != ""
}

// processLine is the sentence for why the attempt's process is not proven gone: its group for an omp attempt, its
// terminal for an hc one.
func (j *Journal) processLine(who string, proof GroupProof) string {
	if j.HC == nil {
		return groupLine(who, j.Launch.PGID, proof)
	}
	if proof.State == GroupUnchecked {
		return fmt.Sprintf("%s's terminal %s cannot be checked: %s", who, j.HC.Address, proof.Reason)
	}
	return fmt.Sprintf("%s's terminal %s is still live", who, j.HC.Address)
}

// groupLine says why a Run's group is not proven gone, for the sentence a refusal or hold detail builds around it:
// "process group N is still present" or "process group N cannot be checked: <reason>". A group that cannot be checked
// is never called present: the Worker does not know, and says what it does about not knowing (ADR-0005).
func groupLine(who string, pgid int, proof GroupProof) string {
	if proof.State == GroupUnchecked {
		return fmt.Sprintf("%s's process group %d cannot be checked: %s", who, pgid, proof.Reason)
	}
	return fmt.Sprintf("%s's process group %d is still present", who, pgid)
}

// holdLine is groupLine as a hold detail: for a group that cannot be checked it adds what the Worker keeps.
func holdLine(who string, pgid int, proof GroupProof) string {
	line := groupLine(who, pgid, proof)
	if proof.State == GroupUnchecked {
		line += "; " + uncheckedKeeps
	}
	return line
}

func exitedHold(what string, pgid int, proof GroupProof) string {
	if proof.State == GroupUnchecked {
		return fmt.Sprintf("process group %d cannot be checked after the %s exited: %s; %s", pgid, what, proof.Reason, uncheckedKeeps)
	}
	return fmt.Sprintf("process group %d is still present after the %s exited", pgid, what)
}

// uncheckedKeeps is what the Worker does while a group cannot be checked, appended to every refusal and hold detail
// that names one.
const uncheckedKeeps = "the worker keeps the run's slot until the check succeeds and will not free capacity it cannot prove empty"

// occupiesSlot is whether the Run still takes one of its Project's slots (ADR-0007): it is in flight, or it is a held
// Run of a class whose process may be alive and its group is not proven gone. A hold from before admission and a
// hold of the secret, prompt or command kind free the slot once settled.
func (l lifecycle) occupiesSlot(j *Journal) bool {
	switch j.Phase {
	case PhasePrepared, PhaseAdmitted, PhaseResuming, PhaseLaunching, PhaseStarted:
		return true
	}
	if j.Outcome != nil {
		switch j.Outcome.Hold {
		case HoldLaunchUnproven, HoldInterrupted, HoldNoReceipt, HoldGroupUnproven,
			HoldOccupantChanged, HoldAgentLost, HoldNoResult, HoldNoActivity, HoldAgentError, HoldLaunchAmbiguous, HoldNeedsHuman, HoldTimeout:
			return l.mayBeAlive(j)
		}
	}
	return !j.settled()
}

// lostOccupies is occupiesSlot for a Run whose journal is in quarantine, with j its last known process: only that process counts.
// A Run caught while its agent was being started has none to look for, so it counts until someone abandons it. A woken agent is
// not the Worker's.
func (l lifecycle) lostOccupies(j *Journal, abandoned bool) bool {
	return j.Wake == nil && l.mayBeAlive(j) && (j.hasProcess() || !abandoned)
}

// mayResume is why a Run cannot be resumed, empty when it can (the lease, Issue and capacity are the caller's to check).
func (l lifecycle) mayResume(j *Journal) string {
	switch {
	case !j.held():
		return "it is " + j.stateName() + ", not held"
	case j.holdClass() == holdBeforeAdmission:
		return fmt.Sprintf("it was held (%s) before kata saw it and nothing ran, so there is nothing to continue; abandon it", j.Outcome.Hold)
	case !j.settled():
		return "its hold is still being reported to kata; try again in a moment"
	case !j.activeIsCommand() && j.capSpent(j.Outcome.CostUSD):
		return "it " + j.capSpentText(*j.Outcome.CostUSD) + "; abandon it"
	}
	if j.Wake != nil && j.Outcome.Hold == HoldWakeUncertain {
		return "the worker cannot tell whether the prompt reached the agent and never sends it twice; abandon the run, or send the prompt yourself"
	}
	if alive, proof := l.groupAnswer(j); alive {
		switch {
		case !j.hasProcess():
			return "the worker cannot prove the agent was never started, so it will not start another on this run; abandon it"
		case proof.State == GroupUnchecked:
			return j.processLine("the agent", proof) + "; " + uncheckedKeeps + ", so it cannot be resumed until then"
		case j.HC != nil:
			return fmt.Sprintf("the agent's terminal %s is still live; the worker never stops a process to make a resume possible: finish it or `hc kill` it first", j.HC.Address)
		}
		return fmt.Sprintf("the agent's process group %d is still present; the worker never stops a process to make a resume possible", j.Launch.PGID)
	}
	if j.HC == nil && j.PersistentAgent == "" && !j.activeIsCommand() && !l.SessionKnown(j) {
		return fmt.Sprintf("there is no omp session to continue (%s); only abandon remains", j.Outcome.Hold)
	}
	return ""
}

// mayAbandon is why a Run cannot be abandoned, empty when it can. A held Run is abandoned once its hold is reported
// and its recorded group is not present; a Run that is not held is asked to stop, which mayCancel decides.
func (l lifecycle) mayAbandon(j *Journal) string {
	if !j.held() {
		return j.mayCancel()
	}
	if !j.settled() {
		return "its hold is still being reported to kata; try again in a moment"
	}
	if !j.hasProcess() {
		return ""
	}
	if alive, proof := l.groupAnswer(j); alive {
		if proof.State == GroupUnchecked {
			return j.processLine("the agent", proof) + "; " + uncheckedKeeps + ", so it cannot be abandoned until then"
		}
		if j.HC != nil {
			return fmt.Sprintf("the agent's terminal %s is still live; stop it first: finish it or `hc kill` it", j.HC.Address)
		}
		return fmt.Sprintf("the agent's process group %d is still present; stop it first", j.Launch.PGID)
	}
	return ""
}

// abandonWaits says a refusal mayAbandon gave passes by itself: the attempt is still being admitted or its resume
// confirmed, its outcome or hold is still being decided or reported, or the process group is not gone yet. It is only
// meaningful when mayAbandon returned a reason.
func (l lifecycle) abandonWaits(j *Journal) bool {
	if !j.held() {
		return j.Cancel != nil || j.Phase == PhasePrepared || j.Phase == PhaseResuming || j.Exit != nil && j.Outcome == nil && j.Phase != PhaseFinished && j.Phase != PhaseSettled
	}
	if !j.settled() {
		return true
	}
	alive, _ := l.groupAnswer(j)
	return j.hasProcess() && alive
}

// retryLaterError is a refusal that passes by itself, so a request that asked for it stays for the next try.
type retryLaterError struct{ err error }

func (e *retryLaterError) Error() string { return e.err.Error() }
func (e *retryLaterError) Unwrap() error { return e.err }

// recoveryStep is what recovery does with a Journal nothing drives.
type recoveryStep int

const (
	// recoverContinue: nothing to classify; the goroutine that drives the Run goes on from its Phase.
	recoverContinue recoveryStep = iota
	// recoverHold: hold the Run with the recovery's Hold and Detail.
	recoverHold
	// recoverConcludeCancel: a cancel was in flight and the process is provably gone; end the Run cancelled.
	recoverConcludeCancel
	// recoverConclude: the process ended and its exit status is saved; decide the outcome.
	recoverConclude
)

// recovery is what recovery makes of a Journal: the step and, for recoverHold, the hold reason and its detail.
type recovery struct {
	Step   recoveryStep
	Hold   string
	Detail string
}

// recover classifies a Journal nothing drives (ADR-0005, ADR-0006): found at start, or left by a save that failed. A launch
// with no start record may have delivered the prompt, and a start record with no exit status means the Worker stopped while the process ran; neither is ever
// repeated. Everything else just continues.
func (l lifecycle) recover(j *Journal) recovery {
	what := "agent"
	if j.activeIsCommand() {
		what = "command"
	}
	switch {
	case j.hcWatched():
		return recovery{Step: recoverContinue} // the watch finds the terminal again (driveWatch)
	case j.wakeWatched():
		return recovery{Step: recoverContinue} // the wake watch confirms or doubts the delivery (driveWatch)
	case j.Phase == PhaseLaunching:
		return recovery{recoverHold, HoldLaunchUnproven, "the worker stopped while starting the " + what + ", or could not save its start, so it may have started"}
	case j.Phase != PhaseStarted:
		return recovery{Step: recoverContinue}
	case j.Exit != nil:
		return recovery{Step: recoverConclude}
	}
	alive, proof := l.groupAnswer(j)
	switch {
	case j.Cancel != nil && !alive:
		return recovery{Step: recoverConcludeCancel}
	case alive:
		return recovery{recoverHold, HoldGroupUnproven, holdLine("the "+what, j.Launch.PGID, proof)}
	case what == "agent" && l.FinishedTurn(j):
		return recovery{recoverHold, HoldNoReceipt, "the agent finished its turn and its process is gone, but the worker saved no exit status"}
	}
	return recovery{recoverHold, HoldInterrupted, "the worker stopped while the " + what + " ran, or could not save its end"}
}
