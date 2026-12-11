package worker

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

func TestOnlyAReadThatMayPassMakesAJobWaitForItsWorkflow(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"503":         {&APIError{Status: http.StatusServiceUnavailable}, true},
		"429":         {&APIError{Status: http.StatusTooManyRequests}, true},
		"timeout":     {context.DeadlineExceeded, true},
		"stop":        {context.Canceled, true},
		"network":     {&net.OpError{Op: "dial", Err: errors.New("refused")}, true},
		"403":         {&APIError{Status: http.StatusForbidden}, false},
		"not found":   {&APIError{Status: http.StatusNotFound, kind: ErrNotFound}, false},
		"undecodable": {&json.SyntaxError{}, false},
	} {
		if got := readMayPass(tc.err); got != tc.want {
			t.Errorf("%s: readMayPass = %v, want %v", name, got, tc.want)
		}
	}
}

func TestAnUnreadWorkflowHoldsOnlyTheRequestForTheJobVersionListed(t *testing.T) {
	w := &Worker{}
	job := cronjob.Job{UID: "job", DefinitionEventUID: "v2", Definition: cronjob.Definition{Enabled: true}}
	ps := &projectState{jobs: map[string]cronjob.Job{"job": job}, aside: []JobNote{{UID: "job", Unread: true}}}
	if !w.workflowUnread(ps, CronRequest{JobUID: "job", DefinitionEventUID: "v2"}) {
		t.Error("a request for the listed version should wait")
	}
	if w.workflowUnread(ps, CronRequest{JobUID: "job", DefinitionEventUID: "v1"}) {
		t.Error("a request for an older version should be refused at once")
	}
}

func TestARequestNoLongerPendingIsForgottenAsWaiting(t *testing.T) {
	w := &Worker{}
	ps := &projectState{waitingUntil: map[string]time.Time{"gone": {}, "pending": {}}}
	w.dropStaleWaiting(ps, []CronRequest{{UID: "pending"}})
	if _, ok := ps.waitingUntil["gone"]; ok || len(ps.waitingUntil) != 1 {
		t.Fatalf("waiting set %v, want only the pending request", ps.waitingUntil)
	}
}
