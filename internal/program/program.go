// Package program names the agent programs tern-kata knows by the command that starts them, and says what tern-kata can do with
// each. Every question that was "is this omp?" asks for one ability here, so a program gains it by one row of the abilities
// table and its adapter in internal/data.
package program

import (
	"path/filepath"
	"runtime"
	"strings"
)

// Program is an agent program. The words are stored in agents.json and in Agent records.
type Program string

const (
	Omp    Program = "omp"
	Claude Program = "claude"
	Pi     Program = "pi"
	Codex  Program = "codex"
	// Other is every program tern-kata does not know.
	Other Program = "other"
)

// Of is the program command starts, told by the base name of its first word without the extension. No other word is looked at: an
// env prefix or a wrapper script is Other, because tern-kata cannot tell what it runs or whether flags added to its command
// line reach that.
func Of(command []string) Program {
	if len(command) == 0 {
		return Other
	}
	base := filepath.Base(command[0])
	switch p := Program(strings.TrimSuffix(base, filepath.Ext(base))); p {
	case Omp, Claude, Pi, Codex:
		return p
	}
	return Other
}

// Abilities is a set of the things tern-kata can do with an agent of a program.
type Abilities uint8

const (
	// Messages is that the messages written to the agent reach it, so it has an Agent address.
	Messages Abilities = 1 << iota
	// Interrupt ends the agent's current turn and keeps its session.
	Interrupt
	// Resume continues an ended session.
	Resume
	// ShowsQuestion is that the question the agent waits on can be read.
	ShowsQuestion
	// ReportsProviderError is that a refusal by the model provider, a usage limit or a login, reaches tern-kata.
	ReportsProviderError
	// LeadsTeam is that the agent can be the coordinator or a child of a team.
	LeadsTeam
	// LeadsCrunch is that the agent can lead a Crunch run.
	LeadsCrunch
)

// Has reports whether a holds every ability in want.
func (a Abilities) Has(want Abilities) bool { return a&want == want }

// abilities is what each program can do; a program without a row can do none of it.
var abilities = map[Program]Abilities{
	Claude: Messages | Interrupt | Resume | ShowsQuestion | ReportsProviderError | LeadsTeam,
	Omp:    Messages | Interrupt | Resume | ShowsQuestion | ReportsProviderError | LeadsTeam | LeadsCrunch,
	Pi:     Messages | Interrupt | Resume | ReportsProviderError | LeadsTeam,
}

// Codex cannot listen, so tern-kata delivers to the thread it finds among the agent process's open files. Windows has no such
// list, so Codex has no abilities there.
func init() {
	if runtime.GOOS != "windows" {
		abilities[Codex] = Messages | Interrupt | Resume | ReportsProviderError | LeadsTeam
		return
	}
	for _, a := range []Abilities{Messages, Interrupt, Resume, ReportsProviderError, LeadsTeam} {
		reasons[Codex][a] = CodexOnWindows
	}
}

func (p Program) Abilities() Abilities { return abilities[p] }

// CodexOnWindows is why a Codex agent started on Windows has no abilities.
const CodexOnWindows = "tern-kata cannot do that for a Codex agent on Windows, where it cannot find Codex's session."

// Why an ability is off for a program tern-kata does not know.
const (
	OtherMessages             = "The agent is not omp; messages reach only omp agents, through tern-kata's extension."
	OtherInterrupt            = "Interrupt reaches only omp agents; that agent is not omp."
	otherResume               = "Resume reaches only omp agents; that agent is not omp."
	otherShowsQuestion        = "Only an omp agent's question can be read; that agent is not omp."
	otherReportsProviderError = "Only an omp agent reports a provider error; that agent is not omp."
	otherLeadsTeam            = "A team needs an omp agent: the agent command is not omp, so no extension loads."
	otherLeadsCrunch          = "Crunch needs an omp agent: the agent command is not omp, so no extension loads."
)

// reasons are the sentences of a program whose lack is its own doing: nothing tern-kata adds later would change it.
var reasons = map[Program]map[Abilities]string{
	Codex: {ShowsQuestion: "Codex records no open question or approval anywhere tern-kata can read it."},
	Pi:    {ShowsQuestion: "pi has no question tool of its own, so tern-kata has no question to show."},
}

// names is how a person knows each program that has sentences of its own.
var names = map[Program]string{Claude: "Claude Code", Pi: "pi", Codex: "Codex"}

// missing is one ability's sentences: other for a program tern-kata does not know, named (before and after the program's name)
// for one it does.
var missing = map[Abilities]struct{ other, before, after string }{
	Messages:             {OtherMessages, "The agent is ", ", not omp; tern-kata cannot send it messages yet."},
	Interrupt:            {OtherInterrupt, "The agent is ", ", not omp; tern-kata cannot interrupt it yet."},
	Resume:               {otherResume, "The agent is ", ", not omp; tern-kata cannot resume it yet."},
	ShowsQuestion:        {otherShowsQuestion, "The agent is ", ", not omp; tern-kata cannot read its question yet."},
	ReportsProviderError: {otherReportsProviderError, "The agent is ", ", not omp; tern-kata cannot hear of its provider errors yet."},
	LeadsTeam:            {otherLeadsTeam, "tern-kata cannot make a team of ", " agents yet: the agent command is not omp."},
	LeadsCrunch:          {otherLeadsCrunch, "tern-kata cannot lead a Crunch run with ", " yet: the agent command is not omp."},
}

// Missing is the sentence that tells a person why p lacks the one ability want, "" when p has it.
func (p Program) Missing(want Abilities) string {
	if p.Abilities().Has(want) {
		return ""
	}
	if reason := reasons[p][want]; reason != "" {
		return reason
	}
	s := missing[want]
	if name := names[p]; name != "" {
		return s.before + name + s.after
	}
	return s.other
}
