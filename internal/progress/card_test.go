package progress

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func blockedFor(record, title, msg string) string {
	return "\x1b]7501;state=blocked:app=tern-kata:id=att/" + record + ":kind=question:title=" +
		base64.StdEncoding.EncodeToString([]byte(title)) + ":msg=" + base64.StdEncoding.EncodeToString([]byte(msg)) + "\x1b\\"
}

const clearAtt = "\x1b]7501;state=clear:id=att\x1b\\"

func card(msg string, items ...string) Card {
	return Card{Items: items, Msg: msg, Title: "kata Attention"}
}

// Tern counts a new attention event only for a new record: an Issue joining the card must start one (clearing the old one in the
// same write), while one leaving, or changed words, update the record in place, and nothing left clears the whole id. The first
// report clears the id, so a record an earlier Pane left in the same terminal goes.
func TestCardReporterStartsARecordOnlyForANewItem(t *testing.T) {
	var out bytes.Buffer
	r := NewCardReporter(&out, "att", "question")
	for _, step := range []struct {
		name string
		card Card
		want string
	}{
		{"nothing waits at first: what an earlier program left is cleared", Card{}, clearAtt},
		{"and not cleared twice", Card{}, ""},
		{"the first Issue starts record 1", card("one", "a"), blockedFor("1", "kata Attention", "one")},
		{"the same card again writes nothing", card("one", "a"), ""},
		{"a changed line updates record 1", card("one, edited", "a"), blockedFor("1", "kata Attention", "one, edited")},
		{"a changed title updates record 1", Card{Items: []string{"a"}, Msg: "one, edited", Title: "kata Attention · work"}, blockedFor("1", "kata Attention · work", "one, edited")},
		{"a new Issue replaces it with record 2", card("two", "a", "b"), clearAtt + blockedFor("2", "kata Attention", "two")},
		{"an Issue leaving with the same words writes nothing", card("two", "b"), ""},
		{"and coming back is new again", card("two", "a", "b"), clearAtt + blockedFor("3", "kata Attention", "two")},
		{"an Issue leaving with new words updates record 3", card("b only", "b"), blockedFor("3", "kata Attention", "b only")},
		{"the same Issues in another order write nothing", card("b only", "b"), ""},
		{"nothing left clears the id", Card{}, clearAtt},
		{"and is not cleared twice", Card{Items: []string{}}, ""},
		{"a card after the clear starts a record again", card("back", "a"), blockedFor("4", "kata Attention", "back")},
	} {
		out.Reset()
		r.Show(step.card)
		if out.String() != step.want {
			t.Errorf("%s: wrote %q, want %q", step.name, out.String(), step.want)
		}
	}
}

func TestCardReporterFirstRecordClearsWhatAnEarlierProgramLeft(t *testing.T) {
	var out bytes.Buffer
	NewCardReporter(&out, "att", "question").Show(card("one", "a"))
	if got, want := out.String(), clearAtt+blockedFor("1", "kata Attention", "one"); got != want {
		t.Fatalf("wrote %q, want %q", got, want)
	}
}

// After the terminal was handed to another program, which may have reset it, the record goes out again under its number: no
// new record, so no new event where Tern still holds it.
func TestCardReporterResendsTheRecordItHas(t *testing.T) {
	var out bytes.Buffer
	r := NewCardReporter(&out, "att", "question")
	r.Show(card("one", "a"))
	r.Resend()
	out.Reset()
	r.Show(card("one", "a"))
	if got, want := out.String(), blockedFor("1", "kata Attention", "one"); got != want {
		t.Fatalf("after Resend wrote %q, want %q", got, want)
	}
	out.Reset()
	r.Show(card("one", "a"))
	if out.Len() != 0 {
		t.Fatalf("a second Show wrote %q", out.String())
	}
}

type failingWriter struct {
	fail bool
	out  bytes.Buffer
}

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.fail {
		return 0, errors.New("pty gone")
	}
	return w.out.Write(p)
}

// A report that did not reach the terminal is sent again by the next Show, even when the card has not changed since.
func TestCardReporterRetriesAFailedWrite(t *testing.T) {
	w := &failingWriter{fail: true}
	r := NewCardReporter(w, "att", "question")
	r.Show(card("one", "a"))
	w.fail = false
	r.Show(card("one", "a"))
	if got, want := w.out.String(), clearAtt+blockedFor("1", "kata Attention", "one"); got != want {
		t.Fatalf("wrote %q, want %q", got, want)
	}
	w.out.Reset()
	w.fail = true
	r.Show(Card{})
	w.fail = false
	r.Show(Card{})
	if got := w.out.String(); got != clearAtt {
		t.Fatalf("wrote %q, want the clear again", got)
	}
}

func TestNilCardReporterWritesNothing(t *testing.T) {
	var r *CardReporter
	r.Show(card("one", "a"))
	r.Resend()
}

// The protocol discards a report whose text holds a control character or runs past its cap, so an Issue title with a newline or
// a very long request message must still make a card.
func TestCardTextFitsTheProtocol(t *testing.T) {
	for _, tt := range []struct {
		name, in string
		limit    int
		want     string
	}{
		{"plain text stays", "Resume nightly-sync?", 64, "Resume nightly-sync?"},
		{"newlines, tabs and C1 controls become one space", "line one\n\n\tline\u0085two", 64, "line one line two"},
		{"leading and trailing blanks go", "  \x1b[31mred\x07 ", 64, "[31mred"},
		{"invalid UTF-8 is replaced", "a\xffb", 64, "a\uFFFDb"},
		{"a long line is cut with an ellipsis", strings.Repeat("x", 10), 8, "xxxxx…"},
		{"the cut never splits a character", "ééééé", 8, "éé…"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := oneLine(tt.in, tt.limit)
			if got != tt.want {
				t.Fatalf("oneLine(%q, %d) = %q, want %q", tt.in, tt.limit, got, tt.want)
			}
			if len(got) > tt.limit || !utf8.ValidString(got) {
				t.Fatalf("%q is %d bytes or not UTF-8", got, len(got))
			}
		})
	}
}

func TestCardMessageIsCappedAtTheProtocolLimit(t *testing.T) {
	var out bytes.Buffer
	r := NewCardReporter(&out, "att", "question")
	r.Show(Card{Items: []string{"a"}, Msg: strings.Repeat("m", 5000), Title: strings.Repeat("t", 500)})
	report := strings.TrimPrefix(out.String(), clearAtt)
	if len(report) > 4096 {
		t.Fatalf("report is %d bytes, over the protocol's 4096", len(report))
	}
	for _, key := range []struct {
		name  string
		limit int
	}{{"title", maxTitle}, {"msg", maxMsg}} {
		_, rest, _ := strings.Cut(report, ":"+key.name+"=")
		value, _, _ := strings.Cut(strings.TrimSuffix(rest, "\x1b\\"), ":")
		text, err := base64.StdEncoding.DecodeString(value)
		if err != nil || len(text) > key.limit {
			t.Fatalf("%s decodes to %d bytes (%v), cap %d", key.name, len(text), err, key.limit)
		}
	}
}
