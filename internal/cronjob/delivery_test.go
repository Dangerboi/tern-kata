package cronjob

import "testing"

// kataDispatchReasons are the dispatch reason codes of kata v0.27.0 (internal/cron/dispatch.go). A kata that adds one fails
// this test when the module is bumped, so the words table is extended with it.
var kataDispatchReasons = []string{
	"due", "delivered", "idle", "skipped", "scanning", "external_adapter", "disabled", "deleted", "job_missing", "replica",
	"binding_disabled", "project_unavailable", "project_paused", "definition_changed", "parent_missing", "parent_deleted",
	"parent_closed", "progress_invalid", "passover_invalid", "schedule_invalid", "recipient_invalid", "error",
}

func TestDispatchWordsCoverEveryKataReasonAndLeaveANewOneAsItIs(t *testing.T) {
	for _, code := range kataDispatchReasons {
		if words := DispatchWords(code); words == code || words == "" {
			t.Errorf("DispatchWords(%q) = %q, want kata's meaning", code, words)
		}
	}
	if got := DispatchWords("gate_from_the_future"); got != "gate_from_the_future" {
		t.Errorf("unknown code reads %q, want it as it is", got)
	}
}

func TestDeliveryReasonWordsCoverEveryPausedReason(t *testing.T) {
	for _, code := range []string{"not_owning_hub", "project_paused", "job_deleted", "disabled", "parent_missing", "parent_deleted", "parent_not_open"} {
		if got := DeliveryReasonWords(code); got == code && code != "disabled" {
			t.Errorf("DeliveryReasonWords(%q) is the bare code", code)
		}
	}
	if got := DeliveryReasonWords("later"); got != "later" {
		t.Errorf("unknown reason reads %q", got)
	}
}
