//go:build !windows

package worker_test

import (
	"context"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/hc"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

// uptimeHC answers only the server check, with the uptime it is given.
type uptimeHC struct {
	hc.Client
	uptimeMs int64
}

func (u uptimeHC) Info(context.Context) (hc.ServerInfo, error) {
	return hc.ServerInfo{CoreID: "core-1", Version: "0.1.23", UptimeMs: u.uptimeMs}, nil
}

func TestDoctorWarnsWhenTheHCServerIsSecondsOld(t *testing.T) {
	h := newHCHarness(t)
	warned := func(uptimeMs int64) bool {
		report := worker.Doctor(context.Background(), worker.DoctorOptions{Dirs: h.dirs, HC: uptimeHC{uptimeMs: uptimeMs}})
		for _, c := range report.Checks {
			if c.Subject == "hc" && c.Level == "warn" {
				return true
			}
		}
		return false
	}
	if !warned(3000) {
		t.Error("a server up for 3 s did not warn")
	}
	if warned(3_600_000) {
		t.Error("a server up for an hour warned")
	}
}
