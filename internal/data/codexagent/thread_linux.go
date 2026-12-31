package codexagent

import (
	"os"
	"strconv"
	"strings"
)

// openThread is the thread the process pid or one it started holds the session file of, "" before its first message.
func openThread(pid int, every bool, held *openings) (thread, rollout string, open []string) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return "", "", nil
	}
	children := map[int][]int{}
	for _, entry := range entries {
		id, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + entry.Name() + "/stat")
		if err != nil {
			continue
		}
		// The process name, in parentheses, may hold spaces; the parent is the second field after it.
		fields := strings.Fields(string(stat)[strings.LastIndexByte(string(stat), ')')+1:])
		if len(fields) > 1 {
			if parent, err := strconv.Atoi(fields[1]); err == nil {
				children[parent] = append(children[parent], id)
			}
		}
	}
	files := func(id int) []string {
		var paths []string
		dir := "/proc/" + strconv.Itoa(id) + "/fd/"
		fds, _ := os.ReadDir(dir)
		for _, fd := range fds {
			if path, err := os.Readlink(dir + fd.Name()); err == nil && isRollout(path) {
				paths = append(paths, path)
			}
		}
		return paths
	}
	thread, rollout = nearestThread(pid, children, files, held)
	if every {
		open = everyOpen(pid, children, files)
	}
	return thread, rollout, open
}
