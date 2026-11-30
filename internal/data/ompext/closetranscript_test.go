package ompext

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCloseTranscriptOpenIsOpenOnlyWhenKatasConfigAndEnvironmentLeaveTheChoiceOpen(t *testing.T) {
	cases := []struct {
		name    string
		config  *string // nil: no file
		unread  bool
		environ []string
		kata    string // the kata CLI's version; "v0.24.0" when empty
		unknown bool   // the version could not be read
		want    bool
	}{
		{name: "enabled = true", config: new("[close.transcript]\nenabled = true\n")},
		{name: "enabled = false", config: new("[close.transcript]\nenabled = false\n")},
		{name: "a Project's enabled key", config: new("[close.transcript.project.demo]\nenabled = false\n")},
		{name: "a Project's enabled key beside others' without one", config: new("[close.transcript.project.a]\nagentsview_url = \"http://x\"\n[close.transcript.project.b]\nenabled = \"auto\"\n")},
		{name: "a Project's enabled key on a kata CLI that predates Project entries is not a decision", config: new("[close.transcript.project.demo]\nenabled = false\n"), kata: "v0.23.0", want: true},
		{name: "a Project's enabled key with an unreadable version is a decision", config: new("[close.transcript.project.demo]\nenabled = false\n"), unknown: true},
		{name: "a Project's enabled key on a build after v0.24.0 is a decision", config: new("[close.transcript.project.demo]\nenabled = false\n"), kata: "v0.24.0-7-gf6d2aaeb"},
		{name: "a Project's enabled key on a pre-release of v0.24.0 is a decision", config: new("[close.transcript.project.demo]\nenabled = false\n"), kata: "v0.24.0-rc.1"},
		{name: "a Project's enabled key on a pre-release of an older release is not a decision", config: new("[close.transcript.project.demo]\nenabled = false\n"), kata: "v0.23.2-3-gabc", want: true},
		{name: "the top-level key decides on a kata CLI that predates Project entries", config: new("[close.transcript]\nenabled = false\n[close.transcript.project.demo]\nenabled = true\n"), kata: "v0.23.0"},
		{name: "enabled in other letter case, as kata reads it", config: new("[close.transcript]\nEnabled = false\n")},
		{name: "a Project's enabled in other letter case", config: new("[close.transcript.project.demo]\nENABLED = false\n")},
		{name: "Projects without an enabled key", config: new("[close.transcript.project.demo]\nagentsview_url = \"http://x\"\n"), want: true},
		{name: "no key", config: new("[close.transcript]\nagentsview_url = \"http://x\"\n"), want: true},
		{name: "other sections only", config: new("[tui]\nconfirm_quit = false\n"), want: true},
		{name: "no file", want: true},
		{name: "unreadable file", unread: true},
		{name: "invalid file", config: new("[close.transcript\n")},
		{name: "variable already in the environment", environ: []string{"KATA_CLOSE_TRANSCRIPT_ENABLED=false"}},
		{name: "a blank variable is unset, as kata reads it", environ: []string{"KATA_CLOSE_TRANSCRIPT_ENABLED= "}, want: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(home, "config.toml")
			switch {
			case c.unread:
				if err := os.Mkdir(path, 0o700); err != nil { // reading a directory fails with something other than not-exist
					t.Fatal(err)
				}
			case c.config != nil:
				if err := os.WriteFile(path, []byte(*c.config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			environ := append([]string{"KATA_HOME=" + home}, c.environ...)
			version := cmp.Or(c.kata, "v0.24.0")
			if c.unknown {
				version = ""
			}
			if got := CloseTranscriptOpen(environ, false, func() string { return version }); got != c.want {
				t.Errorf("CloseTranscriptOpen = %v (open), want %v", got, c.want)
			}
		})
	}
}

func TestCloseTranscriptOpenReadsTheDefaultHomeWithoutKataHome(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("USERPROFILE", user)
	if !CloseTranscriptOpen(nil, false, func() string { return "v0.24.0" }) {
		t.Error("no ~/.kata/config.toml: want on")
	}
	if err := os.MkdirAll(filepath.Join(user, ".kata"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(user, ".kata", "config.toml"), []byte("[close.transcript]\nenabled = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if CloseTranscriptOpen(nil, false, func() string { return "v0.24.0" }) {
		t.Error("enabled = false in ~/.kata: the choice should count as decided")
	}
}

func TestWithCloseTranscriptDecidesTheVariableAfresh(t *testing.T) {
	home := t.TempDir() // no config.toml: the choice is open
	on := CloseTranscriptEnv + "=" + CloseTranscriptOnValue
	auto := KataSwitch + "=" + AutoValue
	autoMark := CloseTranscriptEnv + "=" + AutoValue
	version := func(v string) func() string { return func() string { return v } }
	cases := []struct {
		name            string
		program         string // "omp" when empty
		env, decideFrom []string
		kata            string
		caseInsensitive bool
		want            []string
	}{
		{name: "a kata CLI that reads auto gets the switch", env: []string{"A=1"}, kata: "v0.24.0", want: []string{"A=1", auto, autoMark}},
		{name: "a newer one does too", env: []string{"A=1"}, kata: "v0.30.2", want: []string{"A=1", auto, autoMark}},
		{name: "an older one gets the toggle variable", env: []string{"A=1"}, kata: "v0.23.0", want: []string{"A=1", on}},
		{name: "a pre-release of the first one reads auto", env: []string{"A=1"}, kata: "v0.24.0-rc.1", want: []string{"A=1", auto, autoMark}},
		{name: "a build after the first one reads auto", env: []string{"A=1"}, kata: "v0.24.0-7-gf6d2aaeb", want: []string{"A=1", auto, autoMark}},
		{name: "a build after an older release is older", env: []string{"A=1"}, kata: "v0.23.2-3-gabc", want: []string{"A=1", on}},
		{name: "an unreadable version counts as older", env: []string{"A=1"}, want: []string{"A=1", on}},
		{name: "drops an inherited value", env: []string{CloseTranscriptEnv + "=off", "A=1"}, kata: "v0.24.0", want: []string{"A=1", auto, autoMark}},
		{name: "a blank switch is replaced", env: []string{KataSwitch + "= ", "A=1"}, decideFrom: []string{KataSwitch + "= "}, kata: "v0.24.0", want: []string{"A=1", auto, autoMark}},
		{name: "the user's switch stays and adds nothing", env: []string{CloseTranscriptEnv + "=on", KataSwitch + "=false", "A=1"}, decideFrom: []string{KataSwitch + "=false"}, kata: "v0.24.0", want: []string{KataSwitch + "=false", "A=1"}},
		{name: "off drops it and adds nothing", env: []string{CloseTranscriptEnv + "=on", "A=1"}, decideFrom: []string{KataSwitch + "=false"}, kata: "v0.23.0", want: []string{"A=1"}},
		{name: "another agent gets neither, and loses an inherited toggle", program: "claude", env: []string{CloseTranscriptEnv + "=on", "A=1"}, kata: "v0.24.0", want: []string{"A=1"}},
		{name: "another agent on an older kata gets neither", program: "/usr/bin/codex", env: []string{"A=1"}, kata: "v0.23.0", want: []string{"A=1"}},
		{name: "another agent loses the session an omp agent's extension named", program: "claude", env: []string{"KATA_TRANSCRIPT_AGENT=omp", "KATA_TRANSCRIPT_SESSION_ID=abc", KataSwitch + "=true", "A=1"}, kata: "v0.24.0", want: []string{KataSwitch + "=true", "A=1"}},
		{name: "another agent drops the auto switch an omp parent got", program: "claude", env: []string{KataSwitch + "=auto", "A=1"}, decideFrom: []string{CloseTranscriptEnv + "=auto", KataSwitch + "=auto"}, want: []string{"A=1"}},
		{name: "another agent drops the true switch an omp parent's extension set", program: "claude", env: []string{KataSwitch + "=true", "A=1"}, decideFrom: []string{CloseTranscriptEnv + "=on", KataSwitch + "=true"}, want: []string{"A=1"}},
		{name: "another agent keeps a user's switch beside the marker", program: "claude", env: []string{KataSwitch + "=false", "A=1"}, decideFrom: []string{CloseTranscriptEnv + "=auto", KataSwitch + "=false"}, want: []string{KataSwitch + "=false", "A=1"}},
		{name: "omp started below an omp agent decides afresh from the marked auto switch", env: []string{KataSwitch + "=auto", "A=1"}, decideFrom: []string{CloseTranscriptEnv + "=auto", KataSwitch + "=auto"}, kata: "v0.24.0", want: []string{"A=1", auto, autoMark}},
		{name: "omp below an omp agent on an older kata drops the extension's true and asks for the toggle", env: []string{KataSwitch + "=true", "A=1"}, decideFrom: []string{CloseTranscriptEnv + "=on", KataSwitch + "=true"}, kata: "v0.23.0", want: []string{"A=1", on}},
		{name: "omp keeps a user's switch beside the marker", env: []string{KataSwitch + "=false", "A=1"}, decideFrom: []string{CloseTranscriptEnv + "=auto", KataSwitch + "=false"}, kata: "v0.24.0", want: []string{KataSwitch + "=false", "A=1"}},
		{name: "another agent keeps a user's switch without the marker", program: "claude", env: []string{KataSwitch + "=auto", "A=1"}, want: []string{KataSwitch + "=auto", "A=1"}},
		{name: "omp keeps the names", env: []string{"KATA_TRANSCRIPT_AGENT=omp", "KATA_TRANSCRIPT_SESSION_ID=abc"}, kata: "v0.24.0", want: []string{"KATA_TRANSCRIPT_AGENT=omp", "KATA_TRANSCRIPT_SESSION_ID=abc", auto, autoMark}},
		{name: "Windows names compare case-insensitively for the session names", program: "claude", env: []string{"kata_transcript_agent=omp", "Kata_Transcript_Session_Id=abc"}, caseInsensitive: true, want: nil},
		{name: "a lower-case marked switch is dropped on Windows", program: "claude", env: []string{"kata_close_transcript_enabled=auto", "A=1"}, decideFrom: []string{"tern_kata_close_transcript=auto", "kata_close_transcript_enabled=auto"}, caseInsensitive: true, want: []string{"A=1"}},
		{name: "omp decides afresh from a lower-case marked switch on Windows", env: []string{"kata_close_transcript_enabled=true", "A=1"}, decideFrom: []string{"tern_kata_close_transcript=on", "kata_close_transcript_enabled=true"}, caseInsensitive: true, kata: "v0.23.0", want: []string{"A=1", on}},
		{name: "omp by path", program: "/opt/bin/omp", env: []string{"A=1"}, kata: "v0.24.0", want: []string{"A=1", auto, autoMark}},
		{name: "a lower-case name is the same one on Windows", env: []string{"tern_kata_close_transcript=on"}, decideFrom: []string{"kata_close_transcript_enabled=1"}, caseInsensitive: true, want: nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			program := cmp.Or(c.program, "omp")
			decide := append([]string{"KATA_HOME=" + home}, c.decideFrom...)
			got := WithCloseTranscript(program, c.env, decide, c.caseInsensitive, version(c.kata))
			if !slices.Equal(got, c.want) {
				t.Fatalf("env %q, want %q", got, c.want)
			}
		})
	}
}

func TestWithCloseTranscriptAsksForTheVersionOnlyWhenTheChoiceIsOpen(t *testing.T) {
	asked := false
	ask := func() string { asked = true; return "v0.24.0" }
	WithCloseTranscript("omp", nil, []string{KataSwitch + "=true"}, false, ask)
	if asked {
		t.Error("the user's choice should not start a kata run")
	}
	WithCloseTranscript("omp", nil, []string{"KATA_HOME=" + t.TempDir()}, false, ask)
	if !asked {
		t.Error("an open choice should ask for the version")
	}
}

func TestHasFlagMatchesAFlagWithOrWithoutAValue(t *testing.T) {
	args := []string{"--profile=work", "--no-extensions", "-p", "x"}
	for flag, want := range map[string]bool{"--profile": true, "--no-extensions": true, "-p": true, "--trusted-extension": false, "--no": false} {
		if got := HasFlag(args, flag); got != want {
			t.Errorf("HasFlag(%s) = %v, want %v", flag, got, want)
		}
	}
	if !HasFlag(args, "--trusted-extension", "--profile") {
		t.Error("any of several flags should match")
	}
}

func TestWithCloseTranscriptDoesNotAskAnotherAgentForTheVersion(t *testing.T) {
	ask := func() string { t.Error("a non-omp agent should not start a kata run"); return "v0.24.0" }
	WithCloseTranscript("claude", nil, []string{"KATA_HOME=" + t.TempDir()}, false, ask)
}

func TestWithCloseTranscriptAsksForTheVersionOnceWhenAProjectEntryNeedsIt(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[close.transcript.project.demo]\nenabled = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	asked := 0
	ask := func() string { asked++; return "v0.23.0" }
	got := WithCloseTranscript("omp", nil, []string{"KATA_HOME=" + home}, false, ask)
	if asked != 1 {
		t.Errorf("asked for the version %d times, want once", asked)
	}
	if want := []string{CloseTranscriptEnv + "=" + CloseTranscriptOnValue}; !slices.Equal(got, want) {
		t.Errorf("a kata CLI without Project entries keeps today's toggling: env %q, want %q", got, want)
	}
}
