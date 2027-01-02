package data

import (
	"context"
	"os"
	"path/filepath"

	"github.com/Dangerboi/tern-kata/internal/guardedfile"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

// FoldersFile is in the state folder and holds, by Project name, a folder on this host that is bound to the Project: kata knows a
// Project's git remote, not where its code is. An entry is only a hint, and counts while its folder is still bound to the Project.
const FoldersFile = "folders.json"

type foldersDoc struct {
	Folders map[string]string `json:"folders"`
}

// boundTo says dir is there and bound to the Project.
func boundTo(dir, project string) bool {
	if dir == "" || project == "" {
		return false
	}
	bound, _, err := ResolveBinding(dir)
	return err == nil && bound == project
}

func isCheckout(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// knownFolder is the folder folders.json holds for the Project, "" when there is none that is still the Project's.
func knownFolder(state, project string) string {
	doc, err := readJSONDoc[foldersDoc](filepath.Join(state, FoldersFile))
	if dir := doc.Folders[project]; err == nil && boundTo(dir, project) {
		return dir
	}
	return ""
}

// RememberFolder notes the folder that workspace's Project is in, for a later command that names the Project from elsewhere. A
// linked worktree counts as its main checkout, and a folder that still serves is kept, so that a copy made for one piece of work
// does not take its place. A folder without a Project is not noted.
func RememberFolder(ctx context.Context, state, workspace string) error {
	project, root, err := ResolveBinding(workspace)
	if err != nil || project == "" {
		return err
	}
	if main, err := PrimaryCheckoutRoot(ctx, workspace); err == nil {
		_, own, _ := discoverProjectRoots(workspace)
		switch {
		case boundTo(main, project):
			root = main
		case own != "" && !worktree.SamePath(main, own) && isCheckout(main):
			return nil // a linked worktree whose main checkout is not the Project's; a bare repository has none
		}
	}
	if knownFolder(state, project) != "" {
		return nil
	}
	path := filepath.Join(state, FoldersFile)
	return updateJSONDoc(path, func(token guardedfile.Token) (foldersDoc, error) {
		// A file that does not read is begun again: it holds hints only.
		doc, _ := jsonDoc[foldersDoc](path, token)
		if doc.Folders == nil {
			doc.Folders = map[string]string{}
		}
		// Another Pane may have noted one since the look above.
		if !boundTo(doc.Folders[project], project) {
			doc.Folders[project] = root
		}
		return doc, nil
	})
}
