//go:build unix

package ciscripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	old       = "2020-01-01T00:00:00Z"
)

type scratch struct {
	t                        *testing.T
	dir, client, origin, bin string
	env                      []string
}

type result struct {
	code     int
	out, err string
}

// newScratch is a checkout holding the real CI scripts, with a bare repository standing in for GitHub.
func newScratch(t *testing.T) *scratch {
	t.Helper()
	dir := t.TempDir()
	s := &scratch{t: t, dir: dir, client: filepath.Join(dir, "client"), origin: filepath.Join(dir, "origin.git"), bin: filepath.Join(dir, "bin")}
	s.env = []string{
		"PATH=" + s.bin + ":" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		"GITHUB_SERVER_URL=" + dir, "GITHUB_REPOSITORY=origin",
	}
	for _, name := range []string{"ci/leg.sh", "ci/test-group.sh", "ci/test-groups.json", "ci/legs.json", "workflows/ci.yml"} {
		data, err := os.ReadFile(filepath.Join("../../.github", name))
		if err != nil {
			t.Fatal(err)
		}
		s.write(filepath.Join(s.client, ".github", name), string(data))
	}
	if err := os.MkdirAll(s.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	s.git(s.client, "init", "--quiet", "--bare", s.origin)
	s.git(s.origin, "config", "uploadpack.allowFilter", "true")
	s.git(s.origin, "mktree")
	s.git(s.client, "init", "--quiet")
	s.git(s.client, "add", ".")
	s.gitAt(old, s.client, "commit", "--quiet", "-m", "old")
	s.git(s.client, "remote", "add", "origin", s.origin)
	// Waits between retries are counted, not waited.
	s.program(filepath.Join(s.bin, "sleep"), `echo "$1" >>"`+filepath.Join(dir, "sleeps")+`"`)
	return s
}

func (s *scratch) write(path, content string) {
	s.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s *scratch) program(path, body string) {
	s.t.Helper()
	s.write(path, "#!/bin/sh\n"+body+"\n")
	if err := os.Chmod(path, 0o755); err != nil {
		s.t.Fatal(err)
	}
}

func (s *scratch) run(env []string, name string, args ...string) result {
	s.t.Helper()
	cmd := exec.Command(name, args...)
	if _, err := os.Stat(s.client); err == nil {
		cmd.Dir = s.client
	}
	cmd.Env = append(slices.Clone(s.env), env...)
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
		s.t.Fatal(err)
	}
	return result{cmd.ProcessState.ExitCode(), out.String(), errOut.String()}
}

func (s *scratch) gitEnv(env []string, repo string, args ...string) string {
	s.t.Helper()
	done := s.run(env, "git", append([]string{"-C", repo}, args...)...)
	if done.code != 0 {
		s.t.Fatalf("git %v: %s", args, done.err)
	}
	return strings.TrimSpace(done.out)
}

func (s *scratch) git(repo string, args ...string) string { return s.gitEnv(nil, repo, args...) }

func (s *scratch) gitAt(date, repo string, args ...string) string {
	return s.gitEnv([]string{"GIT_COMMITTER_DATE=" + date, "GIT_AUTHOR_DATE=" + date}, repo, args...)
}

func (s *scratch) leg(args ...string) result {
	s.t.Helper()
	return s.run(nil, "sh", append([]string{".github/ci/leg.sh"}, args...)...)
}

func (s *scratch) passes() []string {
	return strings.Fields(s.git(s.origin, "for-each-ref", "--format=%(refname)", "refs/ci/ok/"))
}

func (s *scratch) legs(content string) {
	s.write(filepath.Join(s.client, ".github/ci/legs.json"), content)
}

func (s *scratch) pass(date, message string) string {
	return s.gitAt(date, s.origin, "commit-tree", "-m", message, emptyTree)
}

func (r result) want(t *testing.T, code int, out, err string) {
	t.Helper()
	if r.code != code || !strings.Contains(r.out, out) || !strings.Contains(r.err, err) {
		t.Errorf("exit %d, want %d with %q and %q\nstdout: %s\nstderr: %s", r.code, code, out, err, r.out, r.err)
	}
}

func TestPassOfAnOldCommitSurvivesPrune(t *testing.T) {
	s := newScratch(t)
	s.leg("mark", "test-cmd").want(t, 0, "Recorded", "")
	recorded := s.passes()
	if len(recorded) != 1 {
		t.Fatalf("passes: %v", recorded)
	}
	if got := s.git(s.origin, "log", "-1", "--format=%T|%P|%cn", recorded[0]); got != emptyTree+"||github-actions[bot]" {
		t.Errorf("pass commit: %s", got)
	}
	at, err := strconv.ParseInt(s.git(s.origin, "log", "-1", "--format=%ct", recorded[0]), 10, 64)
	if err != nil || time.Since(time.Unix(at, 0)) > 2*time.Minute {
		t.Errorf("pass dated %d, %v", at, err)
	}
	s.git(s.origin, "update-ref", "refs/ci/ok/x/y/old", s.pass(old, "old pass"))
	s.leg("prune").want(t, 0, "", "")
	if got := s.passes(); !slices.Equal(got, recorded) {
		t.Errorf("after prune: %v, want %v", got, recorded)
	}
	s.leg("hit", "test-cmd").want(t, 0, "hit=true", "")
}

func TestMarkThatKeepsFailingWarnsAndExitsZero(t *testing.T) {
	s := newScratch(t)
	s.run([]string{"GITHUB_REPOSITORY=nowhere"}, "sh", ".github/ci/leg.sh", "mark", "test-cmd").want(t, 0, "::warning::Could not record", "")
	sleeps, err := os.ReadFile(filepath.Join(s.dir, "sleeps"))
	if err != nil || len(strings.Fields(string(sleeps))) != 2 {
		t.Errorf("waits between tries: %q, %v", sleeps, err)
	}
}

func TestFailedLookupIsNotAMissingPass(t *testing.T) {
	s := newScratch(t)
	s.git(s.client, "remote", "set-url", "origin", filepath.Join(s.dir, "nowhere"))
	required := s.leg("require")
	required.want(t, 1, "", "could not list the pass refs on origin; re-run this job")
	if strings.Contains(required.err, "has no CI pass") {
		t.Errorf("reads as a missing pass: %s", required.err)
	}
	s.leg("all").want(t, 0, "all=false", "")
	s.leg("hit", "test-cmd").want(t, 0, "hit=false", "")
}

func TestEveryNameOfAOneLineLegsFileCounts(t *testing.T) {
	s := newScratch(t)
	s.legs(`["a","b"]`)
	s.leg("mark", "b").want(t, 0, "", "")
	s.leg("require").want(t, 1, "", "has no CI pass for: a\n")
	s.leg("all").want(t, 0, "all=false", "")
	s.leg("mark", "a").want(t, 0, "", "")
	s.leg("require").want(t, 0, "has a CI pass for every leg", "")
	s.leg("all").want(t, 0, "all=true", "")
}

func TestLegsFileWithoutNamesPassesNothing(t *testing.T) {
	s := newScratch(t)
	check := func() {
		t.Helper()
		s.leg("require").want(t, 1, "", "cannot read the leg names")
		s.leg("all").want(t, 0, "all=false", "")
	}
	for _, content := range []string{"[]", "", "not json", `[{"name": "test-cmd"}]`} {
		s.legs(content)
		check()
	}
	if err := os.Remove(filepath.Join(s.client, ".github/ci/legs.json")); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestPruneKeepsAPassRecordedAgainWhileItRuns(t *testing.T) {
	s := newScratch(t)
	stale := s.pass(old, "old pass")
	for _, name := range []string{"again", "stale"} {
		s.git(s.origin, "update-ref", "refs/ci/ok/x/y/"+name, stale)
	}
	fresh := s.pass(time.Now().UTC().Format(time.RFC3339), "new pass")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	// Records the first pass again between prune's read and its delete.
	s.program(filepath.Join(s.bin, "git"), `for a; do [ "$a" != push ] || "`+git+`" -C "`+s.origin+`" update-ref refs/ci/ok/x/y/again `+fresh+`; done
exec "`+git+`" "$@"`)
	pruned := s.leg("prune")
	if err := os.Remove(filepath.Join(s.bin, "git")); err != nil {
		t.Fatal(err)
	}
	pruned.want(t, 0, "Deleted 1 of 2 pass refs", "")
	if got := s.passes(); !slices.Equal(got, []string{"refs/ci/ok/x/y/again"}) {
		t.Fatalf("after prune: %v", got)
	}
	if got := s.git(s.origin, "rev-parse", "refs/ci/ok/x/y/again"); got != fresh {
		t.Errorf("the pass recorded again is %s, want %s", got, fresh)
	}
}

func TestPruneFailsWhenADeletionIsRefused(t *testing.T) {
	s := newScratch(t)
	s.git(s.origin, "update-ref", "refs/ci/ok/x/y/stale", s.pass(old, "old pass"))
	s.program(filepath.Join(s.origin, "hooks/pre-receive"), "exit 1")
	s.leg("prune").want(t, 1, "", "could not delete 1 old pass refs")
}

// restGroup runs test-group.sh's rest group with go and bun replaced: go list fails for ./... when listFails.
func restGroup(s *scratch, listFails bool) result {
	s.t.Helper()
	all := `echo example/other`
	if listFails {
		all = `echo "go: broken module" >&2; exit 1`
	}
	s.program(filepath.Join(s.bin, "go"), `case "$*" in
"list ./...") `+all+` ;;
list*) echo example/named ;;
esac`)
	s.program(filepath.Join(s.bin, "bun"), "exit 0")
	return s.run(nil, "sh", ".github/ci/test-group.sh", "rest")
}

func TestRestGroupFailsWhenGoListFails(t *testing.T) {
	s := newScratch(t)
	restGroup(s, false).want(t, 0, "", "")
	restGroup(s, true).want(t, 1, "", "go: broken module")
}

func TestRestGroupFailsWhenAListLacksARow(t *testing.T) {
	for name, drop := range map[string]struct{ file, row string }{
		"group":             {"ci/test-groups.json", `{"name": "cmd", "pkg": "./cmd/tern-kata"},`},
		"test leg":          {"ci/legs.json", `"test-cmd",`},
		"test matrix row":   {"workflows/ci.yml", `- {group: cmd, family: cmd, save: true}`},
		"static leg":        {"ci/legs.json", `"static-windows",`},
		"static matrix row": {"workflows/ci.yml", `windows, `},
	} {
		t.Run(name, func(t *testing.T) {
			s := newScratch(t)
			path := filepath.Join(s.client, ".github", drop.file)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), drop.row) {
				t.Fatalf("%s has no %q", drop.file, drop.row)
			}
			s.write(path, strings.Replace(string(data), drop.row, "", 1))
			restGroup(s, false).want(t, 1, "", "differ")
		})
	}
}
