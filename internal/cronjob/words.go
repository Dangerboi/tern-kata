package cronjob

// RunReasonWords is the words of a reason code on a Run in the given status. A hold, which kata records as unknown, reads as
// HoldWords does; a run of any other status that carries kata's shared timeout code did time out.
func RunReasonWords(status RunStatus, code string) string {
	if code == ReasonTimeout && status != RunUnknown {
		return "Timed out"
	}
	return HoldWords(code)
}

// HoldWords is the sentence-case words of a hold or pause reason code. A code a newer kata sends comes back as it is.
func HoldWords(code string) string {
	switch code {
	case "agent_quota":
		return "Quota reached"
	case "agent_login":
		return "Login required"
	case "interrupted":
		return "Interrupted"
	case "launch_unproven":
		return "Launch not confirmed"
	case "no_receipt":
		return "No receipt from the agent"
	case "group_unproven":
		return "Process group not confirmed"
	case "invalid_prompt":
		return "Invalid prompt"
	case "execution_error":
		return "Execution error"
	case "admission_rejected":
		return "Admission rejected"
	case "create_rejected":
		return "Create rejected"
	case "inputs_unavailable":
		return "Inputs unavailable"
	case "invalid_inputs":
		return "Invalid inputs"
	case "execution_not_enabled":
		return "Not allowed to run here"
	case "cron_permission_denied":
		return "Not allowed to report runs"
	case "secret_unavailable":
		return "Secret unavailable"
	case "occupant_changed":
		return "Terminal changed"
	case "agent_lost":
		return "Agent lost"
	case "no_result":
		return "No result from the agent"
	case "no_activity":
		return "No activity"
	case "agent_error":
		return "Agent error"
	case "launch_ambiguous":
		return "Launch ambiguous"
	case "needs_human", "needs-human":
		return "Needs a person"
	case "timeout":
		return "Timeout not confirmed"
	case "failed":
		return "Failed"
	case "paused_passed_over":
		return "Passed over while paused"
	case "unsupported_step":
		return "Unsupported step"
	case "wake_uncertain":
		return "Wake not confirmed"
	case "not_delivered":
		return "Not delivered"
	case "agent_not_started":
		return "Agent did not start"
	case "gate_closed":
		return "Skip exit"
	case "unsupported":
		return "Unsupported"
	case "overlap_skipped":
		return "Overlap skipped"
	case "catchup_missed":
		return "Catch-up missed"
	case "condition_skipped":
		return "Condition skipped"
	}
	return code
}
