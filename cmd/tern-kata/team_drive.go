package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// driveTeamsNow is one drive of no Pane: it ends the teams whose coordinator closed, retires the agents whose block Tern no longer
// lists for good (a block missing is retired by the first drive HeadlessRetireAfter after the one that missed it, never within that
// long of hostLoadedAt, the host half's load, which only its polls pass; a drive without it marks and clears but retires nothing), and starts the next child of every team its recorded actor owns, in the checkout agent.toml or worker.toml names. The
// host half asks for it through `team drive` every poll, and `team start` and `team resume` call it right after their write, so the
// first child starts at once. With no team and no agent it reaches no daemon and asks Tern nothing.
func driveTeamsNow(workspace string, hostLoadedAt time.Time, send func(model.Cmd) model.Msg) (model.TeamsDriven, error) {
	driven, ok := send(model.DriveTeams{Workspace: workspace, Headless: true, HostLoadedAt: hostLoadedAt}).(model.TeamsDriven)
	if !ok {
		return model.TeamsDriven{}, errors.New("the drive was not answered")
	}
	var failures []string
	failures = append(failures, driven.Failures...)
	if driven.Err != nil {
		failures = append(failures, model.Cannot("drive", "the teams", driven.Err))
	}
	if len(failures) > 0 {
		return driven, subcommandError{errors.New(strings.Join(failures, " "))}
	}
	return driven, nil
}

// driveReport is what a drive did, one line each, for a person who ran it. The host half logs the line that starts with "Note: "
// (teamdrive.luau).
func driveReport(driven model.TeamsDriven) []string {
	var lines []string
	for _, e := range driven.Started {
		lines = append(lines, fmt.Sprintf("Started an agent on %s for its team.", e.IssueRef))
	}
	if driven.Note != "" {
		lines = append(lines, "Note: "+driven.Note)
	}
	return lines
}

// driveCrunchNow is one drive of the Crunch runs with no Pane, its answer and what went wrong in it.
func driveCrunchNow(workspace string, hostLoadedAt time.Time, send func(model.Cmd) model.Msg) (model.CrunchDriven, []string) {
	driven, ok := send(model.DriveCrunch{Workspace: workspace, Headless: true, HostLoadedAt: hostLoadedAt}).(model.CrunchDriven)
	if !ok {
		return model.CrunchDriven{}, []string{"The drive of the Crunch runs was not answered."}
	}
	var failures []string
	failures = append(failures, driven.Failures...)
	if driven.Err != nil {
		failures = append(failures, model.Cannot("drive", "the Crunch runs", driven.Err))
	}
	return driven, failures
}

// runTeamDrive is `team drive`: one drive of no Pane of the teams (driveTeamsNow) and then of the Crunch runs, whatever became of
// the first, the --daemon switch before both. It prints one line per agent it started and per run that paused or ended, a "Note: "
// line for what went wrong beside it, and nothing when there was nothing to do; a failure is one error line and exit status 1,
// which the host half logs once.
func runTeamDrive(plan LaunchPlan, workspace string, send func(model.Cmd) model.Msg, out io.Writer) error {
	if err := switchDaemon(plan, workspace, send); err != nil {
		return err
	}
	driven, teamErr := driveTeamsNow(workspace, plan.HostLoadedAt, send)
	lines := driveReport(driven)
	runs, failures := driveCrunchNow(workspace, plan.HostLoadedAt, send)
	for _, line := range append(lines, runs.Lines...) {
		if _, err := fmt.Fprintln(out, line); err != nil {
			return err
		}
	}
	if len(failures) == 0 {
		return teamErr
	}
	if teamErr != nil {
		failures = append([]string{teamErr.Error()}, failures...)
	}
	return subcommandError{errors.New(strings.Join(failures, " "))}
}
