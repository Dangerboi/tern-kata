// Package resume reports the Pane's own restart command to the terminal with OSC 7577, the Program Resume Protocol: Tern keeps
// the last report and, when its session daemon starts again, runs that command in the Pane's place. The terminal hands the
// program a per-terminal token in OSC7577_TOKEN that signs every report; the Reporter reads it once and removes it from the
// environment, so no program the Pane starts can sign a report of its own.
package resume

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

const (
	// tokenEnv carries the per-terminal token.
	tokenEnv = "OSC7577_TOKEN" //nolint:gosec // the name of the variable, not a credential
	// maxArgv and maxSequence are the protocol's minimum limits on the argument count and on the whole sequence, OSC through ST.
	maxArgv     = 64
	maxSequence = 2048
	prefix      = "\x1b]7577;"
	suffix      = "\x1b\\"
)

var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{22,64}$`)

// Reporter writes resume reports for one Pane. A nil Reporter writes nothing. It is not safe for concurrent use.
type Reporter struct {
	out    io.Writer
	token  string
	active bool
	last   string
}

// New takes OSC7577_TOKEN out of the environment, whatever it holds, and returns a Reporter for out. It returns nil unless the
// token is valid and out is a terminal.
func New(out io.Writer) *Reporter {
	token := os.Getenv(tokenEnv)
	_ = os.Unsetenv(tokenEnv)
	if !tokenPattern.MatchString(token) || !enabled(out, term.IsTerminal) {
		return nil
	}
	return &Reporter{out: out, token: token}
}

func enabled(out io.Writer, isTerminal func(fd int) bool) bool {
	f, ok := out.(*os.File)
	return ok && isTerminal(int(f.Fd()))
}

// Report tells the terminal to restart the Pane with argv in cwd. When argv and cwd cannot be reported under the protocol's rules,
// it clears the terminal's record instead (an earlier report, or the one a restored Pane inherited), so no stale command stays. The same report twice is written once.
func (r *Reporter) Report(argv []string, cwd string) {
	if r == nil {
		return
	}
	seq, ok := Format(argv, cwd, r.token, os.Getpid(), time.Now().Unix())
	if !ok {
		r.ClearInherited()
		return
	}
	key := strings.Join(argv, "\x00") + "\x00\x00" + cwd
	if r.active && key == r.last {
		return
	}
	if r.write(seq) {
		r.active, r.last = true, key
	}
}

// Clear removes the terminal's record, so a Pane the user quit is not brought back. It writes nothing when no report is showing.
func (r *Reporter) Clear() {
	if r == nil || !r.active {
		return
	}
	if r.write(FormatClear(r.token, os.Getpid(), time.Now().Unix())) {
		r.active, r.last = false, ""
	}
}

// ClearInherited removes the terminal's record whether or not this process reported one: a Pane Tern restored owns the record of
// the process it replaced, and clearing only after its own report would leave that one to be replayed at every restart.
func (r *Reporter) ClearInherited() {
	if r == nil {
		return
	}
	if r.write(FormatClear(r.token, os.Getpid(), time.Now().Unix())) {
		r.active, r.last = false, ""
	}
}

func (r *Reporter) write(seq string) bool {
	// A report is decoration: a failed write never fails the Pane.
	_, err := io.WriteString(r.out, seq)
	return err == nil
}

// Format returns the OSC 7577 report that restarts argv in cwd, signed with token for the process pid at Unix time now. It
// returns false when the protocol does not allow the command: no argv or more than 64 words, a first word that is neither an
// absolute path nor a bare command name, a control character or invalid UTF-8 in a word or in cwd, a cwd that is not absolute, or a sequence over
// 2048 bytes.
func Format(argv []string, cwd, token string, pid int, now int64) (string, bool) {
	if pid <= 0 || now <= 0 || len(argv) == 0 || len(argv) > maxArgv || !validProgram(argv[0]) {
		return "", false
	}
	words := make([]string, len(argv))
	for i, a := range argv {
		if hasControl(a) || !utf8.ValidString(a) {
			return "", false
		}
		if a != "" {
			words[i] = base64.StdEncoding.EncodeToString([]byte(a))
		}
	}
	if cwd == "" || !filepath.IsAbs(cwd) || hasControl(cwd) || !utf8.ValidString(cwd) {
		return "", false
	}
	body := "pid=" + strconv.Itoa(pid) + ":time=" + strconv.FormatInt(now, 10) +
		":argv=" + strings.Join(words, ",") + ":cwd=" + base64.StdEncoding.EncodeToString([]byte(cwd))
	seq := sign(body, token)
	return seq, len(seq) <= maxSequence
}

// FormatClear returns the OSC 7577 report that removes the terminal's record, signed with token.
func FormatClear(token string, pid int, now int64) string {
	return sign("pid="+strconv.Itoa(pid)+":time="+strconv.FormatInt(now, 10)+":clear=1", token)
}

func sign(body, token string) string {
	sum := sha256.Sum256([]byte(body + ":" + token))
	return prefix + body + ":mac=" + hex.EncodeToString(sum[:]) + suffix
}

// validProgram reports whether arg0 may start an argv: an absolute path or a bare command name.
func validProgram(arg0 string) bool {
	if arg0 == "" || hasControl(arg0) {
		return false
	}
	if filepath.IsAbs(arg0) {
		return true
	}
	separators := "/"
	if runtime.GOOS == "windows" {
		separators = `/\:`
	}
	return !strings.ContainsAny(arg0, separators) && !strings.HasPrefix(arg0, "-") && arg0 != "." && arg0 != ".."
}

// hasControl reports whether text holds a control character the protocol forbids: U+0000 to U+001F, U+007F to U+009F.
func hasControl(text string) bool {
	for _, c := range text {
		if c <= 0x1f || (c >= 0x7f && c <= 0x9f) {
			return true
		}
	}
	return false
}
