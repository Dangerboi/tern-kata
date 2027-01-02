package data

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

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

// mainCheckout is the main checkout of the repository that gitRoot is a checkout of, "" when it has none because it is bare. git lists
// it first.
func mainCheckout(ctx context.Context, gitRoot string) (string, error) {
	out, err := projectGit.Output(ctx, gitRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n\n")
	path, rest, _ := strings.Cut(first, "\n")
	if slices.Contains(strings.Split(rest, "\n"), "bare") {
		return "", nil
	}
	return filepath.FromSlash(strings.TrimPrefix(path, "worktree ")), nil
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
// linked worktree counts as its main checkout, and is not noted when that one is not the Project's; a worktree of a bare repository
// has none and counts as itself. A folder that still serves is kept, so that a copy made for one piece of work does not take its place. A folder without a Project is not noted.
func RememberFolder(ctx context.Context, state, workspace string) error {
	project, root, err := ResolveBinding(workspace)
	if err != nil || project == "" {
		return err
	}
	_, own, err := discoverProjectRoots(workspace)
	if err != nil {
		return err
	}
	if own != "" {
		main, err := mainCheckout(ctx, own)
		switch {
		case err != nil || main == "" || worktree.SamePath(main, own):
		case boundTo(main, project):
			root = main
		default:
			return nil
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
