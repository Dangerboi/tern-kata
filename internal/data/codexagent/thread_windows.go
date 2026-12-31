package codexagent

// openThread finds nothing: Windows has no list of a process's open files to read, which is why Codex has no abilities there.
func openThread(int, bool, *openings) (thread, rollout string, open []string) { return "", "", nil }
