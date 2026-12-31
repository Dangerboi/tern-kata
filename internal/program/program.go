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
type Abilities uint16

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
	// OwnSubagents is that a Crunch's lead can prepare and work Issues with subagents of its own.
	OwnSubagents
	// AsksQuestions is that the agent has a question tool a Crunch's lead can ask the person with.
	AsksQuestions
	// TimesQuestions is that the question tool closes its form by itself, so an unanswered question never holds up the lead.
	TimesQuestions
	// RestoresCrunch is that a Crunch's lead is told the run's state after a compaction.
	RestoresCrunch
)

// crunchPoints are the abilities a Crunch's lead may lack without the run being refused, in the order they are told.
var crunchPoints = []Abilities{OwnSubagents, AsksQuestions, TimesQuestions, RestoresCrunch}

// CrunchNotes are the sentences on what a Crunch led by p works without, none for omp.
func CrunchNotes(p Program) []string {
	var notes []string
	for _, point := range crunchPoints {
		// The time limit is that of a question tool.
		if point == TimesQuestions && !p.Abilities().Has(AsksQuestions) {
			continue
		}
		if sentence := p.Missing(point); sentence != "" {
			notes = append(notes, sentence)
		}
	}
	return notes
}

// TrustNote warns that a full agent of program p, which the run opens in the background in a worktree just made, may first
// ask whether the folder is trusted; "" for omp.
func TrustNote(p Program) string {
	name := map[Program]string{Claude: "Claude Code", Pi: "pi", Codex: "Codex"}[p]
	if name == "" {
		return ""
	}
	note := name + " may ask on its first start in a folder whether you trust it: an agent of the run then waits in its terminal until you answer."
	if p == Codex {
		note += " It asks for every new worktree."
	}
	return note
}

// Has reports whether a holds every ability in want.
func (a Abilities) Has(want Abilities) bool { return a&want == want }

// abilities is what each program can do; a program without a row can do none of it.
var abilities = map[Program]Abilities{
	Claude: Messages | Interrupt | Resume | ShowsQuestion | ReportsProviderError | LeadsTeam | LeadsCrunch | OwnSubagents | AsksQuestions | RestoresCrunch,
	Omp: Messages | Interrupt | Resume | ShowsQuestion | ReportsProviderError | LeadsTeam | LeadsCrunch | OwnSubagents | AsksQuestions |
		TimesQuestions | RestoresCrunch,
	Pi: Messages | Interrupt | Resume | ReportsProviderError | LeadsTeam | LeadsCrunch | RestoresCrunch,
}

// Codex cannot listen, so tern-kata delivers to the thread it finds among the agent process's open files. Windows has no such
// list, so Codex has no abilities there.
func init() {
	if runtime.GOOS != "windows" {
		abilities[Codex] = Messages | Interrupt | Resume | ReportsProviderError | LeadsTeam | LeadsCrunch | OwnSubagents
		return
	}
	for _, a := range []Abilities{Messages, Interrupt, Resume, ReportsProviderError, LeadsTeam, LeadsCrunch} {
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
	otherLeadsCrunch          = "Crunch needs omp, Claude Code, pi or Codex: the agent command is none of them, so nothing of a run can reach it."
)

// reasons are the sentences of a program whose lack is its own doing: nothing tern-kata adds later would change it.
var reasons = map[Program]map[Abilities]string{
	Claude: {TimesQuestions: "Claude Code's question form waits without a time limit, so the lead asks only when nothing else can be started; the Crunch page takes answers meanwhile."},
	Codex: {
		ShowsQuestion:  "Codex records no open question or approval anywhere tern-kata can read it.",
		AsksQuestions:  "Codex has no question tool here, so the lead asks in its chat once nothing else can be started; the Crunch page takes answers meanwhile.",
		RestoresCrunch: "Codex tells tern-kata of no compaction, so its lead is told to run `tern-kata crunch-lead state` when it has lost track.",
	},
	Pi: {
		ShowsQuestion: "pi has no question tool of its own, so tern-kata has no question to show.",
		OwnSubagents:  "pi has no subagents, so every Issue gets an agent of its own and the lead explores by itself.",
		AsksQuestions: "pi has no question tool, so the lead asks in its chat once nothing else can be started; the Crunch page takes answers meanwhile.",
	},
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
	LeadsCrunch:          {otherLeadsCrunch, "tern-kata cannot lead a Crunch run with ", " on this system."},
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
