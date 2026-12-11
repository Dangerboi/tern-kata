package progress

import (
	"encoding/base64"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Card is what a CardReporter shows on Tern's needs-you card. Items name the things waiting, Msg is the card's line. No Items
// means nothing waits.
type Card struct {
	Items []string
	Msg   string
}

// The protocol's caps on decoded text; a report past either is discarded whole.
const (
	maxMsg   = 2048
	maxTitle = 192
)

// CardReporter keeps one OSC 7501 blocked record, which Tern 0.9.52 and newer draw as a needs-you card. The record lives
// under its own id, so it never touches the records another reporter keeps on the same terminal. Tern counts a new attention
// event (a system notification while the window is in the background) only for a new record, not for a changed message, so a
// Card with an Item the last report did not show starts a new record, numbered under the id; one that only lost Items or
// changed its line updates the record it has. A Card with no Items clears the id and every record under it. It writes nothing
// when nothing changed. A nil CardReporter writes nothing; it is not safe for concurrent use.
type CardReporter struct {
	out             io.Writer
	id, kind, title string
	shown           []string
	record          int
	last            string
}

// NewCardReporter reports on out under id (the protocol's id grammar: segments of [A-Za-z0-9_.+-]), with kind (permission,
// question or auth) and title, the label Tern puts before the line in the Notification Center and a system notification.
func NewCardReporter(out io.Writer, id, kind, title string) *CardReporter {
	return &CardReporter{out: out, id: id, kind: kind, title: oneLine(title, maxTitle)}
}

// Show reports c.
func (r *CardReporter) Show(c Card) {
	if r == nil || r.out == nil {
		return
	}
	if len(c.Items) == 0 {
		if r.shown == nil {
			return
		}
		if r.write(clearID(r.id)) {
			r.shown, r.last = nil, ""
		}
		return
	}
	record, clear := r.record, ""
	if r.shown == nil || slices.ContainsFunc(c.Items, func(item string) bool { return !slices.Contains(r.shown, item) }) {
		record++
		if r.shown != nil {
			clear = clearID(r.id)
		}
	}
	report := r.blocked(record, c.Msg)
	if record == r.record && report == r.last {
		r.shown = slices.Clone(c.Items)
		return
	}
	// The clear goes first and in the same write, so the record it replaces never shows again once the new one is cleared.
	if r.write(clear + report) {
		r.record, r.last, r.shown = record, report, slices.Clone(c.Items)
	}
}

func (r *CardReporter) blocked(record int, msg string) string {
	return prefix + "blocked:" + app + ":id=" + r.id + "/" + strconv.Itoa(record) + ":kind=" + r.kind +
		":title=" + base64.StdEncoding.EncodeToString([]byte(r.title)) +
		":msg=" + base64.StdEncoding.EncodeToString([]byte(oneLine(msg, maxMsg))) + suffix
}

// write reports whether report reached out; a failed write leaves the reporter as it was, so the next Show tries again.
func (r *CardReporter) write(report string) bool {
	_, err := io.WriteString(r.out, report)
	return err == nil
}

func clearID(id string) string { return prefix + "clear:id=" + id + suffix }

// oneLine is text as the protocol takes it: valid UTF-8 with no control character (each run of them and of spaces becomes one
// space), cut to at most limit bytes on a character boundary, with "…" where it was cut.
func oneLine(text string, limit int) string {
	var b strings.Builder
	space := false
	for _, c := range strings.ToValidUTF8(text, "\uFFFD") {
		if c <= 0x20 || c == 0x7f || c >= 0x80 && c <= 0x9f {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(c)
	}
	s := b.String()
	if len(s) <= limit {
		return s
	}
	cut := limit - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
