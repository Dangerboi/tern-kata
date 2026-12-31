package program

import (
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
		{Other, LeadsCrunch, "Crunch needs an omp agent: the agent command is not omp, so no extension loads."},
		{Claude, Messages, ""},
		{Claude, LeadsCrunch, "tern-kata cannot lead a Crunch run with Claude Code yet: the agent command is not omp."},
		{Pi, Interrupt, ""},
		{Pi, ShowsQuestion, "pi has no question tool of its own, so tern-kata has no question to show."},
		{Pi, LeadsCrunch, "tern-kata cannot lead a Crunch run with pi yet: the agent command is not omp."},
		{Codex, LeadsCrunch, "tern-kata cannot lead a Crunch run with Codex yet: the agent command is not omp."},
		{Codex, ShowsQuestion, "Codex records no open question or approval anywhere tern-kata can read it."},
	} {
		if got := c.program.Missing(c.ability); got != c.want {
			t.Errorf("%s.Missing(%b) = %q, want %q", c.program, c.ability, got, c.want)
		}
	}
	for _, p := range []Program{Claude, Pi, Codex, Other} {
		for a := Messages; a <= LeadsCrunch; a <<= 1 {
			if p.Abilities().Has(a) != (strings.TrimSpace(p.Missing(a)) == "") {
				t.Errorf("%s ability %b: has %t, sentence %q; want a sentence exactly when it is off", p, a, p.Abilities().Has(a), p.Missing(a))
			}
		}
	}
}
