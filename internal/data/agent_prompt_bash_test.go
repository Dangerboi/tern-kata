package data

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

// codeSpans are the contents of the Markdown code spans of text: a span opens at a run of backticks and closes at the next run of the
// same length, and one space is stripped from each end of a content that has a space at both.
func codeSpans(text string) []string {
	var spans []string
	for i := 0; i < len(text); {
		if text[i] != '`' {
			i++
			continue
		}
		n := 0
		for i+n < len(text) && text[i+n] == '`' {
			n++
		}
		start, closed := i+n, -1
		for j := start; j < len(text); {
			if text[j] != '`' {
				j++
				continue
			}
			m := 0
			for j+m < len(text) && text[j+m] == '`' {
				m++
			}
			if m == n {
				closed = j
				break
			}
			j += m
		}
		if closed < 0 {
			i = start
			continue
		}
		content := text[start:closed]
		if len(content) > 2 && content[0] == ' ' && content[len(content)-1] == ' ' && strings.Trim(content, " ") != "" {
			content = content[1 : len(content)-1]
		}
		spans = append(spans, content)
		i = closed + n
	}
	return spans
}

func TestAPathWithABacktickStaysInsideItsCodeSpanAndTheQuotedCommandRunsInBash(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not on the PATH")
	}
	for _, backend := range []worktree.Kind{worktree.BackendGit, worktree.BackendOvnfs} {
		t.Run(string(backend), func(t *testing.T) {
			wt := &worktree.Result{Backend: backend, Name: "demo-omp-ab12", Path: "/work/my demo-worktrees/omp `ab12`", Branch: "omp/ab`12-fix", Upstream: "ma`in",
				Checkout: "/work/my demo/it's $HOME `x`", OvnfsName: "demo-main", OvnfsFolder: "/home/dana/my `demo`"}
			spans := codeSpans(AgentPrompt("demo#ab12", "Fix", "dana", nil, model.TeamRole{}, wt, EarlierContract))
			for _, want := range []string{wt.Path, wt.Branch, wt.Upstream, wt.Checkout, wt.OvnfsFolder, "ovnfs land " + wt.OvnfsName} {
				if !containsString(spans, want) {
					t.Errorf("no code span holds %q exactly; spans %q", want, spans)
				}
			}
			// Each command runs with git and ovnfs replaced by functions that print their arguments, one per line of NUL-ended words.
			const stubs = `git() { printf '%s\0' git "$@"; }; ovnfs() { printf '%s\0' ovnfs "$@"; }; `
			want := map[string][]string{
				"git rebase ":     {"git", "rebase", wt.Upstream},
				"git -C ":         nil,
				"git fetch ":      {"git", "fetch", wt.Checkout, wt.Upstream, "git", "rebase", "FETCH_HEAD"},
				"ovnfs land demo": {"ovnfs", "land", wt.Name},
			}
			ran := 0
			for _, span := range spans {
				var prefix string
				for p := range want {
					if strings.HasPrefix(span, p) {
						prefix = p
					}
				}
				if prefix == "" {
					continue
				}
				out, err := exec.Command(bash, "-c", stubs+span).Output()
				if err != nil {
					t.Fatalf("%q: %v", span, err)
				}
				got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
				exp := want[prefix]
				if span == "ovnfs land "+wt.OvnfsName {
					exp = []string{"ovnfs", "land", wt.OvnfsName}
				}
				if prefix == "git -C " {
					exp = []string{"git", "-C", wt.Checkout}
					switch {
					case strings.HasSuffix(span, "branch --show-current"):
						exp = append(exp, "branch", "--show-current")
					case strings.Contains(span, " merge --ff-only "):
						exp = append(exp, "merge", "--ff-only", wt.Branch)
					case strings.HasSuffix(span, "rev-parse HEAD"):
						exp = append(exp, "rev-parse", "HEAD")
					default:
						t.Fatalf("an unexpected command %q", span)
					}
				}
				if strings.Join(got, "\x00") != strings.Join(exp, "\x00") {
					t.Errorf("%s ran as %q, want %q", span, got, exp)
				}
				ran++
			}
			if ran < 4 {
				t.Errorf("only %d commands found in the prompt; spans %q", ran, spans)
			}
		})
	}
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
