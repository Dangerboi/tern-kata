package data

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// The snapshot names its host, so a window showing panes of several hosts keeps their states apart.
func TestAFolderSnapshotCarriesTheHostsId(t *testing.T) {
	g, dirs := agentGateway(t)
	want, err := ReadHostID(dirs.State)
	if err != nil || want == "" {
		t.Fatalf("host id %q, %v", want, err)
	}
	read := as[model.FolderSnapshotRead](t, run(t, g, model.ReadFolderSnapshot{Workspace: t.TempDir(), Folders: []string{t.TempDir()}}))
	if read.Err != nil || read.Snapshot.HostID != want {
		t.Fatalf("snapshot %+v, %v: want host id %q", read.Snapshot, read.Err, want)
	}
}
