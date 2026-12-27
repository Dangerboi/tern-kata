package worker

import "golang.org/x/sys/unix"

// omp's daemon locks an open file description on Linux (F_OFD_SETLK).
const daemonLockQuery = unix.F_OFD_GETLK
