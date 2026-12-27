//go:build !linux && !windows

package worker

import "golang.org/x/sys/unix"

// omp's daemon takes a flock on macOS and the BSDs, which keep it on one list with fcntl locks, so F_GETLK sees it.
const daemonLockQuery = unix.F_GETLK
