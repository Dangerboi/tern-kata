package program

import (
	"slices"
	"strings"
	"testing"
)

func TestOfNamesTheProgramByItsFirstWord(t *testing.T) {
	for _, c := range []struct {
		command []string
		want    Program
	}{
		{[]string{"omp"}, Omp},
		{[]string{"/usr/local/bin/omp", "--model", "opus"}, Omp},
		{[]string{"omp.exe"}, Omp},
		{[]string{"claude", "--continue"}, Claude},
		{[]string{"/home/me/.local/bin/pi"}, Pi},
		{[]string{"codex.cmd"}, Codex},
		{[]string{"omp-wrapper"}, Other},
		{[]string{"env", "A=1", "omp"}, Other},
		{[]string{"opencode"}, Other},
		{[]string{""}, Other},
		{nil, Other},
	} {
		if got := Of(c.command); got != c.want {
			t.Errorf("Of(%q) = %q, want %q", c.command, got, c.want)
		}
	}
}

func TestOnlyOmpHasAbilitiesAndTheOthersSayWhy(t *testing.T) {
	for _, c := range []struct {
		program Program
		ability Abilities
		want    string
	}{
		{Omp, Messages, ""},
		{Omp, LeadsCrunch, ""},
		{Other, Messages, OtherMessages},
		{Other, Interrupt, OtherInterrupt},
		{Other, LeadsTeam, "A team needs an omp agent: the agent command is not omp, so no extension loads."},
		{Other, LeadsCrunch, "Crunch needs omp, Claude Code, pi or Codex: the agent command is none of them, so nothing of a run can reach it."},
		{Claude, Messages, ""},
		{Claude, LeadsCrunch, ""},
		{Pi, Interrupt, ""},
		{Pi, ShowsQuestion, "pi has no question tool of its own, so tern-kata has no question to show."},
		{Pi, LeadsCrunch, ""},
		{Codex, LeadsCrunch, ""},
		{Codex, ShowsQuestion, "Codex records no open question or approval anywhere tern-kata can read it."},
	} {
		if got := c.program.Missing(c.ability); got != c.want {
			t.Errorf("%s.Missing(%b) = %q, want %q", c.program, c.ability, got, c.want)
		}
	}
	for _, p := range []Program{Claude, Pi, Codex, Other} {
		for a := Messages; a <= RestoresCrunch; a <<= 1 {
			// An unknown program has sentences only for what a run cannot do without.
			if p == Other && a > LeadsCrunch {
				continue
			}
			if p.Abilities().Has(a) != (strings.TrimSpace(p.Missing(a)) == "") {
				t.Errorf("%s ability %b: has %t, sentence %q; want a sentence exactly when it is off", p, a, p.Abilities().Has(a), p.Missing(a))
			}
		}
	}
}

// Each program's Crunch names what it works without, and omp's nothing.
func TestCrunchNotesSayWhatALeadWorksWithout(t *testing.T) {
	for p, lacks := range map[Program][]Abilities{
		Omp: nil, Claude: {TimesQuestions}, Pi: {OwnSubagents, AsksQuestions}, Codex: {AsksQuestions, RestoresCrunch},
	} {
		var want []string
		for _, a := range lacks {
			want = append(want, p.Missing(a))
		}
		if got := CrunchNotes(p); !slices.Equal(got, want) || slices.Contains(got, "") {
			t.Errorf("CrunchNotes(%s) = %q, want %q", p, got, want)
		}
	}
}

// A full agent opens where nobody looks, so the start says it may wait at a trust question.
func TestCrunchStartWarnsOfATrustQuestion(t *testing.T) {
	for p, has := range map[Program]bool{Omp: false, Claude: true, Pi: true, Codex: true} {
		if got := TrustNote(p); (got != "") != has {
			t.Errorf("TrustNote(%s) = %q", p, got)
		}
	}
	if got := TrustNote(Codex); !strings.Contains(got, "every new worktree") {
		t.Errorf("Codex: %q", got)
	}
}
