//go:build !linux && !windows

package codexagent

import (
	"context"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// openThread is the thread the process pid or one it started holds the session file of, "" before its first message. Without
// /proc, ps names the tree and lsof its open files.
func openThread(pid int) (thread, rollout string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-axo", "pid=,ppid=").Output()
	if err != nil {
		return "", ""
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
	// lsof exits 1 when one of the processes has ended, with the others' files listed.
	out, _ = exec.CommandContext(ctx, "lsof", "-Fn", "-p", strings.Join(tree, ",")).Output()
	var paths []string
	for line := range strings.Lines(string(out)) {
		if path, ok := strings.CutPrefix(strings.TrimRight(line, "\n"), "n"); ok {
			paths = append(paths, path)
		}
	}
	return newestThread(slices.Compact(paths))
}
