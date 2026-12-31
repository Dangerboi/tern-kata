package model

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

const (
	// crunchChecksSettle is how long after a push nothing is merged, as checks may not all have appeared.
	crunchChecksSettle = 2 * time.Minute
	// crunchKnownChecksWait is how long a check seen on the pull request before is waited for on a new head. One that has not
	// appeared by then does not run for this head, and the person has to look.
	crunchKnownChecksWait = 10 * time.Minute
	// crunchGreenFor is how long apart two looks have to find the same checks passed.
	crunchGreenFor = time.Minute
	// crunchPushSettle is how long GitHub may take to show a pushed commit as the head.
	crunchPushSettle = 2 * time.Minute
	// crunchBlockedFor is how long GitHub has to block a merge with nothing running before it is left to the person: a required
	// check that has not reported, or a merge state that is behind a new approval, looks the same for a while.
	crunchBlockedFor = 10 * time.Minute
)

// CrunchCheckState is how one check of a pull request's head stands. A skipped or neutral one has passed.
type CrunchCheckState string

const (
	CrunchCheckPending CrunchCheckState = "pending"
	CrunchCheckPassed  CrunchCheckState = "passed"
	CrunchCheckFailed  CrunchCheckState = "failed"
)

type CrunchCheck struct {
	Name  string
	State CrunchCheckState
}

// CrunchPRFacts is what one read of a pull request found, with what the run remembers about it. State, Mergeable and
// ReviewDecision are GitHub's words.
type CrunchPRFacts struct {
	State  string
	Draft  bool
	Head   string
	Base   string
	Checks []CrunchCheck
	// Running are the workflow runs of Head that are queued or running.
	Running []string
	Files   []string
	Skipped bool // the file list could not be read in full
	// HooksDir is the folder of the repository that core.hooksPath of the checkout names, "" for none; Packages are the
	// package.json files whose scripts, hook or publish settings the pull request changes, or that could not be read.
	HooksDir string
	Packages []string
	// ChecksElsewhere says that the base's latest commit or another pull request of the run has checks, so that a head without
	// any has not been checked yet.
	ChecksElsewhere bool
	// BlockedFor is how long GitHub's rules have blocked the merge with nothing running, 0 when an earlier look did not see it.
	BlockedFor time.Duration
	// Question is an open question about the Issue, "" without one.
	Question string

	Mergeable string
	// MergeState is GitHub's mergeStateStatus; Queue says the base branch takes pull requests through a merge queue only.
	MergeState       string
	Queue            bool
	ReviewDecision   string
	ChangesRequested bool
	BehindBy         int

	// Pushed is the commit the run pushed last, SincePush how long ago; DefaultBranch is where the run's pull requests go.
	Pushed        string
	SincePush     time.Duration
	DefaultBranch string
	// Opened says this run opened the pull request.
	Opened bool
	// Known are the names of the checks seen on the pull request before. Green is the set an earlier look found passed with
	// nothing running, GreenFor ago; GreenFor is 0 without one.
	Known    []string
	Green    []string
	GreenFor time.Duration
	// FixRounds counts the rounds after a failing check; Counted says that the round for the failure at hand is under way.
	FixRounds int
	Counted   bool
}

type CrunchMergeAction string

const (
	CrunchMergeNow CrunchMergeAction = "merge"
	// CrunchMergeWait: nothing to do but look again.
	CrunchMergeWait CrunchMergeAction = "wait"
	// CrunchMergeDone: somebody merged it; CrunchMergeClosed: somebody closed it unmerged.
	CrunchMergeDone   CrunchMergeAction = "merged"
	CrunchMergeClosed CrunchMergeAction = "closed"
	// CrunchMergePark leaves it for the person, CrunchMergeGiveUp hands it over after the fix round did not help.
	CrunchMergePark   CrunchMergeAction = "park"
	CrunchMergeGiveUp CrunchMergeAction = "give_up"
	// The lead has something to mend.
	CrunchMergeBehind   CrunchMergeAction = "behind"
	CrunchMergeConflict CrunchMergeAction = "conflict"
	CrunchMergeMoved    CrunchMergeAction = "moved"
	CrunchMergeFailing  CrunchMergeAction = "failing"
)

// CrunchMergeDecision is what to do with a pull request and why, in words. Failed names the checks that failed. Green is set,
// possibly empty, when every check has passed and nothing runs: the sorted names, which a later look has to find again.
type CrunchMergeDecision struct {
	Action CrunchMergeAction
	Why    string
	Failed []string
	Green  []string
	// Blocked says GitHub's rules block the merge with nothing running.
	Blocked bool
}

// DecideCrunchMerge says what one read of a pull request allows. Only CrunchMergeNow merges, and every condition of it is judged
// here from that read.
func DecideCrunchMerge(f CrunchPRFacts) CrunchMergeDecision {
	decide := func(action CrunchMergeAction, format string, args ...any) CrunchMergeDecision {
		return CrunchMergeDecision{Action: action, Why: fmt.Sprintf(format, args...)}
	}
	switch f.State {
	case "MERGED":
		return decide(CrunchMergeDone, "its pull request was merged")
	case "CLOSED":
		return decide(CrunchMergeClosed, "its pull request was closed")
	case "OPEN":
	default:
		return decide(CrunchMergeWait, "GitHub did not say whether it is open")
	}
	// Left for the person whatever the checks say.
	if !f.Opened {
		return decide(CrunchMergePark, "this run did not open it")
	}
	if f.Skipped {
		return decide(CrunchMergePark, "the list of its files could not be read in full, so it may touch CI, releases, credentials, permissions or hooks")
	}
	files := append(CrunchSensitiveFiles(f.Files, f.HooksDir), f.Packages...)
	slices.Sort(files)
	if files = slices.Compact(files); len(files) > 0 {
		return decide(CrunchMergePark, "it changes CI, releases, credentials, permissions or hooks: %s", oneLine(strings.Join(files, ", ")))
	}
	if f.Head != f.Pushed {
		if f.SincePush < crunchPushSettle {
			return decide(CrunchMergeWait, "GitHub does not show the pushed commit yet")
		}
		return decide(CrunchMergeMoved, "somebody else pushed to its branch")
	}
	if f.Base != f.DefaultBranch {
		return decide(CrunchMergePark, "it goes into %s and not into %s", oneLine(f.Base), oneLine(f.DefaultBranch))
	}
	if f.Queue {
		return decide(CrunchMergePark, "%s takes pull requests through a merge queue, which is yours to use", oneLine(f.Base))
	}
	if f.Draft {
		return decide(CrunchMergeWait, "it is a draft")
	}
	if f.Mergeable == "CONFLICTING" || f.MergeState == "DIRTY" {
		return decide(CrunchMergeConflict, "it conflicts with %s", oneLine(f.Base))
	}

	var failed, pending, passed, missing []string
	for _, c := range f.Checks {
		switch c.State {
		case CrunchCheckPassed:
			passed = append(passed, c.Name)
		case CrunchCheckFailed:
			failed = append(failed, oneLine(c.Name))
		default:
			pending = append(pending, oneLine(c.Name))
		}
	}
	if len(failed) > 0 {
		action := CrunchMergeFailing
		if !f.Counted && f.FixRounds > 0 {
			action = CrunchMergeGiveUp
		}
		d := decide(action, "these checks failed: %s", strings.Join(failed, ", "))
		d.Failed = failed
		return d
	}
	var green []string
	if len(pending) == 0 && len(f.Running) == 0 {
		slices.Sort(passed)
		if green = slices.Compact(passed); green == nil {
			green = []string{}
		}
	}
	judged := func(action CrunchMergeAction, format string, args ...any) CrunchMergeDecision {
		d := decide(action, format, args...)
		d.Green = green
		return d
	}
	if f.BehindBy > 0 || f.MergeState == "BEHIND" {
		return judged(CrunchMergeBehind, "it is behind %s", oneLine(f.Base))
	}
	if f.ChangesRequested || f.ReviewDecision == "CHANGES_REQUESTED" {
		return judged(CrunchMergeWait, "a review asks for changes")
	}
	if f.ReviewDecision == "REVIEW_REQUIRED" {
		return judged(CrunchMergeWait, "it needs an approval")
	}
	if len(pending) > 0 {
		return judged(CrunchMergeWait, "checks are running: %s", strings.Join(pending, ", "))
	}
	if len(f.Running) > 0 {
		return judged(CrunchMergeWait, "workflows are running: %s", oneLine(strings.Join(f.Running, ", ")))
	}
	for _, name := range f.Known {
		if !slices.ContainsFunc(f.Checks, func(c CrunchCheck) bool { return c.Name == name }) {
			missing = append(missing, oneLine(name))
		}
	}
	if len(missing) > 0 {
		if f.SincePush < crunchKnownChecksWait {
			return judged(CrunchMergeWait, "checks have not started yet: %s", strings.Join(missing, ", "))
		}
		return judged(CrunchMergePark, "checks that ran before did not run for the pushed commit: %s", strings.Join(missing, ", "))
	}
	if len(f.Checks) == 0 && f.ChecksElsewhere {
		if f.SincePush < crunchKnownChecksWait {
			return judged(CrunchMergeWait, "no check has appeared for it, though the repository has checks elsewhere")
		}
		return judged(CrunchMergePark, "no check ran for the pushed commit, though the repository has checks elsewhere")
	}
	if f.SincePush < crunchChecksSettle {
		return judged(CrunchMergeWait, "it was pushed only just now, and not every check may have appeared")
	}
	if f.GreenFor < crunchGreenFor || !slices.Equal(f.Green, green) {
		return judged(CrunchMergeWait, "its checks have to be found passed once more")
	}
	if f.Mergeable != "MERGEABLE" {
		return judged(CrunchMergeWait, "GitHub has not said yet whether it can be merged")
	}
	switch f.MergeState {
	case "CLEAN", "HAS_HOOKS":
		if f.Question != "" {
			return judged(CrunchMergeWait, "question %s about it is open", f.Question)
		}
		return judged(CrunchMergeNow, "open, checked and up to date")
	case "BLOCKED":
		if f.BlockedFor >= crunchBlockedFor {
			return judged(CrunchMergePark, "the rules of %s block the merge, and nothing is running that could change that", oneLine(f.Base))
		}
		d := judged(CrunchMergeWait, "the rules of %s block the merge", oneLine(f.Base))
		d.Blocked = true
		return d
	}
	return judged(CrunchMergeWait, "GitHub's merge state is %s", cmp.Or(oneLine(f.MergeState), "unknown"))
}

// CrunchSensitiveFiles are those of paths that a person has to look at before they are merged: CI, release and publish steps,
// credentials, permissions, git hooks, and the hooks and settings of agents. hooksDir is the folder of the repository that
// git runs hooks from, "" for none and "." for all of it. It reads names only, and takes too many rather than too few.
// package.json is judged by what changes in it, not here.
func CrunchSensitiveFiles(paths []string, hooksDir string) []string {
	hooksDir = strings.ToLower(hooksDir)
	var out []string
	for _, p := range paths {
		name := strings.ToLower(path.Clean(p))
		hooked := hooksDir == "." || hooksDir != "" && strings.HasPrefix(name, hooksDir+"/")
		if (hooked || crunchSensitive(name)) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// Folders that are sensitive wherever they lie, with everything under them.
var crunchSensitiveDirs = []string{
	".github/workflows", ".github/actions", ".github/rulesets", ".forgejo/workflows", ".gitea/workflows",
	".circleci", ".buildkite", ".teamcity", ".woodpecker", ".husky", ".githooks", ".git-hooks", ".claude", ".omp", ".codex", ".agents",
	".cursor", ".gemini", ".opencode", ".windsurf", ".pi", "secrets", ".secrets", "rulesets",
	".semaphore", ".gitlab/ci", ".changeset", "scripts/release", "scripts/publish",
	"hooks", ".hooks", "git-hooks", "ci", ".ci", "cmd/release", "cmd/publish",
}

// File names, as path.Match patterns, that are sensitive wherever they lie.
var crunchSensitiveNames = []string{
	// CI
	".gitlab-ci.yml", ".travis.yml", ".drone.yml", ".woodpecker.y*ml", "azure-pipelines*.y*ml", "bitbucket-pipelines.yml",
	"appveyor.yml", ".appveyor.yml", "jenkinsfile", "cloudbuild*.y*ml", ".cirrus.y*ml", ".travis.yaml", ".drone.yaml", "action.y*ml",
	// release and publish
	".goreleaser*.y*ml", ".releaserc*", "release.config.*", "release-please-config.json", ".release-please-manifest.json",
	"release*.sh", "release*.py", "release*.ps1", "release*.mjs", "publish*.sh", "publish*.py", "publish*.ps1", "publish*.mjs",
	"release*.js", "release*.cjs", "release*.ts", "release*.luau", "publish*.js", "publish*.cjs", "publish*.ts", "release", "publish",
	// credentials
	".env", ".env.*", ".envrc", ".npmrc", ".yarnrc", ".yarnrc.yml", "pip.conf", ".pypirc", ".netrc", ".git-credentials", ".sops.y*ml", "*.pem", "*.key", "*.p12", "*.pfx",
	"*.keystore", "id_rsa*", "id_ed25519*", "credentials", "credentials.json", "credentials.y*ml", "credentials.toml",
	"secrets.json", "secrets.y*ml", "secrets.toml",
	// more CI and release configuration
	"ci.sh", "ci.ps1", "ci.py", "release.toml", "publish.toml", "release.y*ml", "publish.y*ml", ".release.y*ml", "release.json",
	".release-it*", "release.go", "publish.go", "lerna.json", "cliff.toml",
	// git's hooks, wherever they are kept
	"applypatch-msg", "pre-applypatch", "post-applypatch", "pre-commit", "pre-merge-commit", "prepare-commit-msg", "commit-msg",
	"post-commit", "pre-rebase", "post-checkout", "post-merge", "pre-push", "pre-receive", "update", "post-receive",
	"post-update", "reference-transaction", "push-to-checkout", "pre-auto-gc", "post-rewrite", "sendemail-validate",
	"fsmonitor-watchman",
	// permissions and hooks
	"hooks.json",
	"codeowners", ".huskyrc*", ".mcp.json", "opencode.json*", "agents.md", "claude.md", "gemini.md", ".cursorrules", ".windsurfrules",
	".pre-commit-config.y*ml", ".pre-commit-hooks.y*ml", "lefthook*", ".lefthook*", ".overcommit.yml",
}

func crunchSensitive(p string) bool {
	rooted := "/" + p + "/"
	for _, dir := range crunchSensitiveDirs {
		if strings.Contains(rooted, "/"+dir+"/") {
			return true
		}
	}
	switch p {
	case ".github/settings.yml", ".github/dependabot.yml", ".github/dependabot.yaml", ".github/copilot-instructions.md":
		return true
	}
	name := path.Base(p)
	for _, pattern := range crunchSensitiveNames {
		// The patterns are constants, so Match cannot fail.
		if ok, _ := path.Match(pattern, name); ok {
			return true
		}
	}
	return false
}

// planMerging puts each Issue whose pull request is still to be merged under Mend, when the lead has something to do, or else under
// Waiting. It reports whether there is any, which keeps the run from being done.
func planMerging(run *CrunchRun, plan *CrunchPlan) {
	for _, t := range run.Issues {
		if t.Stage != CrunchMerging {
			continue
		}
		plan.Merging = append(plan.Merging, t.Ref)
		// A question sets the Issue aside as far as it is being worked: it is neither mended nor merged.
		if q := run.OpenQuestion(t); q != nil {
			plan.Waiting = append(plan.Waiting, CrunchLeft{UID: t.UID, Ref: t.Ref, Why: "waits for the answer to question " + q.ID + " before its pull request is merged"})
			continue
		}
		if do := crunchMend(t); do != "" {
			plan.Mend = append(plan.Mend, CrunchLeft{UID: t.UID, Ref: t.Ref, Why: do})
			continue
		}
		why := "waits for its pull request to be merged"
		if t.PR != nil && t.PR.Waits != "" {
			why += ": " + t.PR.Waits
		}
		plan.Waiting = append(plan.Waiting, CrunchLeft{UID: t.UID, Ref: t.Ref, Why: why})
	}
}

// crunchMend says what the lead has to do for an Issue whose pull request cannot merge as it is, "" when there is nothing.
func crunchMend(t CrunchIssue) string {
	pr := t.PR
	if pr == nil {
		return ""
	}
	fetch := fmt.Sprintf("`git fetch %s %s`, `git merge %s/%s`", pr.Remote, pr.Base, pr.Remote, pr.Base)
	again := "run the repository's checks, commit, then `tern-kata crunch-lead pr " + t.Ref + " --title <title> --body-file <file>` again"
	var do string
	switch {
	case pr.Moved:
		do = fmt.Sprintf("somebody else pushed to branch %s. In %s: `git fetch origin %s`, `git merge origin/%s`, read what was pushed, %s.",
			t.Branch, t.Worktree, t.Branch, t.Branch, again)
	case pr.Conflict:
		do = fmt.Sprintf("its pull request conflicts with %s. In %s: %s, resolve every conflict, %s.", pr.Base, t.Worktree, fetch, again)
	case len(pr.Failing) > 0:
		do = fmt.Sprintf("its pull request has failing checks: %s. Read them with `gh pr checks %d --repo %s` and fix the cause in %s",
			strings.Join(pr.Failing, ", "), pr.Number, pr.Repo, t.Worktree)
		if pr.Behind {
			do += ", bring the branch up to date (" + fetch + ")"
		}
		do += ", " + again + ". This is its one fix round: if a check fails again, it goes to the person."
	case pr.Behind:
		do = fmt.Sprintf("its pull request is behind %s. In %s: %s, %s.", pr.Base, t.Worktree, fetch, again)
	default:
		return ""
	}
	return oneLine(do)
}
