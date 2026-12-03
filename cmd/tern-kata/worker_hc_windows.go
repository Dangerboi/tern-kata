package main

import "errors"

// runHCExec refuses: hc agent terminals are not supported on Windows.
func runHCExec(string, []string) error {
	return subcommandError{errors.New("worker hc-exec is not supported on Windows")}
}
