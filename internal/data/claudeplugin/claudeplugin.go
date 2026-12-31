// Package claudeplugin holds tern-kata's plugin for a Claude Code agent it started (a mod: its hooks module runs in Claude
// Code's process). The plugin is passed per agent with --plugin-dir, so the person's own Claude Code settings stay as they are.
// Its message rules are the omp extension's own (ompext.Follow): a plugin may import only its own files, so they are written
// into it.
package claudeplugin

import (
	"embed"
	"io/fs"
	"path/filepath"

	"github.com/Dangerboi/tern-kata/internal/data/ompext"
)

//go:embed all:plugin
var files embed.FS

const root = "plugin"

// Install puts the plugin in folder and returns the plugin's absolute path, for --plugin-dir.
func Install(folder string) (string, error) {
	dir, err := filepath.Abs(filepath.Join(folder, root))
	if err != nil {
		return "", err
	}
	// follow.ts goes first: the hooks module must never stand without it.
	if err := ompext.WriteChanged(filepath.Join(dir, "hooks", ompext.FollowFileName), ompext.Follow); err != nil {
		return "", err
	}
	err = fs.WalkDir(files, root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := files.ReadFile(name)
		if err != nil {
			return err
		}
		return ompext.WriteChanged(filepath.Join(folder, filepath.FromSlash(name)), data)
	})
	return dir, err
}
