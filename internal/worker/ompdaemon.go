package worker

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ompDaemonPrefix starts the name of the folder ownDaemonEnv makes for an agent's omp daemon.
const ompDaemonPrefix = "omp-daemon-"

// ompDaemonHeld is whether an omp daemon of a run still holds its lock, in the run's own folder or a workflow step's.
// A state that cannot be read is an error, and counts as held.
func ompDaemonHeld(run string) (bool, error) {
	attempts := []string{run}
	steps, err := os.ReadDir(filepath.Join(run, "steps"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return true, err
	}
	for _, s := range steps {
		if s.IsDir() {
			attempts = append(attempts, filepath.Join(run, "steps", s.Name()))
		}
	}
	for _, attempt := range attempts {
		entries, err := os.ReadDir(attempt)
		if err != nil {
			return true, err
		}
		for _, e := range entries {
			if !e.IsDir() || !strings.HasPrefix(e.Name(), ompDaemonPrefix) {
				continue
			}
			if held, err := daemonLockHeld(filepath.Join(attempt, e.Name(), "daemon.lock")); held || err != nil {
				return true, err
			}
		}
	}
	return false, nil
}
