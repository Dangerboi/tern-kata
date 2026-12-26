package worker

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func writeTranscript(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

const sessionHeader = `{"type":"session","version":3,"id":"x"}`

func turnLine(cost float64) string {
	return `{"type":"message","id":"a","message":{"role":"assistant","content":[],"usage":{"cost":{"total":` + strconv.FormatFloat(cost, 'f', -1, 64) + `}}}}`
}

func sideLine(cost float64) string {
	return `{"type":"model_usage","id":"b","purpose":"title","usage":{"cost":{"total":` + strconv.FormatFloat(cost, 'f', -1, 64) + `}}}`
}

func taskLine(cost float64) string {
	return `{"type":"message","id":"c","message":{"role":"toolResult","toolName":"task","details":{"usage":{"cost":{"total":` + strconv.FormatFloat(cost, 'f', -1, 64) + `}}}}}`
}

// spendTree is a session folder holding every kind of file omp leaves in one. The billed responses add up to powers of
// two, so a missed or repeated one shows in the total.
func spendTree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	main := filepath.Join(dir, "2026-01-01T00-00-00-000Z_root")
	writeTranscript(t, main+".jsonl",
		`{"type":"title","v":1,"title":"a title","pad":"   "}`, sessionHeader,
		turnLine(1), sideLine(2), sideLine(4) /* a discarded turn, re-journaled */, taskLine(1000),
		`not json "usage"`, `{"type":"message","message":{"role":"user","content":"\"usage\""}}`)
	writeTranscript(t, filepath.Join(main, "__advisor.jsonl"), sessionHeader, turnLine(8))
	writeTranscript(t, filepath.Join(main, "__advisor.reviewer.jsonl"), sessionHeader, turnLine(16))
	writeTranscript(t, filepath.Join(main, "Scout.jsonl"), sessionHeader, turnLine(32), taskLine(2000))
	writeTranscript(t, filepath.Join(main, "Scout", "Inner.jsonl"), sessionHeader, turnLine(64))
	writeTranscript(t, filepath.Join(main, "Scout", "__advisor.jsonl"), sessionHeader, sideLine(128))
	// None of these is a transcript of the run.
	writeTranscript(t, filepath.Join(main, "local", "copy.jsonl"), sessionHeader, turnLine(4000))
	writeTranscript(t, filepath.Join(main, "Scout", "local", "copy.jsonl"), sessionHeader, turnLine(8000))
	writeTranscript(t, filepath.Join(main, "notes.jsonl"), turnLine(16000))
	writeTranscript(t, filepath.Join(main, "output.md"), sessionHeader, turnLine(32000))
	outside := filepath.Join(t.TempDir(), "elsewhere.jsonl")
	writeTranscript(t, outside, sessionHeader, turnLine(64000))
	if err := os.Symlink(outside, filepath.Join(main, "link.jsonl")); err != nil {
		t.Log("no symlinks here:", err)
	}
	return dir
}

func TestEveryBilledResponseOfARunsSessionFilesCountsOnce(t *testing.T) {
	total, err := sessionSpend(spendTree(t))
	if err != nil || total == nil || *total != 255 {
		t.Fatalf("spend %v, %v, want 255", total, err)
	}
}

func TestAResumedSessionSeedsOmpsGateFromItsOwnFileOnly(t *testing.T) {
	if got := seededCost(spendTree(t), "root"); got != 1007 {
		t.Fatalf("seed %v, want the root file's turns, side requests and task results: 1007", got)
	}
}

func TestNoRecordedCostIsUnreported(t *testing.T) {
	dir := t.TempDir()
	writeTranscript(t, filepath.Join(dir, "t_root.jsonl"), sessionHeader, `{"type":"message","message":{"role":"assistant","usage":{"input":1}}}`)
	for _, d := range []string{dir, filepath.Join(dir, "missing")} {
		if total, err := sessionSpend(d); total != nil || err != nil {
			t.Fatalf("%s: spend %v, %v, want none", d, total, err)
		}
	}
}

func TestAnUnreadableSessionFileIsLoggedAndTheOthersStillCount(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("file modes do not keep this user from reading")
	}
	dir := t.TempDir()
	root := filepath.Join(sessionFolder(dir), "t_root")
	writeTranscript(t, root+".jsonl", sessionHeader, turnLine(2))
	writeTranscript(t, filepath.Join(root, "Scout.jsonl"), sessionHeader, turnLine(4))
	if err := os.Chmod(filepath.Join(root, "Scout.jsonl"), 0); err != nil {
		t.Fatal(err)
	}
	var logged []string
	w := &Worker{opt: Options{Log: func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }}}
	if got := w.attemptCost(&Journal{RunUID: "run"}, dir, nil); got == nil || *got != 2 {
		t.Errorf("cost %v, want the readable file's 2", got)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "may be too low") || !strings.Contains(logged[0], "Scout.jsonl") {
		t.Errorf("logged %q", logged)
	}
}

func TestAnAttemptCostsWhatTheFilesAddNeverLessThanItsOutput(t *testing.T) {
	dir := t.TempDir()
	writeTranscript(t, filepath.Join(sessionFolder(dir), "t_root.jsonl"), sessionHeader, turnLine(3))
	w := &Worker{}
	for _, c := range []struct {
		name            string
		carried, stdout *float64
		want            float64
	}{
		{"the files alone", nil, nil, 3},
		{"less than the output reported", nil, usd(5), 5},
		{"a resume counts only what earlier attempts did not", usd(1), usd(0.5), 2},
		{"transcripts deleted since", usd(4), usd(0.5), 0.5},
	} {
		got := w.attemptCost(&Journal{CarriedCost: c.carried}, dir, c.stdout)
		if got == nil || math.Abs(*got-c.want) > 1e-9 {
			t.Errorf("%s: cost %v, want %v", c.name, got, c.want)
		}
	}
	if got := w.attemptCost(&Journal{}, t.TempDir(), usd(2)); got == nil || *got != 2 {
		t.Errorf("no session folder: cost %v, want the output's 2", got)
	}
}
