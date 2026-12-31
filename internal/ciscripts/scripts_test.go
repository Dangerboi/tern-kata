//go:build unix

package ciscripts

import (
	"context"
	"encoding/json"
	"net"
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
	// leg.sh bounds its calls with GNU timeout, which runners have and a stock macOS lacks.
	if _, err := exec.LookPath("timeout"); err != nil {
		t.Skip("no timeout command")
	}
	dir := t.TempDir()
	s := &scratch{t: t, dir: dir, client: filepath.Join(dir, "client"), origin: filepath.Join(dir, "origin.git"), bin: filepath.Join(dir, "bin")}
	s.env = []string{
		"PATH=" + s.bin + ":" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		"GITHUB_SERVER_URL=" + dir, "GITHUB_REPOSITORY=origin",
	}
	for _, name := range []string{".github/ci/leg.sh", ".github/ci/check-legs.sh", ".github/ci/test-group.sh", ".github/ci/test-groups.json", ".github/ci/legs.json", ".github/workflows/ci.yml", "scripts/check.sh"} {
		data, err := os.ReadFile(filepath.Join("../..", name))
		if err != nil {
			t.Fatal(err)
		}
		s.write(filepath.Join(s.client, name), string(data))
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
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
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
	s.leg("require").want(t, 1, "", "its recording failed")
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

// restGroup runs test-group.sh's rest group with go and bun replaced. They log their arguments to the calls file, go lists
// example/other beside the named package, and each exits 1 for a command line that contains FAIL_ON (go list ./... included).
func restGroup(s *scratch, failOn string) result { return restGroupAttempt(s, failOn, "1") }

func restGroupAttempt(s *scratch, failOn, attempt string) result {
	s.t.Helper()
	fake := `echo "$(basename "$0") $*" >>"` + filepath.Join(s.dir, "calls") + `"
if [ -n "$FAIL_ON" ]; then case "$*" in *"$FAIL_ON"*) echo "failing: $*" >&2; exit 1 ;; esac; fi`
	s.program(filepath.Join(s.bin, "go"), fake+`
case "$*" in
"list ./...") echo example/other; echo example/named ;;
list*) echo example/named ;;
esac`)
	s.program(filepath.Join(s.bin, "bun"), fake)
	return s.run([]string{"FAIL_ON=" + failOn, "GITHUB_RUN_ATTEMPT=" + attempt}, "sh", ".github/ci/test-group.sh", "rest")
}

// splitSkips is the go test call rest owes each package that the groups split by prefix.
func splitSkips(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("../../.github/ci/test-groups.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Groups []struct {
			Pkg      string
			Prefixes []string
		}
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	var packages []string
	prefixes := map[string][]string{}
	for _, g := range file.Groups {
		if len(g.Prefixes) == 0 {
			continue
		}
		if _, seen := prefixes[g.Pkg]; !seen {
			packages = append(packages, g.Pkg)
		}
		prefixes[g.Pkg] = append(prefixes[g.Pkg], g.Prefixes...)
	}
	slices.Sort(packages)
	calls := make([]string, len(packages))
	for i, p := range packages {
		calls[i] = "go test " + p + " -skip ^Test(?:" + strings.Join(prefixes[p], "|") + ")"
	}
	return calls
}

func TestRestGroupRunsWhatNoGroupNames(t *testing.T) {
	s := newScratch(t)
	restGroup(s, "").want(t, 0, "", "")
	data, err := os.ReadFile(filepath.Join(s.dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	var ran []string
	for _, call := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if !strings.HasPrefix(call, "go list") {
			ran = append(ran, call)
		}
	}
	want := append([]string{"go test example/other"}, splitSkips(t)...)
	want = append(want, "bun test internal/data/ompext internal/data/piext internal/data/claudeplugin")
	if len(want) != 5 || !slices.Equal(ran, want) {
		t.Errorf("ran\n%s\nwant\n%s", strings.Join(ran, "\n"), strings.Join(want, "\n"))
	}
}

func TestRerunReusesNoTestResult(t *testing.T) {
	s := newScratch(t)
	restGroupAttempt(s, "", "2").want(t, 0, "", "")
	data, err := os.ReadFile(filepath.Join(s.dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.HasPrefix(call, "go test") && !strings.HasPrefix(call, "go test -count=1 ") {
			t.Errorf("a second attempt ran %q, which may print a cached result", call)
		}
	}
}

func TestRestGroupFailsWhenAnyOfItsCommandsFails(t *testing.T) {
	for _, command := range []string{
		"list ./...", "test example/other", "test ./internal/data -skip", "test ./internal/driver -skip",
		"test ./internal/worker -skip", "test internal/data/ompext",
	} {
		t.Run(command, func(t *testing.T) {
			restGroup(newScratch(t), command).want(t, 1, "", "failing: "+command)
		})
	}
}

// staticRest runs check.sh's rest part with every tool it calls replaced; only the CI job lists are real.
func staticRest(s *scratch) result {
	s.t.Helper()
	for _, name := range []string{"go", "luau"} {
		s.program(filepath.Join(s.bin, name), "exit 0")
	}
	return s.run(nil, "bash", "scripts/check.sh", "static", "rest")
}

func TestListsThatDifferFailBothRestJobs(t *testing.T) {
	intact := newScratch(t)
	restGroup(intact, "").want(t, 0, "", "")
	if got := staticRest(intact); !strings.Contains(got.out, "CHECK ci-legs ok") {
		t.Errorf("static rest: %s%s", got.out, got.err)
	}
	for name, drop := range map[string]struct{ file, row string }{
		"group":                {".github/ci/test-groups.json", `{"name": "cmd", "pkg": "./cmd/tern-kata"},`},
		"test leg":             {".github/ci/legs.json", `"test-cmd",`},
		"test matrix row":      {".github/workflows/ci.yml", `- {group: cmd, family: cmd, save: true}`},
		"rest matrix row":      {".github/workflows/ci.yml", `- {group: rest, family: rest, save: true}`},
		"static leg":           {".github/ci/legs.json", `"static-windows",`},
		"static matrix row":    {".github/workflows/ci.yml", `windows, `},
		"check.sh part":        {"scripts/check.sh", `windows|`},
		"check.sh part's body": {"scripts/check.sh", `|| $part == windows`},
	} {
		t.Run(name, func(t *testing.T) {
			s := newScratch(t)
			path := filepath.Join(s.client, drop.file)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), drop.row) {
				t.Fatalf("%s has no %q", drop.file, drop.row)
			}
			s.write(path, strings.Replace(string(data), drop.row, "", 1))
			restGroup(s, "").want(t, 1, "", "differ")
			if got := staticRest(s); !strings.Contains(got.out, "CHECK ci-legs FAIL") {
				t.Errorf("static rest: %s%s", got.out, got.err)
			}
		})
	}
}

func TestPassDoesNotOutliveAChange(t *testing.T) {
	s := newScratch(t)
	s.leg("mark", "test-cmd").want(t, 0, "", "")
	s.leg("hit", "test-cmd").want(t, 0, "hit=true", "")
	for _, file := range []string{"source.go", ".github/workflow.yml"} {
		s.write(filepath.Join(s.client, file), "changed")
		s.git(s.client, "add", ".")
		s.git(s.client, "commit", "--quiet", "-m", file)
		s.leg("hit", "test-cmd").want(t, 0, "hit=false", "")
		s.git(s.client, "reset", "--quiet", "--hard", "HEAD~1")
	}
}

func TestPruneLimitIsThirtyDays(t *testing.T) {
	s := newScratch(t)
	for _, days := range []int{29, 31} {
		date := time.Now().UTC().AddDate(0, 0, -days).Format(time.RFC3339)
		s.git(s.origin, "update-ref", "refs/ci/ok/x/y/"+strconv.Itoa(days), s.pass(date, "pass"))
	}
	s.leg("prune").want(t, 0, "", "")
	if got := s.passes(); !slices.Equal(got, []string{"refs/ci/ok/x/y/29"}) {
		t.Errorf("after prune: %v", got)
	}
}

func TestStalledConnectionDoesNotHangTheJob(t *testing.T) {
	s := newScratch(t)
	// Listens and never accepts: the kernel completes the connection and nothing answers.
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	url := "http://" + listener.Addr().String()
	s.git(s.client, "remote", "set-url", "origin", url+"/origin.git")
	stalled := []string{"GITHUB_SERVER_URL=" + url}
	s.shortTimeouts("*")
	s.run(stalled, "sh", ".github/ci/leg.sh", "hit", "test-cmd").want(t, 0, "hit=false", "")
	s.run(stalled, "sh", ".github/ci/leg.sh", "mark", "test-cmd").want(t, 0, "::warning::Could not record", "")
}

// shortTimeouts cuts the bound of the calls that hang (a shell case pattern) to a second and leaves the others 20, so a slow
// machine cuts off no call that would answer. It returns what the script asked for.
func (s *scratch) shortTimeouts(hanging string) func() []string {
	s.t.Helper()
	real, err := exec.LookPath("timeout")
	if err != nil {
		s.t.Fatal(err)
	}
	log := filepath.Join(s.dir, "bounds")
	s.program(filepath.Join(s.bin, "timeout"), `echo "$1" >>"`+log+`"
shift
case " $* " in `+hanging+`) bound=1 ;; *) bound=20 ;; esac
exec "`+real+`" "$bound" "$@"`)
	return func() []string {
		data, err := os.ReadFile(log)
		if err != nil {
			s.t.Fatal(err)
		}
		return strings.Fields(string(data))
	}
}

func TestCallThatNeverReturnsIsCutOff(t *testing.T) {
	s := newScratch(t)
	s.git(s.origin, "update-ref", "refs/ci/ok/x/y/old", s.pass(old, "old pass"))
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	var bounds func() []string
	hang := func(calls string) {
		bounds = s.shortTimeouts(calls)
		s.program(filepath.Join(s.bin, "git"), `case " $* " in `+calls+`) exec /bin/sleep 100 ;; esac
exec "`+git+`" "$@"`)
	}
	// The scratch helpers call git by the test process's PATH, so only leg.sh runs the hanging one.
	hang(`*" ls-remote "*|*" push "*|*" fetch "*`)
	s.leg("hit", "test-cmd").want(t, 0, "hit=false", "")
	s.leg("all").want(t, 0, "all=false", "")
	s.leg("require").want(t, 1, "", "re-run this job")
	s.leg("mark", "test-cmd").want(t, 0, "::warning::Could not record", "")
	if got := bounds(); !slices.Equal(got, []string{"60", "60", "60", "60", "60", "60"}) {
		t.Errorf("bounds: %v", got)
	}
	// What prune calls up to each hang, and how it ends: each call is cut off, not left to the test's own limit.
	for _, hung := range []struct {
		call  string
		code  int
		asked []string
	}{
		{`*" fetch "*`, 124, []string{"60", "300"}},
		{`*" push "*`, 1, []string{"60", "300", "300", "60"}},
	} {
		hang(hung.call)
		if err := os.Remove(filepath.Join(s.dir, "bounds")); err != nil {
			t.Fatal(err)
		}
		s.leg("prune").want(t, hung.code, "", "")
		if got := bounds(); !slices.Equal(got, hung.asked) {
			t.Errorf("bounds with %s hanging: %v, want %v", hung.call, got, hung.asked)
		}
	}
}
