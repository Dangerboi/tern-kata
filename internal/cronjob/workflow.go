package cronjob

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// StepKind is how kata names what a Workflow step runs. A kind outside the constants is held as it came and fails the
// validator's kind rule.
type StepKind string

const (
	StepCommand StepKind = "command"
	StepArgv    StepKind = "argv"
	StepPrompt  StepKind = "prompt"
)

// Kata's limits on a Workflow definition and its names.
const (
	// MaxWorkflowRetries is the most `retries` a step may ask for.
	MaxWorkflowRetries = 100
	// MaxPortableNameBytes is the longest a portable name may be: a step key, a checkout key or a secret name.
	MaxPortableNameBytes = 256
)

// WorkflowDefinition is a kata Workflow definition decoded: what the Workflow card's JSON text and kata's client Workflow
// both become before ValidateWorkflow reads them. The Workflow's name and the size of its text are not part of it.
type WorkflowDefinition struct {
	Version int64
	About   string
	Input   string
	// Options is the adapter's options as decoded JSON: nil when absent, a map[string]any when an object, anything else
	// when kata was handed a value that is not an object.
	Options any
	Steps   []WorkflowStep
}

type WorkflowStep struct {
	Key     string
	Kind    StepKind
	Command string
	// Argv is an argv step's program and arguments, run directly with no shell.
	Argv   []string
	Prompt string
	After  []string
	// Retries is nil when the definition leaves it out, which is no retries.
	Retries *int64
	Options any
}

// RunsProgram reports whether a step of this kind runs a program of its own (a command through sh, an argv directly) rather than an agent.
func (k StepKind) RunsProgram() bool { return k == StepCommand || k == StepArgv }

func (s WorkflowStep) RetryCount() int64 {
	if s.Retries == nil {
		return 0
	}
	return *s.Retries
}

// SkipExitKey is a command step's option naming its skip exit code: the steps after it are skipped and
// the run does not fail.
const SkipExitKey = "skip_exit"

// SkipExit is the step's options.skip_exit, 0 when it has none; an error says the value is not an exit code from 1 to 255.
func (s WorkflowStep) SkipExit() (int, error) {
	options, _ := s.Options.(map[string]any)
	v, ok := options[SkipExitKey]
	if !ok {
		return 0, nil
	}
	if n, err := wholeNumber(v); err == nil && n >= 1 && n <= 255 {
		return n, nil
	}
	return 0, fmt.Errorf("options.%s must be an exit code from 1 to 255", SkipExitKey)
}

type WorkflowRule string

const (
	RuleVersion      WorkflowRule = "version"
	RuleNoSteps      WorkflowRule = "no-steps"
	RuleKey          WorkflowRule = "key"
	RuleDuplicateKey WorkflowRule = "duplicate-key"
	RuleRetries      WorkflowRule = "retries"
	RuleAfter        WorkflowRule = "after"
	RuleKind         WorkflowRule = "kind"
	RuleShape        WorkflowRule = "shape"
	RuleOptions      WorkflowRule = "options"
)

// WorkflowProblem is the first rule a definition breaks. Step is the 1-based position of the step it concerns, 0 for a
// problem of the Workflow itself; Key is that step's key as written, possibly empty.
type WorkflowProblem struct {
	Rule   WorkflowRule
	Step   int
	Key    string
	Detail string
}

// Message is the canonical wording of the problem, the one the Workflow card shows: a step's problem starts with which step.
func (p WorkflowProblem) Message() string {
	switch {
	case p.Step == 0:
		return p.Detail
	case p.Key != "":
		return fmt.Sprintf("Step %q: %s", p.Key, p.Detail)
	}
	return fmt.Sprintf("Step %d: %s", p.Step, p.Detail)
}

func (p *WorkflowProblem) Error() string { return p.Message() }

// ValidateWorkflow checks a definition against kata's rules in kata's order: the version, at least one step, then each step
// in turn (portable key, unique key, retries bound, `after` naming an earlier step, kind and shape, options), then the
// Workflow's own options. It returns the first problem, or nil when kata would take the definition.
func ValidateWorkflow(d WorkflowDefinition) *WorkflowProblem {
	if d.Version != 1 {
		return &WorkflowProblem{Rule: RuleVersion, Detail: `"version" must be 1.`}
	}
	if len(d.Steps) == 0 {
		return &WorkflowProblem{Rule: RuleNoSteps, Detail: `"steps" needs at least one step.`}
	}
	earlier := map[string]bool{}
	for i, step := range d.Steps {
		problem := func(rule WorkflowRule, detail string, args ...any) *WorkflowProblem {
			return &WorkflowProblem{Rule: rule, Step: i + 1, Key: step.Key, Detail: fmt.Sprintf(detail, args...)}
		}
		switch {
		case !PortableName(step.Key):
			return problem(RuleKey, `"key" must be a name of letters, digits, "-", "_" or "." (not "." or ".."), at most %d bytes.`, MaxPortableNameBytes)
		case earlier[step.Key]:
			return problem(RuleDuplicateKey, `"key" is used by an earlier step; keys must be unique.`)
		}
		if step.Retries != nil && (*step.Retries < 0 || *step.Retries > MaxWorkflowRetries) {
			return problem(RuleRetries, `"retries" must be between 0 and %d.`, MaxWorkflowRetries)
		}
		for _, after := range step.After {
			if !earlier[after] {
				return problem(RuleAfter, `"after" names %q, which is not an earlier step; list steps in the order they run.`, after)
			}
		}
		switch step.Kind {
		case StepCommand:
			if strings.TrimSpace(step.Command) == "" || step.Prompt != "" || len(step.Argv) > 0 {
				return problem(RuleShape, `a command step needs "command" and no "prompt" or "argv".`)
			}
		case StepPrompt:
			if strings.TrimSpace(step.Prompt) == "" || step.Command != "" || len(step.Argv) > 0 {
				return problem(RuleShape, `a prompt step needs "prompt" and no "command" or "argv".`)
			}
		case StepArgv:
			switch {
			case step.Command != "" || step.Prompt != "":
				return problem(RuleShape, `an argv step needs "argv" and no "command" or "prompt".`)
			case len(step.Argv) == 0 || step.Argv[0] == "":
				return problem(RuleShape, `an argv step needs a program as argv[0].`)
			case slices.ContainsFunc(step.Argv, func(a string) bool { return strings.Contains(a, "\x00") }):
				return problem(RuleShape, `argv elements cannot contain a NUL byte.`)
			}
		default:
			return problem(RuleKind, `"kind" must be "command", "argv" or "prompt".`)
		}
		if detail := optionsProblem(step.Options); detail != "" {
			return problem(RuleOptions, "%s", detail)
		}
		earlier[step.Key] = true
	}
	if detail := optionsProblem(d.Options); detail != "" {
		return &WorkflowProblem{Rule: RuleOptions, Detail: detail}
	}
	return nil
}

// PortableName is kata's rule for a step key, and the Pane's for a checkout key or secret name: 1 to MaxPortableNameBytes bytes of letters, digits and "-", "_", ".", not "." or "..".
func PortableName(s string) bool {
	if s == "" || len(s) > MaxPortableNameBytes || s == "." || s == ".." || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-_.", r) {
			return false
		}
	}
	return true
}

func optionsProblem(options any) string {
	if options == nil {
		return ""
	}
	object, ok := options.(map[string]any)
	if !ok {
		return `"options" must be an object.`
	}
	if forbiddenOption(object) {
		return `"options" cannot contain credentials or local paths.`
	}
	return ""
}

func forbiddenOption(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		for key, entry := range v {
			switch strings.ToLower(key) {
			case "token", "api_token", "api_key", "password", "secret", "credentials", "authorization", "cwd", "path", "checkout_path", "local_path":
				return true
			}
			if forbiddenOption(entry) {
				return true
			}
		}
	case []any:
		for _, entry := range v {
			if forbiddenOption(entry) {
				return true
			}
		}
	}
	return false
}
