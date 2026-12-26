package worker

// daemonGone is true: an attempt's daemon is in the run's Job Object, and the worker asks only once the job is proven
// empty or the run has settled. A file of a daemon that still ran could not be removed anyway.
func daemonGone(string) (bool, error) { return true, nil }
