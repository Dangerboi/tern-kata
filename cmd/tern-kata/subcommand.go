package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/model"
)

type subcommandError struct{ error }

func (e subcommandError) Unwrap() error { return e.error }

func runSubcommand(ctx context.Context, plan LaunchPlan, gateway *data.Gateway, out io.Writer) error {
	defer gateway.Close()
	workspace, err := os.Getwd()
	if err != nil {
		return subcommandError{err}
	}
	results := make(chan model.Msg, 1)
	send := func(cmd model.Cmd) model.Msg {
		gateway.Run(ctx, cmd, results)
		return <-results
	}
	if plan.Subcommand == "snapshot" {
		return runSnapshot(plan, workspace, send, out)
	}
	if plan.Subcommand == "start" {
		return runStartCommand(plan, workspace, send, out)
	}
	if plan.Subcommand == "team" && plan.Drive {
		return runTeamDrive(plan, workspace, send, out)
	}
	if plan.Subcommand == "crunch" {
		if plan.Crunch.Project == "" {
			rememberFolder(ctx, workspace)
		} else {
			if workspace, err = gateway.CrunchFolder(workspace, plan.Crunch.Project); err != nil {
				return subcommandError{err}
			}
		}
		status := func(projectID int64) (model.CrunchRun, bool, model.CrunchPlan, error) {
			return gateway.CrunchStatus(ctx, workspace, projectID)
		}
		return runCrunch(plan, workspace, status, send, out)
	}
	if plan.Subcommand == "crunch-lead" {
		return runCrunchLead(plan, workspace, os.Stdin, send, out)
	}
	if plan.Subcommand == "stop" || plan.Subcommand == "worktree" {
		agents, err := gateway.ReadAllAgents()
		if err != nil {
			return subcommandError{err}
		}
		if plan.Subcommand == "worktree" {
			return runWorktree(plan, workspace, agents, send, out)
		}
		plan.ReachedDaemon = reachedDaemon(ctx, gateway, workspace)
		return runStop(plan, workspace, agents, send, out)
	}
	if plan.Subcommand == "team" {
		return runTeamCommand(plan, workspace, reachedDaemon(ctx, gateway, workspace), gateway.ReadTeamFiles, time.Now(), send, out)
	}
	if plan.Subcommand == "message" {
		// --daemon makes the named daemon this command's: the switch is on connection 0, which the writes below are asked on.
		if err := switchDaemon(plan, workspace, send); err != nil {
			return err
		}
	}
	plan.ReachedDaemon = reachedDaemon(ctx, gateway, workspace)
	if plan.Subcommand == "agents" || plan.Subcommand == "message" {
		running, err := gateway.ReadRunningAgents()
		if err != nil {
			return subcommandError{err}
		}
		if plan.Subcommand == "agents" {
			plan.Pending, _ = gateway.ReadPendingWrites()
			return runAgents(plan, workspace, running, send, out)
		}
		return runMessage(plan, workspace, running, send, out)
	}
	if plan.Subcommand == "views" {
		return runViews(plan, workspace, gateway.ViewsStore, send, out)
	}
	if plan.Subcommand == "recur" {
		return runRecur(plan, workspace, send, out)
	}
	if plan.Subcommand == "migrate-attachments" {
		migrated := send(model.MigrateAttachments{Workspace: workspace, Actor: plan.Actor}).(model.AttachmentsMigrated)
		if migrated.Err != nil && len(migrated.Moved) == 0 && len(migrated.Left) == 0 {
			return subcommandError{migrated.Err}
		}
		if _, err := fmt.Fprintln(out, migrated.Report()); err != nil {
			return err
		}
		if migrated.Err != nil {
			return subcommandError{migrated.Err}
		}
		return nil
	}
	return subcommandError{fmt.Errorf("unknown subcommand %q", plan.Subcommand)}
}

// reachedDaemon asks the gateway, once and when first called, for the uid of the daemon workspace reaches ("" when unknown). A short
// id's read carries the uid already, so a command that reads one connects for it no more than it must.
func reachedDaemon(ctx context.Context, gateway *data.Gateway, workspace string) func() string {
	return sync.OnceValue(func() string {
		uid, _ := gateway.CurrentDaemon(ctx, workspace)
		return uid
	})
}

// switchDaemon makes plan.Daemon, when named, this command's daemon: the switch is on connection 0, which the commands after it are asked on.
func switchDaemon(plan LaunchPlan, workspace string, send func(model.Cmd) model.Msg) error {
	if plan.Daemon == "" {
		return nil
	}
	switched, ok := send(model.SwitchDaemon{Workspace: workspace, Name: plan.Daemon}).(model.DaemonSwitched)
	if !ok || switched.Err != nil {
		return subcommandError{fmt.Errorf("daemon %q: %w", plan.Daemon, cmp.Or(switched.Err, errors.New("the switch was not answered")))}
	}
	return nil
}

// runRecur is `recur`: print the schedule, make or change it from the flags, or stop it, through the commands the Recurrence
// card sends. The flags are read into terms before anything is written, so a refusal sends nothing.
func runRecur(plan LaunchPlan, workspace string, send func(model.Cmd) model.Msg, out io.Writer) error {
	load := func() (model.RecurTarget, error) {
		target := send(model.LoadRecurTarget{Workspace: workspace, Ref: plan.TargetRef}).(model.RecurTarget)
		return target, target.Err
	}
	say := func(line string) error {
		_, err := fmt.Fprintln(out, line)
		return err
	}
	movedMeanwhile := func(target model.RecurTarget, changed model.Recurrence) error {
		if err := say(target.WithRecurrence(changed).Report()); err != nil {
			return err
		}
		return subcommandError{model.ErrRecurrenceMovedMeanwhile}
	}
	target, err := load()
	if err != nil {
		return subcommandError{err}
	}
	switch {
	case plan.Stop:
		switch {
		case target.Recurrence == nil:
			return subcommandError{model.NotRecurringError(target.ShortID)}
		case target.Recurring() == nil:
			return subcommandError{model.RecurStoppedError(target.ShortID)}
		}
		stopped := send(model.StopRecurrenceCmd{Workspace: workspace, UID: target.UID, ProjectID: target.ProjectID, Actor: plan.Actor, RecurrenceUID: target.Recurrence.UID, Opened: target.Recurrence.RecurrenceTerms}).(model.RecurrenceResultMsg)
		if stopped.Err != nil {
			return subcommandError{stopped.Err}
		}
		if stopped.Changed != nil {
			return movedMeanwhile(target, *stopped.Changed)
		}
		return say(target.StopReport())
	case len(plan.RecurFlags) == 0:
		return say(target.Report())
	}
	if target.Recurrence != nil && target.Recurring() == nil {
		return subcommandError{model.RecurStoppedError(target.ShortID)}
	}
	terms, err := target.Terms(plan.RecurFlags)
	if err != nil {
		return subcommandError{err}
	}
	var written model.RecurrenceResultMsg
	if current := target.Recurring(); current != nil {
		written = send(model.ChangeRecurrenceCmd{Workspace: workspace, UID: target.UID, ProjectID: target.ProjectID, Actor: plan.Actor,
			RecurrenceUID: current.UID, RecurrenceTerms: terms, Opened: current.RecurrenceTerms}).(model.RecurrenceResultMsg)
	} else {
		written = send(model.CreateRecurrenceCmd{Workspace: workspace, UID: target.UID, ProjectID: target.ProjectID, Actor: plan.Actor, RecurrenceTerms: terms}).(model.RecurrenceResultMsg)
	}
	if written.Err != nil {
		return subcommandError{written.Err}
	}
	if written.Changed != nil {
		return movedMeanwhile(target, *written.Changed)
	}
	// Said once the write landed: a refused save must not read as if the stored Local zone was replaced.
	if note := target.ZoneNote(plan.RecurFlags); note != "" {
		if err := say(note); err != nil {
			return err
		}
	}
	target, err = load()
	if err != nil {
		return subcommandError{err}
	}
	return say(target.Report())
}

// runSnapshot is `snapshot --json`: the Bindings of the folders named (the working directory when none is) and the ready Issues
// of the Projects they name, as one JSON document. A daemon that cannot be read fails the command and prints nothing.
func runSnapshot(plan LaunchPlan, workspace string, send func(model.Cmd) model.Msg, out io.Writer) error {
	folders := plan.Operands
	if len(folders) == 0 {
		folders = []string{workspace}
	}
	read := send(model.ReadFolderSnapshot{Workspace: workspace, Folders: folders}).(model.FolderSnapshotRead)
	if read.Err != nil {
		return subcommandError{fmt.Errorf("snapshot: %w", read.Err)}
	}
	encoded, err := json.Marshal(read.Snapshot)
	if err != nil {
		return subcommandError{err}
	}
	_, err = fmt.Fprintln(out, string(encoded))
	return err
}
