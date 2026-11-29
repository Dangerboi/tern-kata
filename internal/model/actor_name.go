package model

import "regexp"

// federatedSuffix is the trailing " [member:<uuid>; enrollment:<uuid>]" or " [service-account:<uuid>; token:<uuid>]" that a
// federated kata server appends to a stored actor. The rule is copied from kata's internal/authorname package (kata v0.24), which
// its CLI, TUI, web and MCP views apply, so the Pane reads the same names.
var federatedSuffix = regexp.MustCompile(` \[(member:[0-9a-f-]{36}; enrollment|service-account:[0-9a-f-]{36}; token):[0-9a-f-]{36}\]$`)

// ActorName is the name a stored actor is shown as: the actor without a federated member or token suffix. Every place the Pane
// displays an actor uses it; comparisons, filters and writes keep the stored actor.
func ActorName(actor string) string {
	return federatedSuffix.ReplaceAllString(actor, "")
}
