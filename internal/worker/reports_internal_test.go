package worker

import (
	"testing"
	"time"
)

// A job listing that frees a job can answer while a delivery pass is reading the folder, after that pass kept the job's
// report: the pass must not mark the folder idle over it.
func TestARescanAskedDuringADeliveryPassOutlivesThatPass(t *testing.T) {
	s := &reportStore{dir: t.TempDir()}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if !s.due(at) {
		t.Fatal("a fresh store is not due")
	}
	s.rescan()
	s.settled(0, at)
	if !s.due(at.Add(time.Second)) {
		t.Fatal("the folder is left idle after a rescan was asked during the pass")
	}
}
