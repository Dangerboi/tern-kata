package model

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// A question and its answer are comments on their Issue: words for the person, then a fenced JSON block for tern-kata. Every
// line of text that came from an Issue or an agent is quoted, so that none of it can open or close a fence that reads as ours.
const (
	crunchQuestionFence = "```tern-kata-question"
	crunchAnswerFence   = "```tern-kata-answer"
)

// CrunchQuestionComment is the comment that holds the question q.
func CrunchQuestionComment(q CrunchQuestion) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Crunch question %s on %s\n\n", oneLine(q.ID), oneLine(q.IssueRef))
	quote(&b, q.Text)
	if q.Findings != "" {
		b.WriteString("\nFindings:\n\n")
		quote(&b, q.Findings)
	}
	if len(q.Options) > 0 {
		b.WriteString("\nOptions:\n\n")
		for i, option := range q.Options {
			fmt.Fprintf(&b, "%d. %s\n", i+1, oneLine(option))
		}
	}
	if q.Recommendation != "" {
		b.WriteString("\nRecommendation:\n\n")
		quote(&b, q.Recommendation)
	}
	fenced(&b, crunchQuestionFence, q)
	return b.String()
}

// CrunchAnswerComment is the comment that holds the person's answer to q.
func CrunchAnswerComment(q CrunchQuestion) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Answer to Crunch question %s\n\n", oneLine(q.ID))
	quote(&b, q.Answer)
	fenced(&b, crunchAnswerFence, struct {
		ID       string `json:"id"`
		IssueUID string `json:"issue_uid"`
		Answer   string `json:"answer"`
	}{q.ID, q.IssueUID, q.Answer})
	return b.String()
}

// ParseCrunchQuestion reads the question back from the comment body, false when body does not end in a question block.
func ParseCrunchQuestion(body string) (CrunchQuestion, bool) {
	var q CrunchQuestion
	lines := strings.Split(strings.TrimRight(normalizeNewlines(body), " \t\n"), "\n")
	n := len(lines)
	if n < 3 || lines[n-1] != "```" || lines[n-3] != crunchQuestionFence {
		return q, false
	}
	if json.Unmarshal([]byte(lines[n-2]), &q) != nil || q.ID == "" {
		return CrunchQuestion{}, false
	}
	return q, true
}

// fenced ends b with value as one line of JSON in a fence: JSON escapes every newline, so the value cannot end it early.
func fenced(b *strings.Builder, fence string, value any) {
	// Strings and string slices always marshal.
	raw, _ := json.Marshal(value)
	fmt.Fprintf(b, "\n%s\n%s\n```\n", fence, raw)
}

func normalizeNewlines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

func quote(b *strings.Builder, text string) {
	for line := range strings.SplitSeq(normalizeNewlines(text), "\n") {
		b.WriteString("> ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
}

// CrunchFlagsText says in words what a run started with flags takes on.
func CrunchFlagsText(flags CrunchFlags) string {
	var lines []string
	floor := CrunchDefaultFloor
	if flags.Priority != nil {
		floor = *flags.Priority
	}
	if flags.All {
		lines = append(lines, "Takes every ready Issue, whatever its priority.")
	} else {
		lines = append(lines, fmt.Sprintf("Takes ready Issues of priority P%d or more urgent.", floor))
	}
	if flags.Label != "" {
		lines = append(lines, fmt.Sprintf("Only Issues labelled %q, and what blocks them.", oneLine(flags.Label)))
	}
	if flags.Limit > 0 {
		lines = append(lines, fmt.Sprintf("Starts at most %d Issues.", flags.Limit))
	}
	if flags.Parallel > 0 {
		lines = append(lines, fmt.Sprintf("Works at most %d at a time.", flags.Parallel))
	}
	if flags.Verify {
		lines = append(lines, "Each Issue's work is confirmed by a second agent before it closes.")
	}
	switch {
	case flags.Merge:
		lines = append(lines, "Each finished branch is pushed with a pull request, which the run merges once its checks and reviews allow.")
	case flags.PR:
		lines = append(lines, "Each finished branch is pushed with a pull request, which you merge.")
	}
	if flags.FullAgents {
		lines = append(lines, "Each Issue is worked by an agent in a terminal of its own, not by a subagent of the lead.")
	}
	return "A Crunch run over this Project.\n\n" + strings.Join(lines, "\n")
}

// crunchBranch names the finished branch of t and the folder it was made in: an ovnfs checkout has a repository of its own, so the
// branch may be in that folder alone.
func crunchBranch(t CrunchIssue) string {
	text := " (branch " + oneLine(t.Branch)
	if t.Worktree != "" {
		text += " in " + oneLine(t.Worktree)
	}
	return text + ")"
}

// CrunchSummary is what the run did, for its Issue when it ends.
func CrunchSummary(run CrunchRun, plan CrunchPlan) string {
	var closed, parked, handed, needs, skipped, blocked, left, unaccepted []string
	for _, t := range run.Unaccepted() {
		unaccepted = append(unaccepted, oneLine(t.Ref+" "+t.Title))
	}
	for _, t := range run.Issues {
		line := oneLine(t.Ref + " " + t.Title)
		why := oneLine(t.Reason)
		if why != "" {
			why = ": " + why
		}
		switch t.Stage {
		case CrunchClosed:
			// A commit on a closed Issue says that it still waits for its merge.
			if t.Commit != "" && t.Branch != "" {
				line += crunchBranch(t)
			}
			closed = append(closed, line)
		case CrunchParked:
			if t.PR != nil {
				line += ": " + oneLine(t.PR.URL)
				if t.PR.Note != "" {
					line += " (" + oneLine(t.PR.Note) + ")"
				}
			}
			parked = append(parked, line)
		case CrunchHanded:
			if t.Finished {
				if t.Branch != "" {
					line += crunchBranch(t)
				}
				handed = append(handed, line)
			} else {
				needs = append(needs, line+why)
			}
		case CrunchSkipped:
			skipped = append(skipped, line+why)
		case CrunchPassed:
			skipped = append(skipped, line+": "+cmp.Or(oneLine(t.Reason), "another session claimed it first"))
		}
	}
	for _, w := range plan.Waiting {
		blocked = append(blocked, oneLine(w.Ref+": "+w.Why))
	}
	// Only a stopped run ends with Issues that could still have been worked on.
	var unstarted []string
	if run.Stopped {
		for _, c := range slices.Concat(plan.Prepare, plan.Check, plan.Start) {
			unstarted = append(unstarted, oneLine(c.Ref+" "+c.Title))
		}
	}
	var unanswered []string
	for _, q := range run.Questions {
		if q.State != CrunchWaiting && q.State != CrunchUnanswered {
			continue
		}
		var held []string
		for _, t := range run.Issues {
			if t.UID != q.IssueUID && slices.Contains(t.HeldFor, q.ID) {
				held = append(held, t.Ref)
			}
		}
		for _, ref := range plan.Holds[q.ID] {
			if ref != q.IssueRef && !slices.Contains(held, ref) {
				held = append(held, ref)
			}
		}
		line := q.IssueRef + ": " + q.Text
		if len(held) > 0 {
			line += " (holds up " + strings.Join(held, ", ") + ")"
		}
		unanswered = append(unanswered, oneLine(line))
	}
	for _, l := range plan.LeftOut {
		// An Issue the run ended is listed above.
		if !slices.ContainsFunc(run.Issues, func(t CrunchIssue) bool { return t.UID == l.UID && t.Stage.Ended() }) {
			left = append(left, oneLine(l.Ref+": "+l.Why))
		}
	}
	if plan.BelowFloor > 0 {
		left = append(left, fmt.Sprintf("%d below the priority floor", plan.BelowFloor))
	}

	var b strings.Builder
	b.WriteString("Crunch run ended.\n")
	if run.Stopped {
		b.WriteString("You stopped it, so it did not work everything it could have.\n")
	}
	for _, section := range []struct {
		title string
		lines []string
	}{
		{"Closed", closed},
		{"Pull requests for you to merge", parked},
		{"Closed without the lead having accepted the report", unaccepted},
		{"Handed over, finished and waiting to be merged", handed},
		{"Needs you", needs},
		{"Questions without an answer", unanswered},
		{"Blocked", blocked},
		{"Not started when the run stopped", unstarted},
		{"Skipped", skipped},
		{"Left out", left},
	} {
		if len(section.lines) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n%s:\n", section.title)
		for _, line := range section.lines {
			fmt.Fprintf(&b, "- %s\n", line)
		}
	}
	if len(closed)+len(parked)+len(handed)+len(needs)+len(unanswered)+len(blocked)+len(unstarted)+len(skipped)+len(left) == 0 {
		b.WriteString("\nThere was nothing to work on.\n")
	}
	var terminals []string
	for _, t := range run.Issues {
		if run.Flags.FullAgents && t.Block != "" {
			terminals = append(terminals, fmt.Sprintf("%s (block %s)", t.Ref, t.Block))
		}
	}
	if len(terminals) > 0 {
		fmt.Fprintf(&b, "\nThe run closes no agent's terminal. Close those still open when you are done with them: %s.\n", strings.Join(terminals, ", "))
	}
	return b.String()
}

// crunchOpenLabels are the labels that mean an Issue has something to settle before it can be worked.
var crunchOpenLabels = []string{"needs-triage", "needs-exploration", "needs-review"}

// CrunchToSettle names the labels of an Issue that mean open questions, for a preview; "" when it has none.
func CrunchToSettle(labels []string) string {
	var open []string
	for _, label := range crunchOpenLabels {
		if slices.Contains(labels, label) {
			open = append(open, label)
		}
	}
	if len(open) == 0 {
		return ""
	}
	return "to settle: " + strings.Join(open, ", ")
}

// crunchDesignSections are the headings a design file needs, in the order the list names them.
var crunchDesignSections = []string{"Current code", "Files", "Change", "Acceptance", "Blockers", "Open questions"}

// crunchPlaceholder reports whether a line under a heading only says that there is nothing.
func crunchPlaceholder(line string) bool {
	switch strings.ToLower(strings.Trim(line, " \t-*+>_`.:()[]!?")) {
	case "", "none", "n/a", "na", "nothing", "no", "tbd", "todo", "unknown":
		return true
	}
	return false
}

// CheckCrunchDesign returns what a design lacks: each section that is missing or says nothing, and each of files that is not named
// under Files. Only Blockers and Open questions may say that there is nothing: the others have to name something to work on
// or to check.
func CheckCrunchDesign(markdown string, files []string) []string {
	filled := map[string]bool{}
	var named strings.Builder
	current, level, inFence := "", 0, false
	for line := range strings.SplitSeq(normalizeNewlines(markdown), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
		} else if !inFence {
			if depth, title, ok := heading(trimmed); ok {
				if i := slices.IndexFunc(crunchDesignSections, func(s string) bool { return strings.EqualFold(s, title) }); i >= 0 {
					current, level = crunchDesignSections[i], depth
				} else if depth <= level {
					current = ""
				}
				continue
			}
		}
		if current == "" || trimmed == "" || strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			continue
		}
		if current != "Blockers" && current != "Open questions" && crunchPlaceholder(trimmed) {
			continue
		}
		filled[current] = true
		if current == "Files" {
			named.WriteString(trimmed)
			named.WriteByte('\n')
		}
	}
	var lacks []string
	for _, section := range crunchDesignSections {
		if !filled[section] {
			lacks = append(lacks, fmt.Sprintf("the section %q is missing or says nothing", section))
		}
	}
	for _, file := range files {
		if !namesFile(named.String(), file) {
			lacks = append(lacks, fmt.Sprintf("%s is not named under Files", file))
		}
	}
	return lacks
}

// heading reads a Markdown heading line.
func heading(line string) (depth int, title string, ok bool) {
	title = strings.TrimLeft(line, "#")
	depth = len(line) - len(title)
	if depth == 0 || depth > 6 || (title != "" && title[0] != ' ' && title[0] != '\t') {
		return 0, "", false
	}
	return depth, strings.TrimSpace(strings.TrimRight(strings.TrimSpace(title), "#:")), true
}

// namesFile reports whether text holds file as a whole path, not as part of a longer one.
func namesFile(text, file string) bool {
	part := func(c byte) bool {
		return c == '_' || c == '-' || c == '/' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	for from := 0; file != ""; {
		i := strings.Index(text[from:], file)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(file)
		before := start == 0 || !part(text[start-1]) && text[start-1] != '.' ||
			// "./" in front names the same file.
			strings.HasSuffix(text[:start], "./") && (start == 2 || !part(text[start-3]) && text[start-3] != '.')
		// A full stop may end the sentence; one followed by more of the name does not.
		after := end == len(text) || !part(text[end]) && (text[end] != '.' || end+1 == len(text) || !part(text[end+1]))
		if before && after {
			return true
		}
		from = start + 1
	}
	return false
}
