package progress

import (
	"encoding/base64"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Card is what a CardReporter shows on Tern's needs-you card. Items name the things waiting, Msg is the card's line and Title the
// label Tern puts before it in the Notification Center and a system notification. No Items means nothing waits.
type Card struct {
	Items      []string
	Msg, Title string
}

// The protocol's caps on decoded text; a report past either is discarded whole.
const (
	maxMsg   = 2048
	maxTitle = 192
)

// CardReporter keeps one OSC 7501 blocked record, which Tern 0.9.52 and newer draw as a needs-you card. The record lives under its
// own id, so it never touches the records another reporter keeps on the same terminal. Tern counts a new attention event (a
// system notification while the window is in the background, and a card the user put off coming back) only for a new record,
// not for a changed message, so a Card with an Item the last report did not show starts a new record, numbered under the id;
// one that only lost Items or changed its words updates the record it has. A Card with no Items clears the id and every record
// under it. The first Show clears the id before anything else, so records an earlier program left on the terminal under it go.
// Show writes nothing when nothing changed. A nil CardReporter writes nothing; it is not safe for concurrent use.
type CardReporter struct {
	out      io.Writer
	id, kind string
	// started says the first clear went out; shown is the Items of the record on the terminal (nil when none), record its number,
	// and card and last the Card and the report that wrote it.
	started bool
	shown   []string
	record  int
	card    Card
	last    string
}

// NewCardReporter reports on out under id (the protocol's id grammar: segments of [A-Za-z0-9_.+-]), with kind (permission,
// question or auth).
func NewCardReporter(out io.Writer, id, kind string) *CardReporter {
	return &CardReporter{out: out, id: id, kind: kind}
}

// Show reports c, and says whether the terminal is now in step with it: false when a write failed, so the caller tries again.
func (r *CardReporter) Show(c Card) bool {
	if r == nil || r.out == nil {
		return true
	}
	if len(c.Items) == 0 {
		if !r.started || r.shown != nil {
			if !r.write(clearID(r.id)) {
				return false
			}
			r.started, r.shown, r.last = true, nil, ""
		}
		return true
	}
	// shown is nil before the first record and after a clear, so every Item counts as gained then.
	gained := r.shown == nil || slices.ContainsFunc(c.Items, func(item string) bool { return !slices.Contains(r.shown, item) })
	if !gained && r.last != "" && c.Msg == r.card.Msg && c.Title == r.card.Title {
		if len(c.Items) != len(r.shown) { // Items left: one coming back later is gained again
			r.shown = slices.Clone(c.Items)
		}
		return true
	}
	record, clear := r.record, ""
	if gained {
		record++
		// The clear goes first and in the same write, so the record it replaces never shows again once the new one is cleared;
		// before the first record it removes what an earlier program left under the id.
		if r.shown != nil || !r.started {
			clear = clearID(r.id)
		}
	}
	report := r.blocked(record, c)
	if !r.write(clear + report) {
		return false
	}
	r.started, r.record, r.last, r.shown, r.card = true, record, report, slices.Clone(c.Items), c
	return true
}

// Resend makes the next Show write the record again under its number, for when the terminal may have lost it (a program that
// had the terminal meanwhile reset it). Where Tern still holds the record the write only updates it.
func (r *CardReporter) Resend() {
	if r != nil {
		r.last = ""
	}
}

func (r *CardReporter) blocked(record int, c Card) string {
	return prefix + "blocked:" + app + ":id=" + r.id + "/" + strconv.Itoa(record) + ":kind=" + r.kind +
		":title=" + base64.StdEncoding.EncodeToString([]byte(oneLine(c.Title, maxTitle))) +
		":msg=" + base64.StdEncoding.EncodeToString([]byte(oneLine(c.Msg, maxMsg))) + suffix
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
