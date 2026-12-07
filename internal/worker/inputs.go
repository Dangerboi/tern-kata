package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

// Typed job inputs (ADR-0023). A job whose options declare inputs has them resolved by kata when the run launches; the
// values travel to the agent or command in the context of the launch and are never written to the journal or into
// command text.

type inputsKey struct{}

func withInputs(ctx context.Context, values []InputValue) context.Context {
	return context.WithValue(ctx, inputsKey{}, values)
}

// inputsOf is the values resolved for the run being launched, none when it has no inputs.
func inputsOf(ctx context.Context) []InputValue {
	v, _ := ctx.Value(inputsKey{}).([]InputValue)
	return v
}

// inputEnv is the values as KATA_INPUT_<NAME>=<value> environment entries.
func inputEnv(values []InputValue) []string {
	env := make([]string, 0, len(values))
	for _, v := range values {
		env = append(env, "KATA_INPUT_"+strings.ToUpper(v.Name)+"="+v.Value)
	}
	return env
}

// inputsJSON is the values as one JSON object with sorted keys, for the prompt. It escapes control characters, so a
// value cannot start a section of its own.
func inputsJSON(values []InputValue) (string, error) {
	m := make(map[string]string, len(values))
	for _, v := range values {
		m[v.Name] = v.Value
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return "", err
	}
	return strings.TrimSpace(b.String()), nil
}

// declaresInputs reports whether a job's or workflow's options declare typed inputs.
func declaresInputs(options any) bool {
	m, ok := options.(map[string]any)
	if !ok {
		return false
	}
	_, hasInputs := m["inputs"]
	_, hasValues := m["input_values"]
	return hasInputs || hasValues
}

// resolveInputs asks kata for the run's inputs just before launch. A returned error is a transport failure: the run
// stays admitted and is tried again. A run whose inputs are missing, invalid or from another version of the job is
// cancelled before anything starts, and cancelled is true.
func (w *Worker) resolveInputs(ctx context.Context, j *Journal) (values []InputValue, cancelled bool, err error) {
	in, err := w.opt.Kata.JobInputs(ctx, j.ProjectID, j.JobUID)
	switch {
	case errors.Is(err, ErrNotFound):
		return nil, true, w.cancelBeforeLaunch(j, cronjob.ReasonInputsUnavailable, "kata did not answer the job's inputs")
	case err != nil:
		return nil, false, err
	case len(in.Errors) > 0:
		return nil, true, w.cancelBeforeLaunch(j, cronjob.ReasonInvalidInputs, in.Errors[0])
	case in.DefinitionEventUID != j.DefinitionEventUID || j.Workflow != nil && in.WorkflowDefinitionEventUID != j.Workflow.EventUID:
		return nil, true, w.cancelBeforeLaunch(j, cronjob.ReasonInvalidInputs, "the job or its workflow changed after this run was admitted")
	}
	values = slices.Clone(in.Values)
	slices.SortFunc(values, func(a, b InputValue) int { return strings.Compare(a.Name, b.Name) })
	return values, false, nil
}

// cancelBeforeLaunch records an admitted run that never started as cancelled, with the reason.
func (w *Worker) cancelBeforeLaunch(j *Journal, code, detail string) error {
	defer w.dropHCEnv(j)
	return w.record(j.RunUID, "cancelled-before-launch", func(j *Journal, at time.Time) error {
		return j.cancelBeforeLaunch(code, detail, at)
	})
}

// firstLaunch reports whether no attempt or step of the run ever reached launching.
func (j *Journal) firstLaunch() bool { return !j.Launched }

// inputsFor is the run's input values for this launch; first says nothing of the run has started yet. They are resolved and checked once, before the run's first launch,
// and kept in memory for the run's life (never in the journal), so a job edited meanwhile does not disturb later steps.
// After a worker restart, or for a resumed attempt, they are resolved again and the current values accepted without the
// definition check: the run already did work, so a failure fails the step with its reason instead of cancelling the run.
// stop is true when the run was ended here.
func (w *Worker) inputsFor(ctx context.Context, j *Journal, first bool) (values []InputValue, stop bool, err error) {
	w.mu.Lock()
	cached, ok := w.inputCache[j.RunUID]
	w.mu.Unlock()
	if ok {
		return cached, false, nil
	}
	if first {
		if values, stop, err = w.resolveInputs(ctx, j); stop || err != nil {
			return nil, stop, err
		}
	} else {
		in, err := w.opt.Kata.JobInputs(ctx, j.ProjectID, j.JobUID)
		switch {
		case err != nil && !errors.Is(err, ErrNotFound):
			return nil, false, err // tried again
		case errors.Is(err, ErrNotFound):
			return nil, true, w.failAttempt(j, cronjob.ReasonMessage(cronjob.ReasonInputsUnavailable, "kata did not answer the job's inputs"))
		case len(in.Errors) > 0:
			return nil, true, w.failAttempt(j, cronjob.ReasonMessage(cronjob.ReasonInvalidInputs, in.Errors[0]))
		}
		values = slices.Clone(in.Values)
		slices.SortFunc(values, func(a, b InputValue) int { return strings.Compare(a.Name, b.Name) })
	}
	w.mu.Lock()
	if w.inputCache == nil {
		w.inputCache = map[string][]InputValue{}
	}
	w.inputCache[j.RunUID] = values
	w.mu.Unlock()
	return values, false, nil
}

func (w *Worker) dropInputs(runUID string) {
	w.mu.Lock()
	delete(w.inputCache, runUID)
	w.mu.Unlock()
}
