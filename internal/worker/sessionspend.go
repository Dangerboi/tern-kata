package worker

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// What a run cost is what omp recorded in the run's session files. Beside the main session's `<time>_<id>.jsonl` omp
// keeps a folder of the same name holding each subagent's transcript (nested ones one folder deeper) and the advisors'
// `__advisor[.<slug>].jsonl`. Every billed response is in exactly one of them: an assistant message, or a `model_usage`
// entry for a side request or a discarded turn. A `task` result's usage repeats its subagents' and is not added.

type sessionUsage struct {
	Cost *struct {
		Total *float64 `json:"total"`
	} `json:"cost"`
}

type sessionEntry struct {
	Type    string        `json:"type"`
	Usage   *sessionUsage `json:"usage"` // model_usage
	Message *struct {
		Role     string        `json:"role"`
		ToolName string        `json:"toolName"`
		Usage    *sessionUsage `json:"usage"` // assistant
		Details  *struct {
			Usage *sessionUsage `json:"usage"` // a task result's copy of its subagents' spend
		} `json:"details"`
	} `json:"message"`
}

func (u *sessionUsage) cost() *float64 {
	if u == nil || u.Cost == nil {
		return nil
	}
	return u.Cost.Total
}

// sessionSpend is the cost recorded in the transcripts under dir, an attempt's session folder: nil when none recorded
// one. err says some transcript could not be read; total still counts the rest. A folder that does not exist is no
// spend. Only regular `.jsonl` files that start with a session header count, and nothing under `local`, the agent's
// scratch folder, which may hold copies of transcripts.
func sessionSpend(dir string) (total *float64, err error) {
	var sum float64
	var saw bool
	var errs []error
	walkErr := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			if !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			return nil
		case d.IsDir():
			if d.Name() == "local" && path != dir {
				return fs.SkipDir
			}
			return nil
		case !d.Type().IsRegular() || !strings.HasSuffix(d.Name(), ".jsonl"):
			return nil
		}
		if err := readTranscript(path, func(e *sessionEntry) {
			var cost *float64
			switch {
			case e.Type == "model_usage":
				cost = e.Usage.cost()
			case e.Type == "message" && e.Message != nil && e.Message.Role == "assistant":
				cost = e.Message.Usage.cost()
			}
			if cost != nil {
				sum, saw = sum+*cost, true
			}
		}); err != nil {
			errs = append(errs, err)
		}
		return nil
	})
	if walkErr != nil {
		errs = append(errs, walkErr)
	}
	if saw {
		total = &sum
	}
	return total, errors.Join(errs...)
}

// seededCost is what omp's cost gate starts from when it resumes sessionID: the cost recorded in that session's own file,
// its `task` results' included and every other transcript left out.
func seededCost(dir, sessionID string) float64 {
	entries, _ := os.ReadDir(dir)
	var sum float64
	for _, f := range entries {
		if !f.Type().IsRegular() || !strings.HasSuffix(f.Name(), "_"+sessionID+".jsonl") {
			continue
		}
		// A read that fails part way leaves a lower seed, which only tightens the cap.
		_ = readTranscript(filepath.Join(dir, f.Name()), func(e *sessionEntry) {
			var cost *float64
			switch {
			case e.Type == "model_usage":
				cost = e.Usage.cost()
			case e.Type != "message" || e.Message == nil:
			case e.Message.Role == "assistant":
				cost = e.Message.Usage.cost()
			case e.Message.Role == "toolResult" && e.Message.ToolName == "task" && e.Message.Details != nil:
				cost = e.Message.Details.Usage.cost()
			}
			if cost != nil {
				sum += *cost
			}
		})
	}
	return sum
}

// readTranscript calls visit for each entry of the session file at path that may carry a cost. A file with no session
// header in its first two lines (omp may write a title line first) is not a transcript and is left alone; a line that
// does not parse costs only itself.
func readTranscript(path string, visit func(*sessionEntry)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	header := false
	for n := 0; ; n++ {
		line, err := r.ReadBytes('\n')
		switch {
		case !header:
			var head struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(line, &head)
			header = head.Type == "session"
			if !header && (n > 0 || head.Type != "title") {
				return nil
			}
		case bytes.Contains(line, []byte(`"usage"`)): // most lines carry none: they are not decoded
			var e sessionEntry
			if json.Unmarshal(line, &e) == nil {
				visit(&e)
			}
		}
		switch {
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return fmt.Errorf("read %s: %w", path, err)
		}
	}
}

// attemptCost is the cost of the attempt whose folder is dir: what its session files hold beyond what earlier attempts in
// the folder were already counted for (a resume keeps writing the same files), and never less than stdout, the cost its
// output reported. nil when neither recorded one.
func (w *Worker) attemptCost(j *Journal, dir string, stdout *float64) *float64 {
	total, err := sessionSpend(sessionFolder(dir))
	if err != nil {
		w.opt.Log("run %s: its cost may be too low: %v", j.RunUID, err)
	}
	if total == nil {
		return stdout
	}
	cost := *total
	if j.CarriedCost != nil {
		cost = max(0, cost-*j.CarriedCost)
	}
	if stdout != nil && *stdout >= cost {
		return stdout
	}
	return &cost
}
