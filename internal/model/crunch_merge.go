package model

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

const (
	// crunchNoChecksWait is how long after a push a pull request without any check waits for one to appear.
	crunchNoChecksWait = 2 * time.Minute
	// crunchKnownChecksWait is how long a check seen on the pull request before is waited for on a new head. One that has not
	// appeared by then does not run for this head.
	crunchKnownChecksWait = 10 * time.Minute
	// crunchPushSettle is how long GitHub may take to show a pushed commit as the head.
	crunchPushSettle = 2 * time.Minute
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
	State   string
	Draft   bool
	Head    string
	Base    string
	Checks  []CrunchCheck
	Files   []string
	Skipped bool // the file list could not be read in full

	Mergeable        string
	ReviewDecision   string
	ChangesRequested bool
	BehindBy         int

	// Pushed is the commit the run pushed last, SincePush how long ago; DefaultBranch is where the run's pull requests go.
	Pushed        string
	SincePush     time.Duration
	DefaultBranch string
	// Known are the names of the checks seen on the pull request before.
	Known []string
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

// CrunchMergeDecision is what to do with a pull request and why, in words. Failed names the checks that failed.
type CrunchMergeDecision struct {
	Action CrunchMergeAction
	Why    string
	Failed []string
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
	if f.Skipped {
		return decide(CrunchMergePark, "the list of its files could not be read in full, so it may touch CI, releases, credentials, permissions or hooks")
	}
	if files := CrunchSensitiveFiles(f.Files); len(files) > 0 {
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
	if f.Draft {
		return decide(CrunchMergeWait, "it is a draft")
	}
	if f.Mergeable == "CONFLICTING" {
		return decide(CrunchMergeConflict, "it conflicts with %s", oneLine(f.Base))
	}

	var failed, pending, missing []string
	for _, c := range f.Checks {
		switch c.State {
		case CrunchCheckPassed:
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
	if f.BehindBy > 0 {
		return decide(CrunchMergeBehind, "it is behind %s", oneLine(f.Base))
	}
	if f.ChangesRequested || f.ReviewDecision == "CHANGES_REQUESTED" {
		return decide(CrunchMergeWait, "a review asks for changes")
	}
	if f.ReviewDecision == "REVIEW_REQUIRED" {
		return decide(CrunchMergeWait, "it needs an approval")
	}
	if len(pending) > 0 {
		return decide(CrunchMergeWait, "checks are running: %s", strings.Join(pending, ", "))
	}
	for _, name := range f.Known {
		if !slices.ContainsFunc(f.Checks, func(c CrunchCheck) bool { return c.Name == name }) {
			missing = append(missing, oneLine(name))
		}
	}
	if len(missing) > 0 && f.SincePush < crunchKnownChecksWait {
		return decide(CrunchMergeWait, "checks have not started yet: %s", strings.Join(missing, ", "))
	}
	if len(f.Checks) == 0 && f.SincePush < crunchNoChecksWait {
		return decide(CrunchMergeWait, "it has no check yet")
	}
	if f.Mergeable != "MERGEABLE" {
		return decide(CrunchMergeWait, "GitHub has not said yet whether it can be merged")
	}
	return decide(CrunchMergeNow, "open, checked and up to date")
}

// CrunchSensitiveFiles are those of paths that a person has to look at before they are merged: CI, release and publish steps,
// credentials, permissions, git hooks, and the hooks and settings of agents. It reads names only, and takes too many rather than
// too few.
func CrunchSensitiveFiles(paths []string) []string {
	var out []string
	for _, p := range paths {
		if crunchSensitive(strings.ToLower(path.Clean(p))) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// Folders that are sensitive wherever they lie, with everything under them.
var crunchSensitiveDirs = []string{
	".github/workflows", ".github/actions", ".github/rulesets", ".forgejo/workflows", ".gitea/workflows",
	".circleci", ".buildkite", ".teamcity", ".woodpecker", ".husky", ".githooks", ".git-hooks", ".claude", ".omp", ".codex", ".agents",
	".cursor", ".gemini", "secrets", ".secrets", "rulesets",
}

// File names, as path.Match patterns, that are sensitive wherever they lie.
var crunchSensitiveNames = []string{
	// CI
	".gitlab-ci.yml", ".travis.yml", ".drone.yml", ".woodpecker.y*ml", "azure-pipelines*.y*ml", "bitbucket-pipelines.yml",
	"appveyor.yml", ".appveyor.yml", "jenkinsfile", "cloudbuild*.y*ml",
	// release and publish
	".goreleaser*.y*ml", ".releaserc*", "release.config.*", "release-please-config.json", ".release-please-manifest.json",
	"release*.sh", "release*.py", "release*.ps1", "release*.mjs", "publish*.sh", "publish*.py", "publish*.ps1", "publish*.mjs",
	// credentials
	".env", ".env.*", ".npmrc", ".pypirc", ".netrc", ".git-credentials", ".sops.y*ml", "*.pem", "*.key", "*.p12", "*.pfx",
	"*.keystore", "id_rsa*", "id_ed25519*", "credentials", "credentials.json", "credentials.y*ml", "credentials.toml",
	"secrets.json", "secrets.y*ml", "secrets.toml",
	// permissions and hooks
	"codeowners", ".pre-commit-config.y*ml", ".pre-commit-hooks.y*ml", "lefthook*", ".lefthook*", ".overcommit.yml",
}

func crunchSensitive(p string) bool {
	rooted := "/" + p + "/"
	for _, dir := range crunchSensitiveDirs {
		if strings.Contains(rooted, "/"+dir+"/") {
			return true
		}
	}
	if p == ".github/settings.yml" {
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
func planMerging(run *CrunchRun, plan *CrunchPlan) (merging bool) {
	for _, t := range run.Issues {
		if t.Stage != CrunchMerging {
			continue
		}
		merging = true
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
	return merging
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
