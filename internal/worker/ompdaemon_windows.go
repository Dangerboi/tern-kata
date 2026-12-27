package worker

// daemonLockHeld is false: a run's daemon is in its Job Object and ends with it.
func daemonLockHeld(string) (bool, error) { return false, nil }
