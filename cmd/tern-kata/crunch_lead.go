package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// crunchRunEnv names the run a lead's session works for: `agent --crunch` sets it (agentEnv).
const crunchRunEnv = "TERN_KATA_CRUNCH"

// crunchWorkerEnv names, as `<run uid>:<name>`, the run whose agent a session is in a run with full agents: `agent
// --crunch-worker` sets it. Such a session is no lead.
const crunchWorkerEnv = "TERN_KATA_CRUNCH_WORKER"

// crunchFileLimit caps a design or question file.
const crunchFileLimit = 256 << 10

const crunchLeadUsage = "usage: tern-kata crunch-lead state|next [--json] | prepared <ref> --files <a,b> --design-file <file> [--hold <q,q>] | " +
	"question <ref> --file <q.json> [--replaces <id>] | hold <ref> --for <q,q> | asked | answer <id> --text <text>|--recommended | " +
	"start <ref> [--closes agent|run] [--confirmer <name>] [--again] [--brief-file <file>] | finish <ref> [--commit <sha>] [--test <command>]... | " +
	"pr <ref> --title <title> --body-file <file> | fail <ref> --reason <word> --message <text> | hand-over <ref> --message <text> | provider-error --status <n> --message <text> [--agent <name>] | " +
	"recover <ref> | activity --agent <name> [--running]"

// crunchLeadForm is one verb: what its operand is called ("" for none) and the flags it needs and takes.
type crunchLeadForm struct {
	verb               model.CrunchLeadVerb
	operand            string
	required, optional []string
}

func (f crunchLeadForm) flags() []string { return slices.Concat(f.required, f.optional) }

var crunchLeadForms = []crunchLeadForm{
	{model.CrunchLeadState, "", nil, []string{"json"}},
	{model.CrunchLeadNext, "", nil, []string{"json"}},
	{model.CrunchLeadPrepared, "<ref>", []string{"files", "design-file"}, []string{"hold"}},
	{model.CrunchLeadQuestion, "<ref>", []string{"file"}, []string{"replaces"}},
	{model.CrunchLeadHold, "<ref>", []string{"for"}, nil},
	{model.CrunchLeadAsked, "", nil, nil},
	{model.CrunchLeadAnswer, "<id>", nil, []string{"text", "recommended"}},                        // one of the two
	{model.CrunchLeadStart, "<ref>", nil, []string{"closes", "confirmer", "again", "brief-file"}}, // work set aside keeps its closer
	{model.CrunchLeadFinish, "<ref>", nil, []string{"commit", "test"}},                            // a close that waits to be accepted names no commit
	{model.CrunchLeadPR, "<ref>", []string{"title", "body-file"}, nil},
	{model.CrunchLeadFail, "<ref>", []string{"reason", "message"}, nil},
	{model.CrunchLeadHandOver, "<ref>", []string{"message"}, nil},
	{model.CrunchLeadProviderError, "", []string{"status", "message"}, []string{"agent"}},
	{model.CrunchLeadRecover, "<ref>", nil, nil},
	{model.CrunchLeadActivity, "", []string{"agent"}, []string{"running"}},
	{model.CrunchLeadWaiting, "", nil, []string{"over", "form"}},
	{model.CrunchLeadTurnOver, "", nil, []string{"cut"}},
}

// crunchLeadFlags is the flag table of every verb; crunchLeadForms says which verb takes which. --json is read with the other
// commands' (subcommandFlag).
var crunchLeadFlags = []tableFlag{
	{"files", true, "the files the design changes, comma-separated", func(p *LaunchPlan, v string) { p.Lead.Files = v }},
	{"design-file", true, "the design, - for standard input", func(p *LaunchPlan, v string) { p.Lead.DesignFile = v }},
	{"hold", true, "questions whose answer could affect the Issue", func(p *LaunchPlan, v string) { p.Lead.Questions = v }},
	{"file", true, "the question as JSON, - for standard input", func(p *LaunchPlan, v string) { p.Lead.QuestionFile = v }},
	{"replaces", true, "the question this one takes the place of", func(p *LaunchPlan, v string) { p.Lead.Call.QuestionID = v }},
	{"for", true, "questions whose answer could affect the Issue", func(p *LaunchPlan, v string) { p.Lead.Questions = v }},
	{"text", true, "the person's answer", func(p *LaunchPlan, v string) { p.Lead.Call.Text = v }},
	{"recommended", false, "the answer was the recommended one", func(p *LaunchPlan, _ string) { p.Lead.Call.Recommended = true }},
	{"closes", true, "who closes the Issue: agent or run", func(p *LaunchPlan, v string) { p.Lead.Closes = v }},
	{"confirmer", true, "who confirms the work when the lead does it itself", func(p *LaunchPlan, v string) { p.Lead.Call.Confirmer = v }},
	{"again", false, "redo the start of an Issue being worked and print its brief", func(p *LaunchPlan, _ string) { p.Lead.Call.Again = true }},
	{"brief-file", true, "the task of the Issue's agent in a run with full agents, - for standard input", func(p *LaunchPlan, v string) { p.Lead.BriefFile = v }},
	{"commit", true, "the finished commit", func(p *LaunchPlan, v string) { p.Lead.Call.Commit = v }},
	{"test", true, "a test that passed; may be given again", func(p *LaunchPlan, v string) { p.Lead.Call.Tests = append(p.Lead.Call.Tests, v) }},
	{"title", true, "the pull request's title", func(p *LaunchPlan, v string) { p.Lead.Call.Title = v }},
	{"body-file", true, "the pull request's body, - for standard input", func(p *LaunchPlan, v string) { p.Lead.BodyFile = v }},
	{"reason", true, "one word for why the try failed", func(p *LaunchPlan, v string) { p.Lead.Call.Reason = v }},
	{"message", true, "what happened", func(p *LaunchPlan, v string) { p.Lead.Message = v }},
	{"status", true, "the provider's HTTP status, 0 for none", func(p *LaunchPlan, v string) { p.Lead.Status = v }},
	{"agent", true, "the subagent the error or the activity came from", func(p *LaunchPlan, v string) { p.Lead.Call.Agent = v }},
	{"running", false, "a tool call of the subagent has been going on for a while", func(p *LaunchPlan, _ string) { p.Lead.Call.Running = true }},
	{"over", false, "the lead no longer waits inside a turn", func(p *LaunchPlan, _ string) { p.Lead.Call.Over = true }},
	{"form", false, "what the lead waits for is a question form", func(p *LaunchPlan, _ string) { p.Lead.Call.Form = true }},
	{"cut", false, "the lead's turn was cut short", func(p *LaunchPlan, _ string) { p.Lead.Call.Cut = true }},
}

// crunchLeadArgs is a `crunch-lead` command line: the call as far as the line gives it, and what is still to be read or checked.
type crunchLeadArgs struct {
	Call                                      model.CrunchLeadCall
	Files, Questions, Closes, Status, Message string
	DesignFile, QuestionFile, BriefFile       string
	BodyFile                                  string
}

// parseCrunchLeadText takes the word after --text or --message as it is, whatever it starts with: it is an agent's or a
// provider's own words. ok is false for every other argument.
func parseCrunchLeadText(args []string, i *int, plan *LaunchPlan) (ok bool) {
	arg := args[*i]
	if (arg != "--text" && arg != "--message") || *i+1 >= len(args) {
		return false
	}
	*i++
	if arg == "--text" {
		plan.Lead.Call.Text = args[*i]
	} else {
		plan.Lead.Message = args[*i]
	}
	return true
}

func crunchList(value string) []string {
	var list []string
	for part := range strings.SplitSeq(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			list = append(list, part)
		}
	}
	return list
}

// planCrunchLead parses `tern-kata crunch-lead <verb>`. The run comes from the environment; a line without it is planned all
// the same and refused when it runs.
func planCrunchLead(args []string, lookup func(string) (string, bool)) (LaunchPlan, error) {
	plan := LaunchPlan{Subcommand: "crunch-lead"}
	var given []string
	read := flagReader("crunch-lead", args, &plan)
	operands, err := scanOperands(args, func(i *int) error {
		name, _, _ := strings.Cut(strings.TrimPrefix(args[*i], "--"), "=")
		if name != "test" && slices.Contains(given, name) {
			return fmt.Errorf("crunch-lead: --%s is given twice", name)
		}
		given = append(given, name)
		return read(i)
	})
	if err != nil {
		if strings.Contains(err.Error(), crunchLeadUsage) {
			return LaunchPlan{}, err
		}
		return LaunchPlan{}, fmt.Errorf("%w; %s", err, crunchLeadUsage)
	}
	refuse := func(format string, a ...any) (LaunchPlan, error) {
		return LaunchPlan{}, fmt.Errorf("crunch-lead: "+format+"; %s", append(a, crunchLeadUsage)...)
	}
	if len(operands) == 0 {
		return refuse("a verb is needed")
	}
	at := slices.IndexFunc(crunchLeadForms, func(f crunchLeadForm) bool { return string(f.verb) == operands[0] })
	if at < 0 {
		return refuse("unknown verb %q", operands[0])
	}
	form := crunchLeadForms[at]
	for _, name := range given {
		if !slices.Contains(form.flags(), name) {
			return refuse("%s does not take --%s", form.verb, name)
		}
	}
	for _, name := range form.required {
		if !slices.Contains(given, name) {
			return refuse("%s needs --%s", form.verb, name)
		}
	}
	operands = operands[1:]
	want := 0
	if form.operand != "" {
		want = 1
	}
	if len(operands) > want {
		return refuse("unexpected argument %q", operands[want])
	}
	if len(operands) < want || want == 1 && strings.TrimSpace(operands[0]) == "" {
		return refuse("%s needs %s", form.verb, form.operand)
	}
	lead := &plan.Lead
	call := &lead.Call
	call.Verb = form.verb
	switch form.operand {
	case "<ref>":
		call.Ref = strings.TrimSpace(operands[0])
	case "<id>":
		call.QuestionID = strings.TrimSpace(operands[0])
	}
	if slices.Contains(given, "files") {
		if call.Files = crunchList(lead.Files); len(call.Files) == 0 {
			return refuse("--files names no file")
		}
	}
	for _, name := range []string{"hold", "for"} {
		if slices.Contains(given, name) {
			if call.Questions = crunchList(lead.Questions); len(call.Questions) == 0 {
				return refuse("--%s names no question", name)
			}
		}
	}
	if slices.Contains(given, "closes") {
		call.Closer = model.CrunchCloser(lead.Closes)
		if call.Closer != model.CrunchAgentCloses && call.Closer != model.CrunchRunCloses {
			return refuse("--closes takes agent or run, not %q", lead.Closes)
		}
	}
	if slices.Contains(given, "status") {
		status, err := strconv.Atoi(lead.Status)
		if err != nil || status < 0 {
			return refuse("--status takes a number, not %q", lead.Status)
		}
		call.Status = status
	}
	switch form.verb {
	case model.CrunchLeadFail, model.CrunchLeadHandOver:
		if strings.TrimSpace(lead.Message) == "" {
			return refuse("--message must be non-empty")
		}
		call.Text = lead.Message
	case model.CrunchLeadProviderError:
		call.Text = lead.Message // a provider may give none
	case model.CrunchLeadAnswer:
		// Without --text the answer is the question's recommendation.
		if strings.TrimSpace(call.Text) == "" && (slices.Contains(given, "text") || !call.Recommended) {
			return refuse("answer needs --text with words in it, or --recommended")
		}
	}
	run, _ := lookup(crunchRunEnv)
	if call.RunUID = strings.TrimSpace(run); call.RunUID == "" {
		worker, _ := lookup(crunchWorkerEnv)
		call.RunUID, call.Worker, _ = strings.Cut(strings.TrimSpace(worker), ":")
		if call.Worker != "" && call.Agent == "" {
			call.Agent = call.Worker
		}
	}
	// The session kata-plugin names on a claim it makes for a subagent. omp's and pi's extensions set the first for the
	// lead's shell, as kata reads it; Codex and Claude Code name their own.
	for _, name := range []string{"KATA_TRANSCRIPT_SESSION_ID", "CODEX_THREAD_ID", "CLAUDE_CODE_SESSION_ID"} {
		if call.Session, _ = lookup(name); call.Session != "" {
			break
		}
	}
	return plan, nil
}

// readCrunchFile is the text of the file flag names, standard input for "-", at most crunchFileLimit long.
func readCrunchFile(flag, path string, stdin io.Reader) (string, error) {
	from := stdin
	if path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return "", fmt.Errorf("%s: %w", flag, err)
		}
		defer file.Close()
		from = file
	}
	text, err := io.ReadAll(io.LimitReader(from, crunchFileLimit+1))
	if err != nil {
		return "", fmt.Errorf("%s: %w", flag, err)
	}
	if len(text) > crunchFileLimit {
		return "", fmt.Errorf("%s: %s is longer than %d KiB", flag, path, crunchFileLimit>>10)
	}
	return string(text), nil
}

// parseCrunchQuestion reads a question file. A key it does not know is refused, so a misspelled one is not silently lost.
func parseCrunchQuestion(text string) (model.CrunchQuestion, error) {
	var file struct {
		Text           string   `json:"text"`
		Findings       string   `json:"findings"`
		Options        []string `json:"options"`
		Recommendation string   `json:"recommendation"`
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&file)
	if err == nil {
		if _, more := decoder.Token(); !errors.Is(more, io.EOF) {
			err = errors.New("there is more after the object")
		}
	}
	if err == nil && strings.TrimSpace(file.Text) == "" {
		err = errors.New("text is empty")
	}
	if err != nil {
		return model.CrunchQuestion{}, fmt.Errorf("--file: a question is one JSON object with text, findings, options and recommendation: %w", err)
	}
	return model.CrunchQuestion{Text: file.Text, Findings: file.Findings, Options: file.Options, Recommendation: file.Recommendation}, nil
}

// runCrunchLead is `crunch-lead`: it reads the file the verb names, sends the call and prints what the lead reads.
func runCrunchLead(plan LaunchPlan, workspace string, stdin io.Reader, send func(model.Cmd) model.Msg, out io.Writer) error {
	lead := plan.Lead
	call := lead.Call
	if call.RunUID == "" {
		return subcommandError{fmt.Errorf("tern-kata crunch-lead is only for a Crunch run's lead: %s is not set", crunchRunEnv)}
	}
	call.Workspace, call.JSON = workspace, plan.JSON
	if lead.DesignFile != "" {
		design, err := readCrunchFile("--design-file", lead.DesignFile, stdin)
		if err != nil {
			return subcommandError{err}
		}
		call.Design = design
	}
	if lead.BriefFile != "" {
		brief, err := readCrunchFile("--brief-file", lead.BriefFile, stdin)
		if err != nil {
			return subcommandError{err}
		}
		if strings.TrimSpace(brief) == "" {
			return subcommandError{errors.New("--brief-file is empty")}
		}
		call.Brief = brief
	}
	if lead.BodyFile != "" {
		body, err := readCrunchFile("--body-file", lead.BodyFile, stdin)
		if err != nil {
			return subcommandError{err}
		}
		call.Body = body
	}
	if lead.QuestionFile != "" {
		text, err := readCrunchFile("--file", lead.QuestionFile, stdin)
		if err != nil {
			return subcommandError{err}
		}
		question, err := parseCrunchQuestion(text)
		if err != nil {
			return subcommandError{err}
		}
		question.Replaces = call.QuestionID
		call.Question = question
	}
	answered, ok := send(call).(model.CrunchLeadAnswered)
	if !ok {
		return subcommandError{fmt.Errorf("crunch-lead %s was not answered", call.Verb)}
	}
	switch {
	case plan.JSON && answered.Err == nil:
		return writeCrunchJSON(out, &answered.Run, answered.Plan)
	case answered.Text != "":
		if _, err := fmt.Fprintln(out, strings.TrimRight(answered.Text, "\n")); err != nil {
			return err
		}
	}
	if answered.Err != nil {
		return subcommandError{answered.Err}
	}
	return nil
}
