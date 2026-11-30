package worker

import (
	"cmp"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestPromptEnv(t *testing.T) {
	cases := []struct {
		name            string
		environ         []string
		caseInsensitive bool
		secrets         map[string]string
		hidden          map[string]bool
		want            []string
	}{
		{
			name:    "routing and credential names pass through",
			environ: []string{"PATH=/bin", "KATA_HOME=/k", "KATA_SERVER=http://s", "KATA_DAEMON=d", "KATA_AUTH_TOKEN=t", "KATA_AUTH_TOKEN_FILE=/f", "KATA_TRUST_PRIVATE_NETWORK=1", "KATA_ALLOW_INSECURE=1"},
			want:    []string{"PATH=/bin", "KATA_HOME=/k", "KATA_SERVER=http://s", "KATA_DAEMON=d", "KATA_AUTH_TOKEN=t", "KATA_AUTH_TOKEN_FILE=/f", "KATA_TRUST_PRIVATE_NETWORK=1", "KATA_ALLOW_INSECURE=1", "KATA_AUTHOR=ann"},
		},
		{
			name:    "plugin-steering names are dropped",
			environ: []string{"KATA_REF=abcd", "KATA_TEAMMATE=x", "KATA_INBOX_USER=u", "KATA_DEFAULT_PROJECT=p", "KATA_SESSION_ID=s", "KATA_OMP_FOO=1", "KATA_PI_FOO=1", "HOME=/h"},
			want:    []string{"HOME=/h", "KATA_AUTHOR=ann"},
		},
		{
			name:    "an unknown KATA_ name and TERN_KATA_ internals are dropped",
			environ: []string{"KATA_SOMETHING_NEW=1", "TERN_KATA_SUPERVISOR=tern", "KEEP=1"},
			want:    []string{"KEEP=1", "KATA_AUTHOR=ann"},
		},
		{
			name:    "an inherited KATA_AUTHOR is replaced by the actor's",
			environ: []string{"KATA_AUTHOR=other", "KEEP=1"},
			want:    []string{"KEEP=1", "KATA_AUTHOR=ann"},
		},
		{
			name:    "secrets are present",
			environ: []string{"KEEP=1"},
			secrets: map[string]string{"API_KEY": "v"},
			want:    []string{"KEEP=1", "KATA_AUTHOR=ann", "API_KEY=v"},
		},
		{
			name:    "a variable a secret source reads is dropped, and the job's own secret is added back",
			environ: []string{"KEEP=1", "GITHUB_TOKEN=gh", "OTHER=2"},
			secrets: map[string]string{"GITHUB_TOKEN": "gh"},
			hidden:  map[string]bool{"GITHUB_TOKEN": true},
			want:    []string{"KEEP=1", "OTHER=2", "KATA_AUTHOR=ann", "GITHUB_TOKEN=gh"},
		},
		{
			name:            "Windows compares a source's variable case-insensitively",
			environ:         []string{"Github_Token=gh", "Path=C:\\bin"},
			hidden:          map[string]bool{"GITHUB_TOKEN": true},
			caseInsensitive: true,
			want:            []string{"Path=C:\\bin", "KATA_AUTHOR=ann"},
		},
		{
			name:    "names are case-sensitive off Windows",
			environ: []string{"kata_ref=abcd", "Kata_Home=/k"},
			want:    []string{"kata_ref=abcd", "Kata_Home=/k", "KATA_AUTHOR=ann"},
		},
		{
			name:            "Windows names compare case-insensitively",
			environ:         []string{"Kata_Ref=abcd", "kata_author=other", "Tern_Kata_Run=1", "Kata_Home=C:\\k", "kata_auth_token=t", "Path=C:\\bin", "kata_new=1"},
			caseInsensitive: true,
			want:            []string{"Kata_Home=C:\\k", "kata_auth_token=t", "Path=C:\\bin", "KATA_AUTHOR=ann"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := promptEnv(c.environ, "ann", c.secrets, c.hidden, c.caseInsensitive)
			if !slices.Equal(got, c.want) {
				t.Errorf("promptEnv = %q, want %q", got, c.want)
			}
		})
	}
}

func TestChildEnvDropsInheritedIssueBinding(t *testing.T) {
	t.Setenv("KATA_REF", "abcd")
	t.Setenv("KATA_HOME", "/k")
	for _, kv := range childEnv(t.Context(), "claude", "ann", nil, nil) {
		if strings.HasPrefix(kv, "KATA_REF=") {
			t.Fatalf("childEnv kept %q", kv)
		}
	}
	if !slices.Contains(childEnv(t.Context(), "claude", "ann", nil, nil), "KATA_HOME=/k") {
		t.Error("childEnv dropped KATA_HOME")
	}
}

func TestChildEnvReplacesAnInheritedCloseTranscriptVariableAndHonoursTheEnvironmentSwitch(t *testing.T) {
	for _, c := range []struct {
		name, switchEnv, kata, marker string
		program                       string   // "omp" when empty
		want                          []string // the close-transcript entries the step's environment holds
	}{
		{name: "no file, kata that reads auto", kata: "v0.24.0", want: []string{"KATA_CLOSE_TRANSCRIPT_ENABLED=auto", "TERN_KATA_CLOSE_TRANSCRIPT=auto"}},
		{name: "no file, older kata", kata: "v0.23.0", want: []string{"TERN_KATA_CLOSE_TRANSCRIPT=on"}},
		{name: "another agent gets neither", program: "claude", kata: "v0.24.0"},
		{name: "a marked switch from an omp parent is dropped for another agent", program: "claude", kata: "v0.24.0", switchEnv: "auto", marker: "auto"},
		{name: "a marked switch from an omp parent is decided afresh for omp", kata: "v0.23.0", switchEnv: "true", marker: "on", want: []string{"TERN_KATA_CLOSE_TRANSCRIPT=on"}},
		{name: "switch in the environment", kata: "v0.24.0", switchEnv: "true", want: []string{"KATA_CLOSE_TRANSCRIPT_ENABLED=true"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("KATA_HOME", t.TempDir())
			t.Setenv("TERN_KATA_CLOSE_TRANSCRIPT", cmp.Or(c.marker, "inherited"))
			t.Setenv("KATA_CLOSE_TRANSCRIPT_ENABLED", c.switchEnv)
			if c.switchEnv == "" {
				os.Unsetenv("KATA_CLOSE_TRANSCRIPT_ENABLED") // a session that sets the switch must not decide the no-file case
			}
			var got []string
			for _, kv := range childEnvWithKataVersion(cmp.Or(c.program, "omp"), "ann", nil, nil, func() string { return c.kata }) {
				if strings.HasPrefix(kv, "TERN_KATA_CLOSE_TRANSCRIPT=") || strings.HasPrefix(kv, "KATA_CLOSE_TRANSCRIPT_ENABLED=") {
					got = append(got, kv)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("close-transcript entries %q, want %q", got, c.want)
			}
		})
	}
}

func TestCommandEnvDropsReservedNamesByTheirCase(t *testing.T) {
	environ := []string{"PATH=/bin", "kata_auth_token=x", "Tern_Kata_Run=old", "KATA_HOME=/k"}
	j := &Journal{RunUID: "r1", ProjectName: "demo"}
	secrets := map[string]string{"TOKEN": "s"}

	got := commandEnv(environ, j, "/run", secrets, nil, true)
	want := []string{"PATH=/bin", "TOKEN=s", "TERN_KATA_RUN=r1", "TERN_KATA_RUN_DIR=/run", "KATA_PROJECT=demo"}
	if !slices.Equal(got, want) {
		t.Fatalf("case-insensitive: got %q, want %q", got, want)
	}

	got = commandEnv(environ, j, "/run", secrets, nil, false)
	want = []string{"PATH=/bin", "kata_auth_token=x", "Tern_Kata_Run=old", "TOKEN=s", "TERN_KATA_RUN=r1", "TERN_KATA_RUN_DIR=/run", "KATA_PROJECT=demo"}
	if !slices.Equal(got, want) {
		t.Fatalf("case-sensitive: got %q, want %q", got, want)
	}
}
