//go:build !windows

package worker

import (
	"strings"
	"testing"
)

func TestHCProfilesAreStrictlyDecoded(t *testing.T) {
	const base = "executor = \"laptop\"\n[profiles.default]\n[profiles.codex]\n"
	cases := []struct {
		name, body, want string
	}{
		{"an unknown kind", base + "kind = \"tmux\"\nargv = [\"codex\"]\n", "is not \"omp\" or \"hc\""},
		{"an hc profile without argv", base + "kind = \"hc\"\n", "needs argv"},
		{"an hc profile with an empty argv[0]", base + "kind = \"hc\"\nargv = [\"\"]\n", "needs argv"},
		{"an hc profile with a relative argv[0] path", base + "kind = \"hc\"\nargv = [\"bin/codex\"]\n", "absolute or a name on PATH"},
		{"an hc profile with an omp command", base + "kind = \"hc\"\nargv = [\"codex\"]\ncommand = \"omp\"\n", "belong to omp profiles"},
		{"an hc profile with thinking", base + "kind = \"hc\"\nargv = [\"codex\"]\nthinking = \"high\"\n", "belong to omp profiles"},
		{"an hc profile with args", base + "kind = \"hc\"\nargv = [\"codex\"]\nargs = [\"-x\"]\n", "belong to omp profiles"},
		{"an hc profile with extensions", base + "kind = \"hc\"\nargv = [\"codex\"]\nextensions = \"none\"\n", "belong to omp profiles"},
		{"a model without a model_flag", base + "kind = \"hc\"\nargv = [\"codex\"]\nmodel = \"gpt\"\n", "model needs model_flag"},
		{"a model_flag without a model", base + "kind = \"hc\"\nargv = [\"codex\"]\nmodel_flag = \"--model\"\n", "model_flag needs model"},
		{"an omp profile with argv", base + "argv = [\"codex\"]\n", "belong to kind = \"hc\""},
		{"an omp profile with model_flag", base + "model_flag = \"--model\"\n", "belong to kind = \"hc\""},
		{"a bad hc session", base + "kind = \"hc\"\nargv = [\"codex\"]\n[hc]\nsession = \"a b\"\n", "session is 1 to 64"},
		{"a relative hc bin", base + "kind = \"hc\"\nargv = [\"codex\"]\n[hc]\nbin = \"tools/hc\"\n", "absolute or a name on PATH"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := load(t, c.body); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want one saying %q", err, c.want)
			}
		})
	}
}

func TestAnHCProfileAndTheHCTableLoad(t *testing.T) {
	cfg, err := load(t, "executor = \"laptop\"\n[hc]\nsession = \"work\"\nbin = \"/opt/hc\"\n[profiles.default]\n[profiles.codex]\nkind = \"hc\"\nargv = [\"codex\", \"--no-daemon\"]\nmodel = \"gpt\"\nmodel_flag = \"--model\"\n")
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Profiles["codex"]
	if !p.isHC() || len(p.Argv) != 2 || p.Model != "gpt" || p.ModelFlag != "--model" {
		t.Fatalf("profile %+v", p)
	}
	if cfg.HC.session() != "work" || cfg.HC.bin() != "/opt/hc" || !cfg.usesHC() {
		t.Fatalf("hc table %+v", cfg.HC)
	}
	if cfg.Profiles["default"].isHC() {
		t.Fatal("a profile with no kind is an omp profile")
	}
	var empty HCConfig
	if empty.session() != "default" || empty.bin() != "hc" {
		t.Fatalf("defaults %q %q", empty.session(), empty.bin())
	}
}
