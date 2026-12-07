package data

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/BurntSushi/toml"
	"github.com/Dangerboi/tern-kata/internal/guardedfile"
)

// configFolder is tern-kata's config folder from the gateway's folder hook, which finds the config folder even when the state
// folder cannot be found.
func (g *Gateway) configFolder() (string, error) {
	dirs, err := g.workerDirs()
	if dirs.Config == "" {
		if err == nil {
			err = errors.New("tern-kata's config folder is not known")
		}
		return "", err
	}
	return dirs.Config, nil
}

// updateTables applies change to the file's untyped tables, so a save can write back keys tern-kata doesn't know, and writes
// the result only while the file is still the text that was read. A file another Pane changed meanwhile is read again and
// change applied on top of it, so no save loses another's; a file that keeps changing is refused, saying so. A missing file
// is an empty one and a file that cannot be read or parsed is never written.
func updateTables(path string, change func(file map[string]any)) error {
	return updateTablesIf(path, func(file map[string]any) bool {
		change(file)
		return true
	})
}

// errUnchanged ends an update that has nothing to write.
var errUnchanged = errors.New("nothing to change")

// updateTablesIf is updateTables for a change that says whether it changed the tables: when it did not, the file is left as it
// is (a missing one stays missing).
func updateTablesIf(path string, change func(file map[string]any) bool) error {
	err := guardedfile.Update(path, 0o755, func(token guardedfile.Token) ([]byte, error) {
		file := map[string]any{}
		if _, err := toml.Decode(token.Text(), &file); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if !change(file) {
			return nil, errUnchanged
		}
		var buf bytes.Buffer
		err := toml.NewEncoder(&buf).Encode(file)
		return buf.Bytes(), err
	})
	if errors.Is(err, errUnchanged) {
		return nil
	}
	return err
}
