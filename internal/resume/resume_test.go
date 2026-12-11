package resume

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const token = "dummy-token-replace-me"

func TestFormatClearMatchesTheSpecVector(t *testing.T) {
	got := FormatClear(token, 74877, 1795543200)
	want := "\x1b]7577;pid=74877:time=1795543200:clear=1:mac=c30603369f98fef581a4098be889175b0c74f0641e49f8b25f4326cb38f97c93\x1b\\"
	if got != want {
		t.Fatalf("FormatClear = %q, want %q", got, want)
	}
}

func TestFormatKeepsAnEmptyArgumentEmpty(t *testing.T) {
	cwd := t.TempDir()
	got, ok := Format([]string{"tern-kata", "", "--as"}, cwd, token, 7, 100)
	if !ok {
		t.Fatal("Format refused a valid command")
	}
	// argv=base64("tern-kata"),,base64("--as"): the empty word is empty between its commas.
	if !strings.Contains(got, ":argv=dGVybi1rYXRh,,LS1hcw==:cwd="+base64.StdEncoding.EncodeToString([]byte(cwd))+":mac=") {
		t.Fatalf("report %q does not carry the empty word as empty", got)
	}
}

func TestFormatRefusesWhatTheProtocolForbids(t *testing.T) {
	abs := t.TempDir()
	many := make([]string, 65)
	for i := range many {
		many[i] = "x"
	}
	long := []string{"tern-kata", strings.Repeat("a", 2000)}
	cases := map[string]struct {
		argv []string
		cwd  string
	}{
		"no argv":                  {nil, abs},
		"65 words":                 {many, abs},
		"relative program":         {[]string{"./tern-kata"}, abs},
		"option as program":        {[]string{"-x"}, abs},
		"dot program":              {[]string{"."}, abs},
		"dot-dot program":          {[]string{".."}, abs},
		"empty program":            {[]string{""}, abs},
		"control in a word":        {[]string{"tern-kata", "a\x1bb"}, abs},
		"C1 control in a word":     {[]string{"tern-kata", "a\u0085b"}, abs},
		"DEL in a word":            {[]string{"tern-kata", "a\x7fb"}, abs},
		"control in cwd":           {[]string{"tern-kata"}, abs + "\n"},
		"invalid UTF-8 in a word":  {[]string{"tern-kata", "a\xffb"}, abs},
		"invalid UTF-8 in cwd":     {[]string{"tern-kata"}, abs + "\xff"},
		"relative cwd":             {[]string{"tern-kata"}, "w"},
		"empty cwd":                {[]string{"tern-kata"}, ""},
		"sequence over 2048 bytes": {long, abs},
	}
	for name, c := range cases {
		if got, ok := Format(c.argv, c.cwd, token, 7, 100); ok {
			t.Errorf("%s: Format accepted it: %q", name, got)
		}
	}
	if _, ok := Format([]string{filepath.Join(abs, "tern-kata")}, abs, token, 7, 100); !ok {
		t.Error("an absolute program was refused")
	}
}

func TestNewRemovesTheTokenFromTheEnvironment(t *testing.T) {
	for _, value := range []string{token, "short"} {
		t.Setenv(tokenEnv, value)
		if r := New(&bytes.Buffer{}); r != nil {
			t.Errorf("New returned a Reporter for a writer that is no terminal (token %q)", value)
		}
		if _, set := os.LookupEnv(tokenEnv); set {
			t.Errorf("%s is still set after New with %q", tokenEnv, value)
		}
	}
}

func TestClearWithoutAReportWritesNothing(t *testing.T) {
	var out bytes.Buffer
	cwd := t.TempDir()
	r := &Reporter{out: &out, token: token}
	r.Clear()
	if out.Len() != 0 {
		t.Fatalf("Clear wrote %q with no report active", out.String())
	}
	r.Report([]string{"tern-kata"}, cwd)
	if !strings.HasPrefix(out.String(), "\x1b]7577;pid=") || strings.Contains(out.String(), "clear=1") {
		t.Fatalf("Report wrote %q", out.String())
	}
	first := out.Len()
	r.Report([]string{"tern-kata"}, cwd)
	if out.Len() != first {
		t.Fatal("the same report was written twice")
	}
	r.Clear()
	if !strings.Contains(out.String()[first:], ":clear=1:mac=") {
		t.Fatalf("Clear after a report wrote %q", out.String()[first:])
	}
	r.Clear()
	if strings.Count(out.String(), "clear=1") != 1 {
		t.Fatal("a second Clear wrote again")
	}
}

func TestAnUnreportableCommandClearsTheEarlierReport(t *testing.T) {
	var out bytes.Buffer
	cwd := t.TempDir()
	r := &Reporter{out: &out, token: token}
	r.Report([]string{"tern-kata"}, cwd)
	r.Report([]string{"tern-kata", "a\x1bb"}, cwd)
	if strings.Count(out.String(), "clear=1") != 1 {
		t.Fatalf("writes %q, want the report then one clear", out.String())
	}
}

func TestANilReporterWritesNothing(t *testing.T) {
	var r *Reporter
	r.Report([]string{"tern-kata"}, t.TempDir())
	r.Clear()
}

func TestClearInheritedWritesWithoutAReportOfItsOwn(t *testing.T) {
	var out bytes.Buffer
	r := &Reporter{out: &out, token: token}
	r.ClearInherited()
	if strings.Count(out.String(), ":clear=1:mac=") != 1 {
		t.Fatalf("ClearInherited wrote %q, want one clear", out.String())
	}
	(*Reporter)(nil).ClearInherited() // a nil Reporter writes nothing and does not panic
}

func TestAReportTheProtocolRefusesClearsTheInheritedRecord(t *testing.T) {
	var out bytes.Buffer
	r := &Reporter{out: &out, token: token} // a restored Pane: it never reported, yet the terminal holds its predecessor's record
	r.Report([]string{"tern-kata", "a\nb"}, t.TempDir())
	if strings.Count(out.String(), ":clear=1:mac=") != 1 || strings.Contains(out.String(), "argv=") {
		t.Fatalf("Report of a refused command wrote %q, want one clear", out.String())
	}
}
