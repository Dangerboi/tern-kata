package worktree

import (
	"strings"
	"testing"
)

func TestTheCheckoutNameIsTheProjectAndBranchInOvnfsNameRuleCutTo64(t *testing.T) {
	long := strings.Repeat("x", 80)
	for name, c := range map[string]struct{ project, branch, want string }{
		"slashes become hyphens":     {"demo", "omp/ab12-fix-it", "demo-omp-ab12-fix-it"},
		"lowercased":                 {"Demo", "Omp/AB12-Fix", "demo-omp-ab12-fix"},
		"outside the rule becomes -": {"my proj", "dana/ab12-é#1", "my-proj-dana-ab12---1"},
		"dots and underscores stay":  {"a.b_c", "x/y", "a.b_c-x-y"},
		"cut to 64 characters":       {"demo", long, "demo-" + long[:59]},
		"a multi-byte rune is one -": {"demo", "ü", "demo--"},
	} {
		if got := CheckoutName(c.project, c.branch); got != c.want || len(got) > 64 {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
