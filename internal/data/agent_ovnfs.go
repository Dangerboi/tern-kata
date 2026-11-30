package data

import (
	"context"
	"os/exec"
	"time"

	"go.kenn.io/kit/consolewindow"
)

const (
	// ovnfsTimeout bounds one ovnfs command that changes something (`new`, `land`, `rm`): opening a checkout of a big folder is the slow one.
	ovnfsTimeout = 2 * time.Minute
	// ovnfsLookupTimeout bounds the read-only lookups, `ovnfs ls`, `version` and `land --dry-run`, which run on every plain start and every
	// card: ovnfs not answering must not hold them for as long as a `new`.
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

// ovnfsDeadline is the deadline of one ovnfs command: the lookups are short, the commands that change something are not.
func ovnfsDeadline(args []string) time.Duration {
	switch {
	case len(args) > 0 && (args[0] == "ls" || args[0] == "version"):
		return ovnfsLookupTimeout
	case len(args) > 2 && args[0] == "land" && args[2] == "--dry-run":
		return ovnfsLookupTimeout
	}
	return ovnfsTimeout
}

// ovnfsOutput runs one ovnfs command through the gateway's runner, always with `--json`, under ovnfsDeadline. A failure carries ovnfs's
// own error text.
func (g *Gateway) ovnfsOutput(ctx context.Context, args []string) ([]byte, error) {
	return programCommand(ctx, "ovnfs", g.runOvnfs, ovnfsDeadline(args), append(args[:len(args):len(args)], "--json"))
}
