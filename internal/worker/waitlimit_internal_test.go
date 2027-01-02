package worker

import "time"

// EventuallyLimit is how long, in real time, a test waits for something to happen before it fails. Only a failing test
// waits it out, so it is far above what any wait takes: the race detector on a busy machine has needed more than 15 s.
const EventuallyLimit = time.Minute
