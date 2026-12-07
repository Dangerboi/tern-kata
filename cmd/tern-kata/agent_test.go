package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const (
	agentHelperEnv = "TERN_KATA_AGENT_HELPER"
	agentBlockEnv  = "TERN_KATA_AGENT_BLOCK_ENV"
)

// TestAgentHelper is the child process of runAgent: it runs tern-kata's main with the arguments after the -- of its own.
func TestAgentHelper(t *testing.T) {
	if os.Getenv(agentHelperEnv) == "" {
		t.Skip("child of the agent tests")
	}
	// The test binary's init resets some kata variables, so the block's own environment is applied here, last.
	for _, kv := range strings.Split(os.Getenv(agentBlockEnv), "\n") {
		if name, value, ok := strings.Cut(kv, "="); ok {
			t.Setenv(name, value)
		}
	}
	os.Args = append([]string{"tern-kata"}, os.Args[slices.Index(os.Args, "--")+1:]...)
	main()
}

// runAgent runs `tern-kata <args>` in a child process and returns its output, exit status and stderr.
func runAgent(t *testing.T, env []string, args ...string) (stdout string, status int, stderr string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestAgentHelper$", "--"}, args...)...)
	cmd.Env = append(os.Environ(), append([]string{agentHelperEnv + "=1"}, env...)...)
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		status = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), status, errOut.String()
}

func shArgs(script string, args ...string) []string {
	return append([]string{"agent", "--as", "claude", "--", "sh", "-c", script, "sh"}, args...)
}

func TestAgentSetsTheActorAndPassesArgumentsThrough(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	out, status, _ := runAgent(t, []string{"KATA_AUTHOR=someone-else"}, shArgs(`printf '%s|' "$KATA_AUTHOR" "$@"`, "-x", "--as", "a b", "--", "")...)
	if status != 0 || out != "claude|-x|--as|a b|--||" {
		t.Errorf("status %d, output %q", status, out)
	}
}

func TestAgentPassesTheExitStatusThrough(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	if _, status, _ := runAgent(t, nil, shArgs("exit 7")...); status != 7 {
		t.Errorf("status %d, want 7", status)
	}
}

func TestAgentFailsOnACommandItCannotFind(t *testing.T) {
	_, status, stderr := runAgent(t, nil, "agent", "--as", "claude", "--", "tern-kata-no-such-command")
	if status != 1 || !strings.Contains(stderr, "tern-kata-no-such-command") {
		t.Errorf("unfindable command: status %d, stderr %q", status, stderr)
	}
}

func TestPlanAgent(t *testing.T) {
	for name, tc := range map[string]struct {
		args    []string
		wantErr string
		actor   string
		command []string
	}{
		"ok":                     {[]string{"agent", "--as", "bot", "--", "omp", "--model", "x"}, "", "bot", []string{"omp", "--model", "x"}},
		"ok with ref":            {[]string{"agent", "--as", "bot", "--ref", "demo#ab12", "--", "omp"}, "", "bot", []string{"omp"}},
		"ok with equals":         {[]string{"agent", "--as=bot", "--ref=demo#ab12", "--", "omp"}, "", "bot", []string{"omp"}},
		"missing ref value":      {[]string{"agent", "--as", "bot", "--ref", "--", "omp"}, "--ref requires", "", nil},
		"empty ref":              {[]string{"agent", "--as", "bot", "--ref=", "--", "omp"}, "--ref must be non-empty", "", nil},
		"ok with equals as":      {[]string{"agent", "--as=bot", "--", "omp"}, "", "bot", []string{"omp"}},
		"command takes --as":     {[]string{"agent", "--as", "bot", "--", "omp", "--as", "other"}, "", "bot", []string{"omp", "--as", "other"}},
		"without --as":           {[]string{"agent", "--ref", "demo#ab12", "--", "omp"}, "", "", []string{"omp"}},
		"empty actor":            {[]string{"agent", "--as=", "--", "omp"}, "non-empty", "", nil},
		"missing actor":          {[]string{"agent", "--as", "--", "omp"}, "--as requires an actor", "", nil},
		"missing --":             {[]string{"agent", "--as", "bot", "omp"}, "must follow --", "", nil},
		"missing command":        {[]string{"agent", "--as", "bot", "--"}, "no command", "", nil},
		"stray operand":          {[]string{"agent", "--as", "bot", "omp", "--", "omp"}, "unexpected argument omp", "", nil},
		"unknown flag":           {[]string{"agent", "--as", "bot", "--json", "--", "omp"}, "unknown flag --json", "", nil},
		"socket without daemon":  {[]string{"agent", "--socket", "unix:///tmp/x.sock", "--", "omp"}, "--socket needs --daemon", "", nil},
		"empty address prefix":   {[]string{"agent", "--address-prefix=", "--", "omp"}, "--address-prefix must be non-empty", "", nil},
		"missing address prefix": {[]string{"agent", "--address-prefix", "--", "omp"}, "--address-prefix requires", "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			plan, err := PlanLaunch(tc.args, func(string) (string, bool) { return "", false }, "v")
			if tc.wantErr != "" {
				var usage usageError
				if !errors.As(err, &usage) || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want usage error containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if plan.Subcommand != "agent" || plan.Actor != tc.actor || !slices.Equal(plan.Operands, tc.command) {
				t.Errorf("plan = %+v", plan)
			}
		})
	}
}

func TestAgentEnvironmentHasTheIssueRefAndNoInbox(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	args := []string{"agent", "--as", "claude", "--ref", "demo#ab12", "--", "sh", "-c", `printf '%s|%s|%s|%s' "$KATA_REF" "${KATA_INBOX_USER-unset}" "$KATA_AUTHOR" "$KATA_SESSION_ID"`}
	out, status, _ := runAgent(t, []string{"KATA_REF=other#zz99", "KATA_INBOX_USER=person", "KATA_SESSION_ID=s1"}, args...)
	if status != 0 || out != "demo#ab12|unset|claude|s1" {
		t.Errorf("status %d, output %q", status, out)
	}
	out, _, _ = runAgent(t, []string{"KATA_REF=other#zz99"}, shArgs(`printf '%s' "${KATA_REF-unset}"`)...)
	if out != "unset" {
		t.Errorf("without --ref KATA_REF = %q, want unset", out)
	}
}

func TestAgentWithoutAnActorLeavesTheAuthorAsInherited(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	args := []string{"agent", "--ref", "demo#ab12", "--", "sh", "-c", `printf '%s|%s|%s' "$KATA_REF" "${KATA_INBOX_USER-unset}" "$KATA_AUTHOR"`}
	out, status, _ := runAgent(t, []string{"KATA_AUTHOR=person", "KATA_INBOX_USER=person"}, args...)
	if status != 0 || out != "demo#ab12|unset|person" {
		t.Errorf("status %d, output %q", status, out)
	}
}

func TestAnAgentInABlockGetsItsAgentAddressAndKataOmpLeavesLiveDeliveryToTheExtension(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	script := `printf '%s|%s' "${KATA_INBOX_USER-unset}" "${KATA_OMP_LIVE_INBOX-unset}"`
	inherited := []string{"KATA_INBOX_USER=person", "KATA_OMP_LIVE_INBOX=1"}
	for name, tc := range map[string]struct {
		block string
		flags []string
		want  string
	}{
		"in a block": {"18494129176579", []string{"--address-prefix", "dangerboi/omp"}, "dangerboi/omp-18494129176579|0"},
		"with no block the address stays dropped":               {"", []string{"--address-prefix=dangerboi/omp"}, "unset|0"},
		"without --address-prefix nothing changes but the drop": {"18494129176579", nil, "unset|1"},
	} {
		t.Run(name, func(t *testing.T) {
			args := append(append([]string{"agent", "--as", "claude"}, tc.flags...), "--ref", "demo#ab12", "--", "sh", "-c", script)
			out, status, stderr := runAgent(t, append(slices.Clone(inherited), "TERN_PANE="+tc.block), args...)
			if status != 0 || out != tc.want {
				t.Errorf("status %d, output %q, stderr %q; want %q", status, out, stderr, tc.want)
			}
		})
	}
}

func TestAgentForwardCommentsSetsTheExtensionsVariable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	script := `printf '%s' "${TERN_KATA_FORWARD_COMMENTS-unset}"`
	for name, tc := range map[string]struct {
		flags []string
		want  string
	}{
		"on":                           {[]string{"--address-prefix", "dangerboi/omp", "--forward-comments"}, "1"},
		"off drops an inherited value": {[]string{"--address-prefix", "dangerboi/omp"}, "unset"},
	} {
		t.Run(name, func(t *testing.T) {
			args := append(append([]string{"agent", "--as", "claude"}, tc.flags...), "--ref", "demo#ab12", "--", "sh", "-c", script)
			out, status, stderr := runAgent(t, []string{"TERN_KATA_FORWARD_COMMENTS=1", "TERN_PANE=18494129176579"}, args...)
			if status != 0 || out != tc.want {
				t.Errorf("status %d, output %q, stderr %q; want %q", status, out, stderr, tc.want)
			}
		})
	}
	if plan, err := PlanLaunch([]string{"agent", "--forward-comments=1", "--", "omp"}, func(string) (string, bool) { return "", false }, "v"); err == nil {
		t.Errorf("--forward-comments=1 was accepted: %+v", plan)
	}
}

func TestAgentHelpAfterTheCommandIsTheCommands(t *testing.T) {
	plan, err := PlanLaunch([]string{"agent", "--as", "bot", "--", "omp", "--help"}, func(string) (string, bool) { return "", false }, "v")
	if err != nil || plan.Help || !slices.Equal(plan.Operands, []string{"omp", "--help"}) {
		t.Errorf("plan = %+v, err = %v", plan, err)
	}
}

// agentEnvOutput runs the real wrapper with route flags around a command that prints the kata variables the agent would see.
func agentEnvOutput(t *testing.T, env []string, flags ...string) (string, int, string) {
	t.Helper()
	args := append(append([]string{"agent", "--as", "claude"}, flags...), "--ref", "demo#ab12", "--", "sh", "-c",
		`printf 'HOME=%s SERVER=%s TOKEN=%s FILE=%s INSECURE=%s TRUST=%s DB=%s DSN=%s SCHEMA=%s REF=%s' "${KATA_HOME-unset}" "${KATA_SERVER-unset}" "${KATA_AUTH_TOKEN-unset}" "${KATA_AUTH_TOKEN_FILE-unset}" "${KATA_ALLOW_INSECURE-unset}" "${KATA_TRUST_PRIVATE_NETWORK-unset}" "${KATA_DB-unset}" "${KATA_DSN-unset}" "${KATA_POSTGRES_SCHEMA-unset}" "$KATA_REF"`)
	return runAgent(t, env, args...)
}

func TestAgentWrapperRoutesKataToThePanesDaemon(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	home := t.TempDir()
	if err := os.WriteFile(home+"/config.toml", []byte("[[daemon]]\nname = \"work\"\nurl = \"https://kata.example\"\ntoken_env = \"WORK_TOKEN\"\nallow_insecure = true\n[[daemon]]\nname = \"bare\"\nurl = \"https://bare.example\"\n[[daemon]]\nname = \"mine\"\nlocal = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dsnFile := home + "/pane-dsn"
	paneToken := home + "/pane-token"
	// The block's own environment, as Tern's daemon gave it: the default remote, its token (also as a file) and a plaintext opt-in.
	block := []string{agentBlockEnv + "=KATA_HOME=/default\nKATA_SERVER=https://default.example\nKATA_AUTH_TOKEN=default-token\nKATA_AUTH_TOKEN_FILE=/default/token\nKATA_ALLOW_INSECURE=1\nKATA_TRUST_PRIVATE_NETWORK=1\nKATA_DB=/block/main.db\nKATA_DSN=postgres://block@h/db\nKATA_POSTGRES_SCHEMA=block_schema", "WORK_TOKEN=block-work-token"}
	want := func(home, server, token, file, insecure, trust string) string {
		return "HOME=" + home + " SERVER=" + server + " TOKEN=" + token + " FILE=" + file + " INSECURE=" + insecure + " TRUST=" + trust + " DB=unset DSN=unset SCHEMA=unset REF=demo#ab12"
	}
	// wantStorage is want for a route that keeps the Pane's home and so carries the Pane's own storage settings.
	wantStorage := func(home, db, dsn, schema string) string {
		return "HOME=" + home + " SERVER=unset TOKEN=unset FILE=unset INSECURE=unset TRUST=unset DB=" + db + " DSN=" + dsn + " SCHEMA=" + schema + " REF=demo#ab12"
	}
	for name, tc := range map[string]struct {
		flags []string
		want  string
	}{
		"no route leaves the block as it is":           {nil, "HOME=/default SERVER=https://default.example TOKEN=default-token FILE=/default/token INSECURE=1 TRUST=1 DB=/block/main.db DSN=postgres://block@h/db SCHEMA=block_schema REF=demo#ab12"},
		"the Pane's own storage replaces the block's":  {[]string{"--home", home, "--db", "/pane/p.db", "--schema", "pane_s", "--dsn-file", dsnFile}, wantStorage(home, "/pane/p.db", "postgres://pane:pw@h/db", "pane_s")},
		"by KATA_HOME alone":                           {[]string{"--home", home}, want(home, "unset", "unset", "unset", "unset", "unset")},
		"by KATA_SERVER without a token":               {[]string{"--home", home, "--server", "https://pane.example"}, want(home, "https://pane.example", "unset", "unset", "unset", "unset")},
		"by KATA_SERVER with the Pane's token":         {[]string{"--home", home, "--server", "https://pane.example", "--token-file", paneToken, "--allow-insecure"}, want(home, "https://pane.example", "pane-token", "unset", "1", "unset")},
		"by KATA_SERVER on a private network":          {[]string{"--home", home, "--server", "http://100.64.0.5:7777", "--token-file", paneToken, "--trust-private-network"}, want(home, "http://100.64.0.5:7777", "pane-token", "unset", "unset", "1")},
		"the Pane's own KATA_AUTH_TOKEN_FILE":          {[]string{"--home", home, "--server", "https://pane.example", "--auth-file", "/pane/token"}, want(home, "https://pane.example", "unset", "/pane/token", "unset", "unset")},
		"a remote entry, the Pane's token":             {[]string{"--home", home, "--daemon", "work", "--token-file", paneToken}, want(home, "https://kata.example", "pane-token", "unset", "1", "unset")},
		"a remote entry without a token":               {[]string{"--home", home, "--daemon", "bare"}, want(home, "https://bare.example", "unset", "unset", "unset", "unset")},
		"the local default":                            {[]string{"--home", home, "--daemon", "mine"}, want(home, "unset", "unset", "unset", "unset", "unset")},
		"a plain local entry keeps the Pane's storage": {[]string{"--home", home, "--daemon", "mine", "--db", "/pane/p.db"}, wantStorage(home, "/pane/p.db", "unset", "unset")},
		"the local default, the Pane's token":          {[]string{"--home", home, "--daemon", "mine", "--token-file", paneToken}, want(home, "unset", "pane-token", "unset", "unset", "unset")},
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(paneToken, []byte("pane-token\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dsnFile, []byte("postgres://pane:pw@h/db\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			out, status, stderr := agentEnvOutput(t, block, tc.flags...)
			if status != 0 || out != tc.want {
				t.Errorf("status %d, output %q, stderr %q; want %q", status, out, stderr, tc.want)
			}
		})
	}
	t.Run("the Pane-written token file stays for a reopen, the Pane's own is untouched", func(t *testing.T) {
		written, own := home+"/written-token", home+"/own-token"
		for _, f := range []string{written, own} {
			if err := os.WriteFile(f, []byte("tok\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if _, status, stderr := agentEnvOutput(t, block, "--server", "https://pane.example", "--token-file", written, "--auth-file", own); status != 0 {
			t.Fatalf("status %d, stderr %q", status, stderr)
		}
		if _, err := os.Stat(written); err != nil {
			t.Errorf("the token file a reopened chat reads again was removed: %v", err)
		}
		if _, err := os.Stat(own); err != nil {
			t.Errorf("the Pane's own token file was removed: %v", err)
		}
	})
	t.Run("a token file kata would refuse stops the start", func(t *testing.T) {
		_, status, stderr := agentEnvOutput(t, block, "--server", "https://pane.example", "--token-file", "relative")
		if status == 0 || !strings.Contains(stderr, "absolute") {
			t.Errorf("status %d, stderr %q", status, stderr)
		}
	})
}

func TestPlanAgentRouteFlagsRefuseBadCombinations(t *testing.T) {
	lookup := func(string) (string, bool) { return "", false }
	for _, args := range [][]string{
		{"agent", "--daemon", "work", "--server", "https://s", "--", "omp"},
		{"agent", "--daemon", "--", "omp"},
		{"agent", "--home=", "--", "omp"},
		{"agent", "--server", "https://s", "--allow-insecure=false", "--", "omp"},
		{"agent", "--server", "https://s", "--trust-private-network=0", "--", "omp"},
	} {
		if _, err := PlanLaunch(args, lookup, "v"); err == nil {
			t.Errorf("%q was accepted", args)
		}
	}
}

func TestAgentWrapperSetsTheCredentialVariablesUnderTheirOwnNamesAndKeepsTheFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	dir := t.TempDir()
	envFile := dir + "/creds"
	if err := os.WriteFile(envFile, []byte("WORK_TOKEN=work-value\nPANE_AUTH=auth-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, status, stderr := runAgent(t, []string{"KATA_AUTH_TOKEN=block-token"}, "agent", "--home", dir, "--env-file", envFile, "--", "sh", "-c",
		`printf '%s|%s|%s' "$WORK_TOKEN" "$PANE_AUTH" "${KATA_AUTH_TOKEN-unset}"`)
	if status != 0 || out != "work-value|auth-value|unset" {
		t.Errorf("status %d, output %q, stderr %q", status, out, stderr)
	}
	if _, err := os.Stat(envFile); err != nil {
		t.Errorf("the env file a reopened chat reads again was removed: %v", err)
	}
}

func TestPlanAgentRefusesMessageFromWithoutAValue(t *testing.T) {
	if _, err := PlanLaunch([]string{"agent", "--message-from", "--", "omp"}, func(string) (string, bool) { return "", false }, "v"); err == nil {
		t.Error("--message-from without a value was accepted")
	}
}

// fakeInstance is a kata daemon that answers ping and an /api/v1/instance reporting auth kind kind.
func fakeInstance(t *testing.T, kind string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/ping":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "service": "kata", "version": "0.22.0"})
		case "/api/v1/instance":
			_ = json.NewEncoder(w).Encode(map[string]any{"instance_uid": "u", "version": "0.22.0", "auth": map[string]any{"kind": kind}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestAgentWrapperSetsMessageFromAndVerifiedSendersFromTheDaemonOnItsRoute(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	script := `printf '%s|%s' "${TERN_KATA_MESSAGE_FROM-unset}" "${TERN_KATA_VERIFIED_SENDERS-unset}"`
	closed := fakeInstance(t, "db_token")
	closed.Close()
	for _, tc := range []struct {
		name   string
		server string
		flags  []string
		want   string
	}{
		{"a db token daemon", fakeInstance(t, "db_token").URL, []string{"--address-prefix", "dana/omp", "--message-from", "dana-laptop", "--message-from", "eve"}, "dana-laptop,eve|1"},
		{"the bootstrap token", fakeInstance(t, "bootstrap").URL, []string{"--address-prefix", "dana/omp", "--message-from", "eve"}, "eve|1"},
		{"a trusted proxy", fakeInstance(t, "trusted_proxy").URL, []string{"--address-prefix", "dana/omp", "--message-from", "eve"}, "eve|1"},
		{"a daemon that takes the writer's word", fakeInstance(t, "none").URL, []string{"--address-prefix", "dana/omp", "--message-from", "eve"}, "eve|unset"},
		{"a daemon that cannot be reached", closed.URL, []string{"--address-prefix", "dana/omp", "--message-from", "eve"}, "eve|unset"},
		{"no --message-from leaves the daemon unasked", fakeInstance(t, "db_token").URL, []string{"--address-prefix", "dana/omp"}, "unset|unset"},
		{"no address prefix drops inherited ones", fakeInstance(t, "db_token").URL, nil, "unset|unset"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			block := agentBlockEnv + "=KATA_SERVER=" + tc.server + "\nKATA_ALLOW_INSECURE=1\nKATA_HOME=" + t.TempDir() + "\nTERN_KATA_MESSAGE_FROM=mallory\nTERN_KATA_VERIFIED_SENDERS=1"
			args := append(append([]string{"agent", "--as", "claude"}, tc.flags...), "--ref", "demo#ab12", "--", "sh", "-c", script)
			out, status, stderr := runAgent(t, []string{block, "TERN_PANE=18494129176579"}, args...)
			if status != 0 || out != tc.want {
				t.Errorf("status %d, output %q, stderr %q; want %q", status, out, stderr, tc.want)
			}
		})
	}
}

func TestAgentWrapperDoesNotAskTheDaemonItsAuthKindWithoutMessageFrom(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	asked := make(chan string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.URL.Path
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	block := agentBlockEnv + "=KATA_SERVER=" + server.URL + "\nKATA_ALLOW_INSECURE=1\nKATA_HOME=" + t.TempDir()
	if _, status, stderr := runAgent(t, []string{block, "TERN_PANE=18494129176579"}, "agent", "--as", "claude", "--address-prefix", "dana/omp", "--ref", "demo#ab12", "--", "true"); status != 0 {
		t.Fatalf("status %d, stderr %q", status, stderr)
	}
	if len(asked) != 0 {
		t.Errorf("the wrapper sent the daemon %d requests with no --message-from", len(asked))
	}
}

func TestAForkedWrapperCopiesThePanesFileThenReadsItsCopyAfterTheOriginalIsGone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	home := t.TempDir()
	prompts := filepath.Join(t.TempDir(), "agent-prompts")
	if err := os.MkdirAll(prompts, 0o700); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(prompts, "prompt-7-1.md.token")
	if err := os.WriteFile(original, []byte("pane-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fork := func(block, from string) (string, int, string) {
		return agentEnvOutput(t, []string{"TERN_PANE=" + block}, "--home", home, "--server", "https://pane.example", "--token-file", original, "--forked-from", from)
	}
	if out, status, stderr := fork("12", "7"); status != 0 || !strings.Contains(out, "TOKEN=pane-token ") {
		t.Fatalf("the fork's first start: status %d, output %q, stderr %q", status, out, stderr)
	}
	copied := filepath.Join(prompts, "fork-12-prompt-7-1.md.token")
	if info, err := os.Stat(copied); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the fork's own copy: %v, %v", info, err)
	}
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	if out, status, stderr := fork("12", "7"); status != 0 || !strings.Contains(out, "TOKEN=pane-token ") {
		t.Errorf("the fork reopened after the original is gone: status %d, output %q, stderr %q", status, out, stderr)
	}
	if out, status, stderr := fork("13", "12"); status != 0 || !strings.Contains(out, "TOKEN=pane-token ") {
		t.Errorf("a fork of the fork: status %d, output %q, stderr %q", status, out, stderr)
	}
}

func TestAgentPromptFileFlagIsTheExtensionsPromptFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	prompt := "/state/agent-prompts/prompt-7-1.md"
	for name, flags := range map[string][]string{"separate": {"--prompt-file", prompt}, "joined": {"--prompt-file=" + prompt}} {
		t.Run(name, func(t *testing.T) {
			args := append(append([]string{"agent", "--as", "claude"}, flags...), "--", "sh", "-c", `printf '%s' "$TERN_KATA_PROMPT_FILE"`)
			out, status, stderr := runAgent(t, []string{"TERN_KATA_PROMPT_FILE=/other.md"}, args...)
			if status != 0 || out != prompt {
				t.Errorf("status %d, output %q, stderr %q; want %q", status, out, stderr, prompt)
			}
		})
	}
	if out, _, _ := runAgent(t, []string{"TERN_KATA_PROMPT_FILE=/other.md"}, "agent", "--as", "claude", "--", "sh", "-c", `printf '%s' "${TERN_KATA_PROMPT_FILE-unset}"`); out != "unset" {
		t.Errorf("an inherited prompt file reached the agent: %q", out)
	}
}

func TestReopenLuauNamesThePromptFileFlagTheWrapperTakes(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "reopen.luau"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`PROMPT_FILE_FLAG = "([^"]+)"`).FindSubmatch(src)
	if m == nil {
		t.Fatal("reopen.luau has no PROMPT_FILE_FLAG")
	}
	if !slices.Contains(flagNames(agentFlags), string(m[1])) {
		t.Errorf("reopen.luau writes --%s, which tern-kata agent does not take", m[1])
	}
}
