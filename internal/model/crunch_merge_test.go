package model

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDecideCrunchMergeHoldsForEachConditionAlone(t *testing.T) {
	ready := func() CrunchPRFacts {
		return CrunchPRFacts{State: "OPEN", Head: "abc", Pushed: "abc", Base: "main", DefaultBranch: "main",
			Mergeable: "MERGEABLE", SincePush: time.Hour, Files: []string{"main.go"},
			MergeState: "CLEAN", Opened: true, Green: []string{"test"}, GreenFor: time.Minute,
			Checks: []CrunchCheck{{Name: "test", State: CrunchCheckPassed}}, Known: []string{"test"}}
	}
	for _, row := range []struct {
		name string
		edit func(*CrunchPRFacts)
		want CrunchMergeAction
	}{
		{"ready", func(*CrunchPRFacts) {}, CrunchMergeNow},
		{"approved", func(f *CrunchPRFacts) { f.ReviewDecision = "APPROVED" }, CrunchMergeNow},
		{"merged by hand", func(f *CrunchPRFacts) { f.State = "MERGED" }, CrunchMergeDone},
		{"closed by hand", func(f *CrunchPRFacts) { f.State = "CLOSED" }, CrunchMergeClosed},
		{"unknown state", func(f *CrunchPRFacts) { f.State = "" }, CrunchMergeWait},
		{"incomplete file list", func(f *CrunchPRFacts) { f.Skipped = true }, CrunchMergePark},
		{"sensitive file", func(f *CrunchPRFacts) { f.Files = append(f.Files, ".github/workflows/ci.yml") }, CrunchMergePark},
		{"sensitive file with failing checks", func(f *CrunchPRFacts) {
			f.Files = []string{".omp/hooks/x.sh"}
			f.Checks[0].State = CrunchCheckFailed
		}, CrunchMergePark},
		{"pushed by someone", func(f *CrunchPRFacts) { f.Head = "def" }, CrunchMergeMoved},
		{"push not shown yet", func(f *CrunchPRFacts) { f.Head, f.SincePush = "def", time.Second }, CrunchMergeWait},
		{"other base", func(f *CrunchPRFacts) { f.Base = "release" }, CrunchMergePark},
		{"draft", func(f *CrunchPRFacts) { f.Draft = true }, CrunchMergeWait},
		{"conflict", func(f *CrunchPRFacts) { f.Mergeable = "CONFLICTING" }, CrunchMergeConflict},
		{"mergeable unknown", func(f *CrunchPRFacts) { f.Mergeable = "UNKNOWN" }, CrunchMergeWait},
		{"behind", func(f *CrunchPRFacts) { f.BehindBy = 1 }, CrunchMergeBehind},
		{"failing check", func(f *CrunchPRFacts) { f.Checks[0].State = CrunchCheckFailed }, CrunchMergeFailing},
		{"failing in its fix round", func(f *CrunchPRFacts) {
			f.Checks[0].State, f.FixRounds, f.Counted = CrunchCheckFailed, 1, true
		}, CrunchMergeFailing},
		{"failing again", func(f *CrunchPRFacts) { f.Checks[0].State, f.FixRounds = CrunchCheckFailed, 1 }, CrunchMergeGiveUp},
		{"pending check", func(f *CrunchPRFacts) { f.Checks[0].State = CrunchCheckPending }, CrunchMergeWait},
		{"changes requested", func(f *CrunchPRFacts) { f.ChangesRequested = true }, CrunchMergeWait},
		{"approval required", func(f *CrunchPRFacts) { f.ReviewDecision = "REVIEW_REQUIRED" }, CrunchMergeWait},
		{"known check not started", func(f *CrunchPRFacts) { f.Known, f.SincePush = []string{"test", "lint"}, time.Minute }, CrunchMergeWait},
		{"known check gone", func(f *CrunchPRFacts) { f.Known = []string{"test", "lint"} }, CrunchMergePark},
		{"no check yet", func(f *CrunchPRFacts) { f.Checks, f.Known, f.Green, f.SincePush = nil, nil, nil, time.Minute }, CrunchMergeWait},
		{"no checks at all", func(f *CrunchPRFacts) { f.Checks, f.Known, f.Green, f.SincePush = nil, nil, nil, 3*time.Minute }, CrunchMergeNow},
		{"green just after the push", func(f *CrunchPRFacts) { f.SincePush = 90 * time.Second }, CrunchMergeWait},
		{"green at one look only", func(f *CrunchPRFacts) { f.Green, f.GreenFor = nil, 0 }, CrunchMergeWait},
		{"another set was green before", func(f *CrunchPRFacts) { f.Green = []string{"cla"} }, CrunchMergeWait},
		{"green not long enough", func(f *CrunchPRFacts) { f.GreenFor = 59 * time.Second }, CrunchMergeWait},
		{"workflow still queued", func(f *CrunchPRFacts) { f.Running = []string{"release"} }, CrunchMergeWait},
		{"blocked while something runs", func(f *CrunchPRFacts) { f.MergeState, f.Running = "BLOCKED", []string{"ci"} }, CrunchMergeWait},
		{"blocked for a moment", func(f *CrunchPRFacts) { f.MergeState = "BLOCKED" }, CrunchMergeWait},
		{"blocked for ten minutes", func(f *CrunchPRFacts) { f.MergeState, f.BlockedFor = "BLOCKED", 10*time.Minute }, CrunchMergePark},
		{"question open", func(f *CrunchPRFacts) { f.Question = "Q1" }, CrunchMergeWait},
		{"package settings changed", func(f *CrunchPRFacts) { f.Packages = []string{"package.json"} }, CrunchMergePark},
		{"no check though others have them", func(f *CrunchPRFacts) {
			f.Checks, f.Known, f.Green, f.SincePush, f.ChecksElsewhere = nil, nil, []string{}, 3*time.Minute, true
		}, CrunchMergeWait},
		{"no check for ten minutes though others have them", func(f *CrunchPRFacts) {
			f.Checks, f.Known, f.Green, f.SincePush, f.ChecksElsewhere = nil, nil, []string{}, 10*time.Minute, true
		}, CrunchMergePark},
		{"GitHub sees a check that does not pass", func(f *CrunchPRFacts) { f.MergeState = "UNSTABLE" }, CrunchMergeWait},
		{"merge state unknown", func(f *CrunchPRFacts) { f.MergeState = "UNKNOWN" }, CrunchMergeWait},
		{"merge queue", func(f *CrunchPRFacts) { f.Queue = true }, CrunchMergePark},
		{"not opened by the run", func(f *CrunchPRFacts) { f.Opened = false }, CrunchMergePark},
	} {
		t.Run(row.name, func(t *testing.T) {
			facts := ready()
			row.edit(&facts)
			if got := DecideCrunchMerge(facts); got.Action != row.want || got.Why == "" {
				t.Fatalf("decision %+v, want %s", got, row.want)
			}
		})
	}
}

func TestCrunchSensitiveFiles(t *testing.T) {
	sensitive := []string{
		".github/workflows/ci.yml", ".github/actions/setup/action.yml", ".gitlab-ci.yml", "ci/Jenkinsfile", ".goreleaser.yaml",
		"scripts/release.sh", ".env.production", "deploy/server.pem", ".npmrc", "CODEOWNERS", ".github/CODEOWNERS", ".husky/pre-commit",
		".githooks/pre-push", ".pre-commit-config.yaml", "lefthook.yml", ".claude/settings.json", "sub/.omp/x.ts", ".codex/config.toml",
		".agents/gate.json",
		".mcp.json", ".opencode/opencode.json", "opencode.json", ".windsurf/rules.md", ".pi/settings.json", "AGENTS.md", "sub/CLAUDE.md",
		".cirrus.yml", ".semaphore/semaphore.yml", ".gitlab/ci/build.yml", ".travis.yaml", ".drone.yaml", "action.yml", "release.ts", "tools/publish.js",
		"scripts/release", "scripts/release/run", ".changeset/config.json", "releases.luau", ".envrc", ".yarnrc.yml", "pip.conf", ".huskyrc.js",
		".github/dependabot.yml",
		"hooks/pre-push", ".hooks/x", "scripts/git-hooks/commit-msg", "tools/pre-commit", "internal/data/claudeplugin/plugin/hooks/hooks.json",
		"plugin/hooks.json", ".ci/build", "ci/run.sh", "scripts/ci.sh", "release.toml", ".release-it.json", "cmd/release/main.go",
	}
	if got := CrunchSensitiveFiles(sensitive, ""); !slices.Equal(got, sensitive) {
		t.Errorf("sensitive: %v", got)
	}
	plain := []string{"main.go", "internal/data/credentials.go", "docs/release-notes.md", "README.md", ".github/ISSUE_TEMPLATE/bug.md", "environment.ts", "package.json"}
	if got := CrunchSensitiveFiles(plain, ""); len(got) != 0 {
		t.Errorf("plain files counted: %v", got)
	}
}

func TestCrunchSensitiveFilesTakesTheFolderGitRunsHooksFrom(t *testing.T) {
	paths := []string{"tools/shims/deploy", "tools/shimsx", "main.go"}
	if got := CrunchSensitiveFiles(paths, "Tools/shims"); !slices.Equal(got, paths[:1]) {
		t.Errorf("hooks folder: %v", got)
	}
	if got := CrunchSensitiveFiles(paths, "."); !slices.Equal(got, paths) {
		t.Errorf("the repository as hooks folder: %v", got)
	}
}

func TestACrunchPlanIsNotDoneWhilePullRequestsAreOpenAndListsWhatToMend(t *testing.T) {
	entry := func(uid string, pr CrunchPR) CrunchIssue {
		pr.Base, pr.Remote, pr.Repo, pr.Number = "main", "origin", "o/r", 7
		return CrunchIssue{UID: uid, Ref: "demo#" + uid, Stage: CrunchMerging, Branch: "work-" + uid, Worktree: "/w/" + uid, PR: &pr}
	}
	run := CrunchRun{State: CrunchRunning, Issues: []CrunchIssue{
		entry("behind", CrunchPR{Behind: true}),
		entry("conflict", CrunchPR{Conflict: true}),
		entry("failing", CrunchPR{Failing: []string{"lint"}}),
		entry("waiting", CrunchPR{Waits: "checks are running: test"}),
		entry("moved", CrunchPR{Moved: true}),
		entry("asked", CrunchPR{Behind: true}),
	}, Questions: []CrunchQuestion{{ID: "Q1", IssueUID: "asked", State: CrunchWaiting}}}
	plan := PlanCrunch(run, nil)
	if plan.Done {
		t.Fatal("done with pull requests open")
	}
	want := map[string][]string{
		"behind":   {"is behind main", "`git fetch origin main`", "crunch-lead pr demo#behind"},
		"conflict": {"conflicts with main", "resolve every conflict", "crunch-lead pr demo#conflict"},
		"failing":  {"failing checks: lint", "gh pr checks 7 --repo o/r", "one fix round"},
		"moved":    {"somebody else pushed", "git merge origin/work-moved"},
	}
	for _, m := range plan.Mend {
		for _, part := range want[m.UID] {
			if !strings.Contains(m.Why, part) {
				t.Errorf("%s lacks %q: %s", m.UID, part, m.Why)
			}
		}
		delete(want, m.UID)
	}
	if len(want) != 0 || len(plan.Mend) != 4 {
		t.Fatalf("mend %+v", plan.Mend)
	}
	if len(plan.Waiting) != 2 || !strings.Contains(plan.Waiting[0].Why, "checks are running") || !strings.Contains(plan.Waiting[1].Why, "question Q1") {
		t.Fatalf("waiting %+v", plan.Waiting)
	}
}

func TestACrunchPlanTakesAParkedIssueThePersonAskedChangesOn(t *testing.T) {
	candidates := []CrunchCandidate{planIssue("1", 1, func(c *CrunchCandidate) {
		c.PRURL, c.Finished, c.ChangesAsked = "https://example.test/pr/1", true, true
	})}
	plan := PlanCrunch(CrunchRun{State: CrunchRunning}, candidates)
	if len(plan.Prepare) != 1 {
		t.Fatalf("%+v", plan)
	}
}
