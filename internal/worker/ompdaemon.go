package worker

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ompDaemonPrefix starts the name of the folder ownDaemonEnv makes for an attempt's omp daemon.
const ompDaemonPrefix = "omp-daemon-"

// dropDaemonDirs removes the daemon folders in one attempt folder whose daemon is gone: omp saves what a unit was started
// with, the run's secrets included, in the folder's daemon.db, and no later daemon opens the folder to drop it. live is
// whether a folder stays because its daemon still runs, or may. Only real folders inside a real folder are touched.
func dropDaemonDirs(attempt string) (live bool, err error) {
	if info, lerr := os.Lstat(attempt); lerr != nil || !info.IsDir() {
		return false, nil
	}
	entries, err := os.ReadDir(attempt)
	if err != nil {
		return true, err
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), ompDaemonPrefix) { // IsDir is false for a link
			continue
		}
		dir := filepath.Join(attempt, e.Name())
		gone, perr := daemonGone(dir)
		if gone {
			perr = os.RemoveAll(dir)
		}
		live = live || !gone || perr != nil
		err = errors.Join(err, perr)
	}
	return live, err
}

// dropRunDaemonDirs is dropDaemonDirs for every attempt folder of a run: its own and each workflow step's under steps.
func dropRunDaemonDirs(run string) (live bool, err error) {
	live, err = dropDaemonDirs(run)
	steps := filepath.Join(run, "steps")
	if info, lerr := os.Lstat(steps); lerr != nil || !info.IsDir() {
		return live, err
	}
	entries, serr := os.ReadDir(steps)
	if serr != nil {
		return true, errors.Join(err, serr)
	}
	for _, e := range entries {
		if e.IsDir() {
			l, derr := dropDaemonDirs(filepath.Join(steps, e.Name()))
			live, err = live || l, errors.Join(err, derr)
		}
	}
	return live, err
}
