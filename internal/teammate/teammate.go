// Package teammate is tern-kata's one check of a kata teammate handle, and the tag that makes a kata call carry it.
package teammate

import (
	"context"
	"regexp"

	"go.kenn.io/kata/pkg/client"
)

var handle = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Valid reports whether name is a teammate handle kata takes: 1 to 64 characters of letters, digits, dot, underscore and
// hyphen, starting with a letter or digit.
func Valid(name string) bool { return handle.MatchString(name) }

// With tags ctx so kata's client sends name as the teammate on the Issue writes made with it. A name kata would refuse
// leaves ctx as it is, because the client fails such a write before sending it.
func With(ctx context.Context, name string) context.Context {
	if !Valid(name) {
		return ctx
	}
	return client.WithTeammate(ctx, name)
}
