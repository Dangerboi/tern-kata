package main

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestTeamDriveIsAVerbAndTakesOnlyTheDaemonFlag(t *testing.T) {
	plan, err := PlanLaunch([]string{"team", "drive"}, peerEnv(nil), "test")
	if err != nil || plan.Subcommand != "team" || !plan.Drive || plan.TargetRef != "" {
		t.Fatalf("plan %+v, %v", plan, err)
	}
	plan, err = PlanLaunch([]string{"team", "drive", "--daemon", "other"}, peerEnv(nil), "test")
	if err != nil || !plan.Drive || plan.Daemon != "other" {
		t.Fatalf("plan %+v, %v", plan, err)
	}
	for _, args := range [][]string{{"team", "drive", "demo#aa11"}, {"team", "drive", "--as", "bob"}, {"team", "--daemon", "x", "drive", "demo#aa11"}} {
		if _, err := PlanLaunch(args, peerEnv(nil), "test"); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}

// driveSend answers the commands a drive sends and records them.
type driveSend struct {
	sent   []model.Cmd
	driven model.TeamsDriven
	runs   model.CrunchDriven
}

func (d *driveSend) send(cmd model.Cmd) model.Msg {
	d.sent = append(d.sent, cmd)
	if _, ok := cmd.(model.SwitchDaemon); ok {
		return model.DaemonSwitched{}
	}
	if _, ok := cmd.(model.DriveCrunch); ok {
		return d.runs
	}
	return d.driven
}

func TestTeamDriveDrivesTheCrunchRunsAfterTheTeamsWhateverBecameOfThem(t *testing.T) {
	d := &driveSend{driven: model.TeamsDriven{Started: []model.AgentEntry{{IssueRef: "demo#c1c1"}}, Err: errors.New("teams.json: damaged")},
		runs: model.CrunchDriven{Lines: []string{"Crunch on demo#r1 paused."}}}
	var out bytes.Buffer
	err := runTeamDrive(LaunchPlan{Subcommand: "team", Drive: true}, "/w", d.send, &out)
	if len(d.sent) != 2 || !reflect.DeepEqual(d.sent[1], model.DriveCrunch{Workspace: "/w", Headless: true}) {
		t.Fatalf("sent %+v", d.sent)
	}
	if lines := strings.Split(out.String(), "\n"); len(lines) != 3 || lines[1] != "Crunch on demo#r1 paused." {
		t.Errorf("printed %q", out.String())
	}
	if err == nil || exitStatus(err) != 1 || !strings.Contains(err.Error(), "damaged") {
		t.Errorf("error %v", err)
	}

	d = &driveSend{runs: model.CrunchDriven{Failures: []string{"Cannot end demo#r1."}, Err: errors.New("crunch.json: damaged")}}
	err = runTeamDrive(LaunchPlan{Subcommand: "team", Drive: true}, "/w", d.send, &bytes.Buffer{})
	if err == nil || exitStatus(err) != 1 || strings.Contains(err.Error(), "\n") || !strings.Contains(err.Error(), "demo#r1") || !strings.Contains(err.Error(), "crunch.json") {
		t.Errorf("a failed drive of the runs: %v", err)
	}
}

func TestTeamDriveSendsOneHeadlessDriveFromTheWorkingFolder(t *testing.T) {
	d := &driveSend{driven: model.TeamsDriven{Started: []model.AgentEntry{{IssueRef: "demo#c1c1", Block: "12"}}}}
	var out bytes.Buffer
	if err := runTeamDrive(LaunchPlan{Subcommand: "team", Drive: true}, "/w", d.send, &out); err != nil {
		t.Fatal(err)
	}
	if len(d.sent) != 2 || !reflect.DeepEqual(d.sent[0], model.DriveTeams{Workspace: "/w", Headless: true}) {
		t.Fatalf("sent %+v", d.sent)
	}
	if got := out.String(); !strings.Contains(got, "demo#c1c1") || strings.Count(got, "\n") != 1 {
		t.Fatalf("printed %q, want one line for the agent it started", got)
	}
}

func TestTeamDriveWithNothingToDoPrintsNothing(t *testing.T) {
	var out bytes.Buffer
	if err := runTeamDrive(LaunchPlan{Subcommand: "team", Drive: true}, "/w", (&driveSend{}).send, &out); err != nil || out.Len() != 0 {
		t.Fatalf("%q, %v", out.String(), err)
	}
}

func TestTeamDriveFailuresAreOneErrorLine(t *testing.T) {
	d := &driveSend{driven: model.TeamsDriven{Failures: []string{"Cannot start an agent on demo#c1c1: no tern."}, Err: errors.New("teams.json: damaged")}}
	err := runTeamDrive(LaunchPlan{Subcommand: "team", Drive: true}, "/w", d.send, &bytes.Buffer{})
	var sub subcommandError
	if !errors.As(err, &sub) || strings.Contains(err.Error(), "\n") || !strings.Contains(err.Error(), "no tern") || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("error %v", err)
	}
}

// The host half finds the note by the start of its line, also beside a failure.
func TestTeamDriveSaysItsNoteOnALineOfItsOwnBesideAFailure(t *testing.T) {
	d := &driveSend{driven: model.TeamsDriven{Started: []model.AgentEntry{{IssueRef: "demo#c1c1"}}, Note: "The agent is not awake.", Failures: []string{"Cannot start another."}}}
	var out bytes.Buffer
	err := runTeamDrive(LaunchPlan{Subcommand: "team", Drive: true}, "/w", d.send, &out)
	if lines := strings.Split(out.String(), "\n"); err == nil || len(lines) != 3 || lines[1] != "Note: The agent is not awake." {
		t.Fatalf("printed %q, error %v", out.String(), err)
	}
}

func TestTeamDriveDaemonSwitchesConnectionZeroFirst(t *testing.T) {
	d := &driveSend{}
	if err := runTeamDrive(LaunchPlan{Subcommand: "team", Drive: true, Daemon: "other"}, "/w", d.send, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if len(d.sent) != 3 || d.sent[0] != (model.SwitchDaemon{Workspace: "/w", Name: "other"}) {
		t.Fatalf("sent %+v", d.sent)
	}
	refused := &driveSend{}
	send := func(cmd model.Cmd) model.Msg {
		refused.sent = append(refused.sent, cmd)
		return model.DaemonSwitched{Err: errors.New("no such daemon")}
	}
	if err := runTeamDrive(LaunchPlan{Subcommand: "team", Drive: true, Daemon: "x"}, "/w", send, &bytes.Buffer{}); err == nil || len(refused.sent) != 1 {
		t.Fatalf("error %v after %d sends: a daemon that cannot be reached drives nothing", err, len(refused.sent))
	}
}

// A drive with no team and no agent reaches no daemon: the host half runs it every poll.
func TestTeamDriveWithNothingToDriveContactsNoDaemon(t *testing.T) {
	isolateConfig(t)
	locate := func(context.Context, string) (data.Target, error) {
		t.Error("the kata daemon was asked")
		return data.Target{}, errors.New("not reached")
	}
	var out bytes.Buffer
	plan := LaunchPlan{Subcommand: "team", Drive: true}
	if err := runSubcommand(context.Background(), plan, data.NewGateway(locate), &out); err != nil || out.Len() != 0 {
		t.Fatalf("%q, %v", out.String(), err)
	}
}

// The host half hands its load time to every drive it asks for through the environment, so a drive retires nothing in the minute
// after a load; a shell's drive has none.
func TestTeamDriveReadsTheHostHalfsLoadTimeFromTheEnvironment(t *testing.T) {
	plan, err := PlanLaunch([]string{"team", "drive"}, peerEnv(map[string]string{HostLoadedEnv: "1765800000"}), "test")
	if err != nil || !plan.HostLoadedAt.Equal(time.Unix(1765800000, 0)) {
		t.Fatalf("plan %+v, %v", plan, err)
	}
	if plan, err = PlanLaunch([]string{"team", "drive"}, peerEnv(nil), "test"); err != nil || !plan.HostLoadedAt.IsZero() {
		t.Fatalf("no variable: plan %+v, %v", plan, err)
	}
	for _, bad := range []string{"soon", "-5", "0"} {
		if _, err := PlanLaunch([]string{"team", "drive"}, peerEnv(map[string]string{HostLoadedEnv: bad}), "test"); err == nil {
			t.Errorf("%q was accepted as a load time", bad)
		}
	}
	var sent []model.Cmd
	if _, err := driveTeamsNow("/w", time.Unix(1765800000, 0), func(c model.Cmd) model.Msg { sent = append(sent, c); return model.TeamsDriven{} }); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || !sent[0].(model.DriveTeams).HostLoadedAt.Equal(time.Unix(1765800000, 0)) {
		t.Errorf("sent %+v, want the load time on the drive", sent)
	}
}
