package teammate_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/teammate"
)

func TestValidIsKatasHandleRule(t *testing.T) {
	for name, want := range map[string]bool{
		"":                      false,
		"a":                     true,
		"9":                     true,
		"omp-31":                true,
		"a.b_c-d":               true,
		strings.Repeat("a", 64): true,
		strings.Repeat("a", 65): false,
		".hidden":               false,
		"-dash":                 false,
		"_under":                false,
		"host:worker":           false,
		"has space":             false,
		"é":                     false,
		"trailing\n":            false,
	} {
		if got := teammate.Valid(name); got != want {
			t.Errorf("Valid(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestWithLeavesTheContextAloneForANameKataWouldRefuse(t *testing.T) {
	ctx := context.Background()
	if got := teammate.With(ctx, "host:worker"); got != ctx {
		t.Fatal("an invalid name changed the context")
	}
	if got := teammate.With(ctx, "ci-worker"); got == ctx {
		t.Fatal("a valid name left the context untagged")
	}
}
