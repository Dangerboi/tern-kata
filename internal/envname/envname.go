// Package envname is the one rule for comparing environment variable names: exact where the system is case-sensitive,
// upper-cased where it is not (Windows).
package envname

import (
	"runtime"
	"slices"
	"strings"
)

// CaseInsensitive is whether this system compares environment variable names without case (Windows).
const CaseInsensitive = runtime.GOOS == "windows"

// Key is name as it is compared: upper-cased when caseInsensitive.
func Key(name string, caseInsensitive bool) string {
	if caseInsensitive {
		return strings.ToUpper(name)
	}
	return name
}

// Equal reports whether a and b name the same variable.
func Equal(a, b string, caseInsensitive bool) bool {
	return a == b || caseInsensitive && strings.EqualFold(a, b)
}

// Without returns environ without the entries that name one of names, in a new slice. The slice has room for two more entries, which fits the close-transcript entries ompext.WithCloseTranscript appends; other callers grow it as needed.
func Without(environ []string, caseInsensitive bool, names ...string) []string {
	env := make([]string, 0, len(environ)+2)
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		if !slices.ContainsFunc(names, func(dropped string) bool { return Equal(name, dropped, caseInsensitive) }) {
			env = append(env, entry)
		}
	}
	return env
}
