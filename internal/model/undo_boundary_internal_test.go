package model

import (
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestUndoBoundaryListsEveryCmd lists each Cmd, except the UICmds (which never clear the Undo history), and whether emitting it
// clears the history, so a new Cmd must be classified here. Cmds whose boundary depends on a field are listed with their zero value.
func TestUndoBoundaryListsEveryCmd(t *testing.T) {
	table := []struct {
		cmd    Cmd
		clears bool
	}{
		{AbandonLocalRun{}, false},
		{ArchiveJobCmd{}, true},
		{ArchiveWorkflow{}, true},
		{AttachFile{}, true},
		{BindProject{}, false},
		{BrowseFederationHubs{}, false},
		{ChangeRecurrenceCmd{}, true},
		{ClearAgentAttention{}, false},
		{ClearAgentAddress{}, false},
		{PublishAgentRecord{}, false},
		{ForgetAgentRecord{}, false},
		{ReconcileAgents{}, false},
		{ReadDaemonUID{}, false},
		{HoldAgentClears{}, false},
		{ConfirmExits{}, false},
		{LoadRemoteAgents{}, false},
		{LoadAgentTarget{}, false},
		{ClearAttention{}, true},
		{CloseAgent{}, false},
		{StopAgent{}, false},
		{InterruptAgent{}, false},
		{CloseIssueCmd{}, false},
		{CreateIssueCmd{}, true},
		{CreateProject{}, false},
		{CreateRecurrenceCmd{}, true},
		{CreateTokenCmd{}, true},
		{DeleteIssueCmd{}, false},
		{DeleteView{}, false},
		{UnlinkAttachment{}, true},
		{EnrollFederation{}, true},
		{FocusAgent{}, false},
		{LeaveFederation{}, true},
		{LoadAttention{}, false},
		{LoadAuthCapabilities{}, false},
		{LoadCredentials{}, false},
		{LoadDaemons{}, false},
		{LoadConfigFiles{}, false},
		{LoadDocbankProbe{}, false},
		{LoadEmbeddingsStatus{}, false},
		{CheckVersions{}, false},
		{ShowWhatsNew{}, false},
		{TurnOnEmbeddings{}, false},
		{LoadDetail{}, false},
		{LoadFederation{}, false},
		{LoadFederationHubProjects{}, false},
		{LoadFederationHubs{}, false},
		{LoadFieldLabels{}, false},
		{LoadJobs{}, false},
		{LoadDispatch{}, false},
		{LoadJobWorkflows{}, false},
		{LoadLocalRun{}, false},
		{LoadProject{}, false},
		{LoadRecurTarget{}, false},
		{LoadTeamKids{}, false},
		{ResolveComment{}, false},
		{ReadFolderSnapshot{}, false},
		{LoadRuns{}, false},
		{LoadRunStats{}, false},
		{ValidateJob{}, false},
		{LoadViews{}, false},
		{LoadWorker{}, false},
		{LoadWorkerPickers{}, false},
		{LoadWorkerSetup{}, false},
		{LoadWorkflows{}, false},
		{LookupDeleted{}, false},
		{LookupSearchID{}, false},
		{MoveBoardCardCmd{}, true},
		{MoveToProjectCmd{}, true},
		{MigrateAttachments{}, true},
		{OpenAgent{}, false},
		{OpenAttachment{}, false},
		{OpenIssue{}, false},
		{OpenRunSession{}, false},
		{PruneAgents{}, false},
		{RaiseAgentAttention{}, false},
		{ReadAgentIssue{}, false},
		{ReadSweepComments{}, false},
		{ReadAgentSessions{}, false},
		{ReadIssueWorktree{}, false},
		{RemoveIssueWorktree{}, false},
		{WaitAgentSessions{}, false},
		{WaitToast{}, false},
		{WaitAttention{}, false},
		{HandOffAgent{}, false},
		{ReadSnapshot{}, false},
		{ReadWorkflowText{}, false},
		{RefreshAgents{}, false},
		{ReopenIssueCmd{}, false},
		{RestoreIssueCmd{}, true},
		{RestoreJobCmd{}, true},
		{RestoreWorkflow{}, true},
		{ResumeJob{}, false},
		{ResumeLocalRun{}, false},
		{RevokeTokenCmd{}, true},
		{RunJobNow{}, false},
		{RequestJobRun{}, false},
		{RequestRunCancel{}, false},
		{ReapRun{}, false},
		{SaveAgentConfig{}, false},
		{SwitchDocbank{}, false},
		{RestartKataDaemon{}, false},
		{SaveAgentStates{}, false},
		{SaveDraft{}, false},
		{SaveFilters{}, false},
		{LoadSeen{}, false},
		{SaveSeen{}, false},
		{SaveJobCmd{}, true},
		{SaveView{}, false},
		{SaveWorkerEdit{}, false},
		{SaveWorkerSetup{}, false},
		{SaveWorkflow{}, true},
		{SendAgentBack{}, false},
		{SendAgentMessage{}, true},
		{SetAgentOpen{}, false},
		{SetDatesCmd{}, false},
		{SetFederationSpokeName{}, true},
		{SetWorkerSupervision{}, false},
		{SearchByMeaning{}, false},
		{ShowRun{}, false},
		{StartAgent{}, false},
		{StopRecurrenceCmd{}, true},
		{StartTeam{}, false},
		{DriveTeams{}, false},
		{SetTeamPaused{}, false},
		{StartCrunch{}, false},
		{AnswerCrunch{}, false},
		{LoadCrunch{}, false},
		{SetCrunchState{}, false},
		{PreviewCrunch{}, false},
		{DriveCrunch{}, false},
		{CrunchLeadCall{}, false},
		{StopWorker{}, false},
		{Subscribe{}, false},
		{SwitchDaemon{}, false},
		{SaveDaemonCmd{}, false},
		{RemoveDaemonCmd{}, false},
		{UndoChange{}, false},
		{WakeAt{}, false},
		{WriteField{}, false},
	}
	listed := map[string]bool{}
	for _, row := range table {
		name := reflect.TypeOf(row.cmd).Name()
		listed[name] = true
		if _, clears := undoBoundary(row.cmd); clears != row.clears {
			t.Errorf("%s clears the Undo history = %v, want %v", name, clears, row.clears)
		}
	}
	for _, cmd := range []UICmd{Scroll{}, RevealActivityTab{}, RevealCrunchPreview{}, OpenDraftEditor{}, CloseSelectMenu{}} {
		if _, clears := undoBoundary(cmd); clears {
			t.Errorf("%T clears the Undo history", cmd)
		}
	}
	declared := cmdTypeNames(t)
	for _, name := range declared {
		if !listed[name] {
			t.Errorf("Cmd %s is not in the table: decide whether it keeps or clears the Undo history", name)
		}
	}
	for name := range listed {
		if !slices.Contains(declared, name) {
			t.Errorf("table lists %s, which is not a Cmd", name)
		}
	}
}

// cmdTypeNames are the named types of this package that implement Cmd, found by type-checking the package's non-test files.
func cmdTypeNames(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, e := range entries {
		if name := e.Name(); strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			f, err := parser.ParseFile(fset, filepath.Join(".", name), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
	}
	// The source importer reads go/build.Default and offers no way to pass a context; without a C compiler cgo files would fail to type-check,
	// and a -trimpath test binary has no GOROOT of its own to find the standard library in.
	cgo, goroot := build.Default.CgoEnabled, build.Default.GOROOT
	build.Default.CgoEnabled = false
	if goroot == "" {
		out, err := exec.Command("go", "env", "GOROOT").Output()
		if err != nil {
			t.Fatal(err)
		}
		build.Default.GOROOT = strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { build.Default.CgoEnabled, build.Default.GOROOT = cgo, goroot })
	conf := types.Config{Importer: importer.ForCompiler(fset, "source", nil)}
	pkg, err := conf.Check("model", fset, files, nil)
	if err != nil {
		t.Fatal(err)
	}
	cmd, ok := pkg.Scope().Lookup("Cmd").Type().Underlying().(*types.Interface)
	if !ok {
		t.Fatal("Cmd is not an interface")
	}
	ui := pkg.Scope().Lookup("UICmd").Type().Underlying().(*types.Interface)
	var names []string
	for _, name := range pkg.Scope().Names() {
		tn, ok := pkg.Scope().Lookup(name).(*types.TypeName)
		if !ok || tn.Name() == "Cmd" || types.IsInterface(tn.Type()) {
			continue
		}
		if types.Implements(tn.Type(), ui) {
			continue
		}
		if types.Implements(tn.Type(), cmd) || types.Implements(types.NewPointer(tn.Type()), cmd) {
			names = append(names, name)
		}
	}
	return names
}

func TestBoardMoveAndMarkHandledBoundariesSayWhy(t *testing.T) {
	for _, tt := range []struct {
		cmd  Cmd
		want string
	}{
		{MoveBoardCardCmd{}, "moving a Board card cannot be undone"},
		{ClearAttention{}, "marking an Issue handled cannot be undone"},
	} {
		if got, clears := undoBoundary(tt.cmd); !clears || got != tt.want {
			t.Errorf("%T: reason %q (clears %v), want %q", tt.cmd, got, clears, tt.want)
		}
	}
}
