package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/model"
)

const worktreeUsage = "usage: tern-kata worktree remove <ref> [--json]"

// worktreeFlags is the flag table of `worktree`: its parser and both completions read it. It writes as no actor, so it has no --as.
var worktreeFlags = []tableFlag{
	{"json", false, "print the removal as JSON", func(p *LaunchPlan, _ string) { p.JSON = true }},
}

// planWorktree parses `tern-kata worktree remove <ref>`, the one form there is.
func planWorktree(args []string) (LaunchPlan, error) {
	plan := LaunchPlan{Subcommand: "worktree"}
	operands, err := scanOperands(args, flagReader("worktree", args, &plan))
	if err != nil {
		return LaunchPlan{}, fmt.Errorf("%w; %s", err, worktreeUsage)
	}
	if len(operands) != 2 || operands[0] != "remove" || strings.TrimSpace(operands[1]) == "" {
		return LaunchPlan{}, errors.New(worktreeUsage)
	}
	plan.TargetRef = strings.TrimSpace(operands[1])
	return plan, nil
}

// removedJSON is what `worktree remove --json` prints: Go field names, one object.
type removedJSON struct {
	Issue      string
	Branch     string
	BranchKept bool
}

// runWorktree is `worktree remove`: it loads the Issue, reads its worktree on this host as the Agent card does, asks the card's
// refusal, and sends the removal `Shift+W` sends. It never forces a tree with changes; the branch goes only once merged, and the
// output says when it was kept. agents are every entry of agents.json with its state.
func runWorktree(plan LaunchPlan, workspace string, agents []model.IssueAgent, send func(model.Cmd) model.Msg, out io.Writer) error {
	target, err := loadAgentTarget(workspace, plan.TargetRef, send)
	if err != nil {
		return subcommandError{err}
	}
	issue := target.Issue
	ref := issue.QualifiedID
	branch, _ := issue.Metadata[model.WorkBranchKey].(string)
	site := model.WorktreeSite{ProjectName: issue.ProjectName, WorkBranch: branch}
	read, ok := send(model.ReadIssueWorktree{IssueUID: issue.UID, IssueRef: ref, IssueTitle: issue.Title, WorktreeSite: site, Wait: true}).(model.IssueWorktreeRead)
	switch {
	case !ok:
		return subcommandError{errors.New("the worktree was not read")}
	case read.Err != nil:
		return subcommandError{errors.New(model.Cannot("remove", "the worktree on "+ref, read.Err))}
	}
	w := read.Worktree
	w.Busy = w.Busy || read.Busy
	onIssue := model.AgentsOnIssue(agents, issue.UID)
	if reason := model.WorktreeRemoveRefusal(true, w, onIssue); reason != "" {
		return subcommandError{errors.New(model.Refused("remove", "the worktree on "+ref, model.Clause(reason)))}
	}
	site.WorkBranch = w.Branch
	removed, ok := send(model.RemoveIssueWorktree{IssueUID: issue.UID, IssueRef: ref, WorktreeSite: site, Path: w.Path}).(model.IssueWorktreeRemoved)
	switch {
	case !ok:
		return subcommandError{errors.New("the removal was not answered")}
	case removed.Err != nil:
		return subcommandError{errors.New(model.Cannot("remove", "worktree "+w.Branch, removed.Err))}
	}
	if plan.JSON {
		line, err := json.Marshal(removedJSON{Issue: ref, Branch: removed.Branch, BranchKept: removed.BranchKept})
		if err != nil {
			return subcommandError{err}
		}
		_, err = fmt.Fprintln(out, string(line))
		return err
	}
	_, err = fmt.Fprintln(out, removed.Sentence())
	return err
}
