package data

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"

	"go.kenn.io/kit/consolewindow"
)

const (
	// ovnfsTimeout bounds one ovnfs command: opening a checkout of a big folder is the slow one.
	ovnfsTimeout = 2 * time.Minute
	// ovnfsLookupTimeout bounds the ovnfs call that names an ovnfs checkout's folder.
	ovnfsLookupTimeout = 10 * time.Second
)

// execOvnfs runs the ovnfs on the PATH. A failed exit leaves what ovnfs wrote to stderr in the *exec.ExitError.
func execOvnfs(ctx context.Context, args []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "ovnfs", args...)
	consolewindow.Hide(cmd)
	return cmd.Output()
}

// ovnfsOnPath says ovnfs is on the Pane's PATH, as the Pane finds tern-kata and tern.
func ovnfsOnPath() bool {
	_, err := exec.LookPath("ovnfs")
	return err == nil
}

// ovnfsOutput runs one ovnfs command through the gateway's runner, always with `--json`, under ovnfsTimeout. A failure carries ovnfs's
// own error text.
func (g *Gateway) ovnfsOutput(ctx context.Context, args []string) ([]byte, error) {
	return programCommand(ctx, "ovnfs", g.runOvnfs, ovnfsTimeout, append(args[:len(args):len(args)], "--json"))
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
	ctx, cancel := context.WithTimeout(ctx, ovnfsLookupTimeout)
	defer cancel()
	listed, err := g.ovnfsOutput(ctx, []string{"ls"})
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
