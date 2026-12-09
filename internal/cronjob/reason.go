package cronjob

import (
	"slices"
	"strings"
)

// reasonPrefix starts the first line of a Run summary that carries a machine-readable cause, by kata's convention (kata's cron
// reference, "Independent run evidence"): `reason: <code>`, with the detail on the lines after. Any status may carry one; kata
// stores it as text and checks nothing.
const reasonPrefix = "reason: "

// ReasonGateClosed leads the summary of a succeeded workflow Run in which a command step exited with its skip_exit, so the
// steps after it were skipped. herdr-kata reports the same skip with this code.
const ReasonGateClosed = "gate_closed"

// The reason codes of the worker's reports and failed runs (ADR-0020, ADR-0021, ADR-0022), shared with herdr-kata where it
// writes the same ones.
const (
	// ReasonUnsupported leads the report of a job the worker sets aside.
	ReasonUnsupported = "unsupported"
	// ReasonUnsupportedStep leads the report of a job whose workflow has a step kind this worker does not know (kata's code).
	ReasonUnsupportedStep = "unsupported_step"
	// ReasonTimeout leads the summary of a run that exceeded its limit (kata's shared code).
	ReasonTimeout = "timeout"
	// ReasonOverlapSkipped leads the report of occurrences dropped while the job's own run held its overlap gate.
	ReasonOverlapSkipped = "overlap_skipped"
	// ReasonCatchupMissed leads the report of occurrences its catch-up policy dropped.
	ReasonCatchupMissed = "catchup_missed"
	// ReasonConditionSkipped leads the skipped Run of the occurrences a job's condition skipped on one UTC day.
	ReasonConditionSkipped = "condition_skipped"
	// ReasonNotDelivered leads the summary of a wake run that failed because no target could be bound before its deadline.
	ReasonNotDelivered = "not_delivered"
	// ReasonInputsUnavailable and ReasonInvalidInputs lead the summary of a run cancelled before its launch because kata
	// did not answer the job's typed inputs, or answered that they are invalid or changed after the run was admitted.
	ReasonInputsUnavailable = "inputs_unavailable"
	ReasonInvalidInputs     = "invalid_inputs"
	// ReasonAgentNotStarted leads the summary of a run whose agent showed no sign of work after its terminal started.
	ReasonAgentNotStarted = "agent_not_started"
)

// legacyHoldCodes are the hold reasons tern-kata's worker wrote as "<code>: <detail>" before it followed kata's convention.
// ReadReason still reads that shape for them, so earlier runs (and journals) keep their reason. The list never grows: a new
// code is only ever written in the convention's shape.
var legacyHoldCodes = []string{
	"admission_rejected", "create_rejected", "secret_unavailable", "launch_unproven", "interrupted", "no_receipt",
	"group_unproven", "invalid_prompt", "execution_error", "agent_login", "agent_quota",
}

func ReasonMessage(code, detail string) string {
	if detail == "" {
		return reasonPrefix + code
	}
	return reasonPrefix + code + "\n" + detail
}

// ReadReason splits a summary message into its reason code and its detail. It reads kata's convention and the
// "<code>: <detail>" shape tern-kata's worker wrote before it; any other message has no code and is all detail.
func ReadReason(message string) (code, detail string) {
	first, rest, _ := strings.Cut(message, "\n")
	if c, ok := strings.CutPrefix(strings.TrimRight(first, " \r"), reasonPrefix); ok && validReasonCode(c) {
		return c, rest
	}
	if c, d, ok := strings.Cut(message, ": "); ok && slices.Contains(legacyHoldCodes, c) {
		return c, d
	}
	return "", message
}

// Reason is the Run's reason code and the detail under it. kata's structured reason wins; the summary's own first line is
// read when it repeats that code (its detail then is the lines after) or when kata holds no structured reason.
func (r Run) Reason() (code, detail string) {
	code, detail = ReadReason(r.Summary)
	if r.SummaryReason == "" || code == r.SummaryReason {
		return code, detail
	}
	return r.SummaryReason, r.Summary
}

// validReasonCode is the convention's code grammar: [a-z0-9_.-]{1,64}.
func validReasonCode(code string) bool {
	if code == "" || len(code) > 64 {
		return false
	}
	for _, c := range []byte(code) {
		if !('a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '_' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}
