//go:build !linux && !windows

package codexagent

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// openThread is the thread the process pid or one it started holds the session file of, "" before its first message. Without
// /proc, ps names the tree and lsof its open files.
func openThread(pid int, every bool, held *openings) (thread, rollout string, paths []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-axo", "pid=,ppid=").Output()
	if err != nil {
		return "", "", nil
	}
	children := map[string][]string{}
	for line := range strings.Lines(string(out)) {
		if f := strings.Fields(line); len(f) == 2 {
			children[f[1]] = append(children[f[1]], f[0])
		}
	}
	tree := []string{strconv.Itoa(pid)}
	for i := 0; i < len(tree); i++ {
		tree = append(tree, children[tree[i]]...)
	}
	// lsof exits 1 when one of the processes has ended, with the others' files listed. -n and -P keep it from looking up the
	// names of Codex's connections.
	out, _ = exec.CommandContext(ctx, "lsof", "-n", "-P", "-Fpn", "-p", strings.Join(tree, ",")).Output()
	open := map[string][]string{}
	id := ""
	for line := range strings.Lines(string(out)) {
		line = strings.TrimRight(line, "\n")
		if p, ok := strings.CutPrefix(line, "p"); ok {
			id = p
		} else if path, ok := strings.CutPrefix(line, "n"); ok && isRollout(path) {
			open[id] = append(open[id], path)
		}
	}
	files := func(id string) []string { return open[id] }
	thread, rollout = nearestThread(strconv.Itoa(pid), children, files, held)
	if every {
		paths = everyOpen(strconv.Itoa(pid), children, files)
	}
	return thread, rollout, paths
}
