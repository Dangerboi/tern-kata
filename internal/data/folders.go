package data

import (
	"os"
	"path/filepath"

	"github.com/Dangerboi/tern-kata/internal/guardedfile"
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

// knownFolder is the folder folders.json holds for the Project, "" when there is none that is still the Project's.
func knownFolder(state, project string) string {
	doc, err := readJSONDoc[foldersDoc](filepath.Join(state, FoldersFile))
	if dir := doc.Folders[project]; err == nil && boundTo(dir, project) {
		return dir
	}
	return ""
}

// RememberFolder notes the folder that workspace's Project is in, for a later command that names the Project from elsewhere. Only a
// repository with its git directory in it, or a folder without git, is noted: a linked worktree, an ovnfs checkout and the like keep
// theirs elsewhere and are often made for one piece of work, so a Project that lives in one is named in agent.toml. A folder that
// still serves is kept.
func RememberFolder(state, workspace string) error {
	project, root, err := ResolveBinding(workspace)
	if err != nil || project == "" {
		return err
	}
	_, repository, err := discoverProjectRoots(workspace)
	if err != nil {
		return err
	}
	if repository != "" {
		if git, err := os.Stat(filepath.Join(repository, ".git")); err != nil || !git.IsDir() {
			return err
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
