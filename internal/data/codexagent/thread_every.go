//go:build !windows

package codexagent

// everyOpen lists the files held by root and every process below it: a subagent's session file is held by the agent's Codex.
func everyOpen[P comparable](root P, children map[P][]P, open func(P) []string) []string {
	var paths []string
	for level := []P{root}; len(level) > 0; {
		var next []P
		for _, id := range level {
			for _, p := range open(id) {
				if isRollout(p) {
					paths = append(paths, p)
				}
			}
			next = append(next, children[id]...)
		}
		level = next
	}
	return paths
}
