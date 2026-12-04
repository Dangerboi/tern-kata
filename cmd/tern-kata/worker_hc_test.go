package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/hc"
)

func envMap(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestHCReportWritesResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	env := envMap(map[string]string{hc.EnvResult: path, hc.EnvRun: "r1", hc.EnvStep: "", hc.EnvAttempt: "2"})
	var out strings.Builder
	if err := reportResult("failed", "-", env, strings.NewReader("it broke\n"), &out); err != nil {
		t.Fatal(err)
	}
	got, _, err := hc.ReadResult(path, "r1", "", 2)
	if err != nil || got.Status != "failed" || got.Summary != "it broke\n" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestHCReportOutsideAnAttemptIsRefused(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"empty":       {},
		"no result":   {hc.EnvRun: "r", hc.EnvAttempt: "1"},
		"bad attempt": {hc.EnvResult: "/tmp/x", hc.EnvRun: "r", hc.EnvAttempt: "zero"},
	} {
		err := reportResult("succeeded", "ok", envMap(env), strings.NewReader(""), &strings.Builder{})
		if err == nil || !strings.Contains(err.Error(), "agent terminal the worker started") {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestHCReportRefusesBadStatus(t *testing.T) {
	env := envMap(map[string]string{hc.EnvResult: filepath.Join(t.TempDir(), "r.json"), hc.EnvRun: "r", hc.EnvAttempt: "1"})
	if err := reportResult("great", "x", env, strings.NewReader(""), &strings.Builder{}); err == nil {
		t.Fatal("bad status accepted")
	}
}

func TestHCReportAndExecParse(t *testing.T) {
	look := func(string) (string, bool) { return "", false }
	plan, err := PlanLaunch([]string{"worker", "report", "--status", "succeeded", "--summary", "-"}, look, "v")
	if err != nil || plan.Subcommand != "worker" || len(plan.Operands) != 1 || plan.ReportFlags["status"] != "succeeded" || plan.ReportFlags["summary"] != "-" {
		t.Fatalf("report: %+v, %v", plan, err)
	}
	plan, err = PlanLaunch([]string{"worker", "hc-exec", "/tmp/env.json", "--", "/usr/bin/codex", "--no-daemon", "Read it"}, look, "v")
	if err != nil || !isHCExecForm(plan.Operands) || plan.Operands[2] != "/usr/bin/codex" || plan.Operands[3] != "--no-daemon" {
		t.Fatalf("hc-exec: %+v, %v", plan, err)
	}
	for _, args := range [][]string{
		{"worker", "report", "--status", "succeeded"},
		{"worker", "report", "--summary", "x"},
		{"worker", "status", "--status", "failed", "--summary", "x"},
		{"worker", "hc-exec", "/tmp/env.json"},
	} {
		if _, err := PlanLaunch(args, look, "v"); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestHCReportCarriesNonce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.json")
	env := envMap(map[string]string{hc.EnvResult: path, hc.EnvRun: "r", hc.EnvAttempt: "1", hc.EnvNonce: "n1"})
	if err := reportResult("succeeded", "ok", env, strings.NewReader(""), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	got, _, err := hc.ReadResult(path, "r", "", 1)
	if err != nil || got.Nonce != "n1" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestHCResultFileShape(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.json")
	if err := reportResult("needs-human", "q?", envMap(map[string]string{hc.EnvResult: path, hc.EnvRun: "r", hc.EnvStep: "s", hc.EnvAttempt: "1"}), strings.NewReader(""), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m["step"] != "s" || m["status"] != "needs-human" {
		t.Fatalf("%s %v", raw, err)
	}
}
