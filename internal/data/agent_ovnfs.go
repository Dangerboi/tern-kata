package data

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"
)

// ovnfsTimeout bounds the ovnfs call that names an ovnfs checkout's folder.
const ovnfsTimeout = 10 * time.Second

// execOvnfs runs the ovnfs on the PATH.
func execOvnfs(ctx context.Context, args []string) ([]byte, error) {
	return exec.CommandContext(ctx, "ovnfs", args...).Output()
}

// nestedOvnfs says whether checkout, the folder an Issue worktree's branch merges into, is itself an ovnfs checkout: its git config
// holds `ovnfs.checkout`, the checkout's name. folder is the source `ovnfs ls --json` lists for that name, "" when ovnfs is not on the
// PATH or cannot say. Neither is an error: the note that uses them only gets shorter.
func (g *Gateway) nestedOvnfs(ctx context.Context, checkout string) (name, folder string) {
	out, err := projectGit.Output(ctx, checkout, "config", "--local", "--get", "ovnfs.checkout")
	if err != nil {
		return "", ""
	}
	name = strings.TrimSpace(string(out))
	if name == "" {
		return "", ""
	}
	ctx, cancel := context.WithTimeout(ctx, ovnfsTimeout)
	defer cancel()
	listed, err := g.runOvnfs(ctx, []string{"ls", "--json"})
	if err != nil {
		return name, ""
	}
	var ls struct {
		Checkouts []struct {
			Name   string `json:"name"`
			Source string `json:"source"`
		} `json:"checkouts"`
	}
	if json.Unmarshal(listed, &ls) != nil {
		return name, ""
	}
	for _, c := range ls.Checkouts {
		if c.Name == name {
			return name, c.Source
		}
	}
	return name, ""
}
