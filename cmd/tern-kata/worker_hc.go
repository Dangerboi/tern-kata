package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"

	"github.com/Dangerboi/tern-kata/internal/hc"
)

// The variables an hc agent terminal carries, set by the worker from the attempt it launches: the result file's absolute
// path, the run, the step (empty for a prompt job) and the attempt number. `worker report` reads them.
const (
	envResultPath = "TERN_KATA_RESULT"
	envRunUID     = "TERN_KATA_RUN"
	envStep       = "TERN_KATA_STEP"
	envAttempt    = "TERN_KATA_ATTEMPT"
	// envNonce is the launch nonce, when the worker sets one; report copies it into the result.
	envNonce = "TERN_KATA_NONCE"
)

var reportFlagNames = []string{"status", "summary"}

const (
	reportUsage = "usage: tern-kata worker report --status succeeded|failed|needs-human --summary <text|->"
	hcExecUsage = "usage: tern-kata worker hc-exec <envfile> -- <command> [args...]"
)

// isHCExecForm reports whether operands are `hc-exec <envfile> <argv...>` (the -- between them was consumed by the parser).
func isHCExecForm(operands []string) bool { return len(operands) >= 3 && operands[0] == "hc-exec" }

// workerHCFormError is the usage error of the two forms a worker's agent runs, or nil: report takes --status and --summary
// and nothing else, hc-exec takes no flag of its own, and neither flag belongs to any other form.
func workerHCFormError(plan LaunchPlan, operands []string) error {
	if plan.Subcommand != "worker" {
		return nil
	}
	switch {
	case slices.Equal(operands, []string{"report"}):
		for _, name := range reportFlagNames {
			if _, ok := plan.ReportFlags[name]; !ok {
				return errors.New(reportUsage)
			}
		}
	case len(plan.ReportFlags) > 0:
		return errors.New("worker: --status and --summary apply to `tern-kata worker report` only")
	case len(operands) > 0 && operands[0] == "hc-exec" && !isHCExecForm(operands):
		return errors.New(hcExecUsage)
	}
	return nil
}

// runWorkerHCForm runs `worker report` or `worker hc-exec` when plan is one of them; neither needs the worker or a kata daemon.
func runWorkerHCForm(plan LaunchPlan, stdin io.Reader, out io.Writer) (handled bool, err error) {
	if plan.Subcommand != "worker" {
		return false, nil
	}
	switch {
	case slices.Equal(plan.Operands, []string{"report"}):
		return true, reportResult(plan.ReportFlags["status"], plan.ReportFlags["summary"], os.LookupEnv, stdin, out)
	case isHCExecForm(plan.Operands):
		return true, runHCExec(plan.Operands[1], plan.Operands[2:])
	}
	return false, nil
}

// reportResult is `worker report`: it writes the result file the worker's attempt named in its environment.
func reportResult(status, summary string, lookup func(string) (string, bool), stdin io.Reader, out io.Writer) error {
	get := func(name string) string { v, _ := lookup(name); return v }
	path, run := get(envResultPath), get(envRunUID)
	attempt, convErr := strconv.Atoi(get(envAttempt))
	if path == "" || run == "" || convErr != nil || attempt < 1 {
		return subcommandError{fmt.Errorf("worker report runs inside an agent terminal the worker started: %s, %s and %s are not all set", envResultPath, envRunUID, envAttempt)}
	}
	if summary == "-" {
		raw, err := io.ReadAll(io.LimitReader(stdin, hc.MaxResultBytes+1))
		if err != nil {
			return subcommandError{fmt.Errorf("worker report: reading the summary from stdin: %w", err)}
		}
		summary = string(raw)
	}
	r := hc.Result{RunUID: run, Step: get(envStep), Attempt: attempt, Status: status, Summary: summary, Nonce: get(envNonce)}
	if err := hc.WriteResult(path, r); err != nil {
		return subcommandError{fmt.Errorf("worker report: %w", err)}
	}
	_, err := fmt.Fprintf(out, "reported %s\n", status)
	return err
}
