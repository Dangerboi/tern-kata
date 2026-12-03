//go:build !windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// readHCEnvFile reads the environment file `worker hc-exec` is given and deletes it: a regular file, mode 0600, owned by
// the current user, holding one JSON object of strings. The worker writes it so the secrets in it stay out of the
// terminal's argv, which `hc ls` shows. The result is NAME=value entries, sorted.
func readHCEnvFile(path string) ([]string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		return nil, fmt.Errorf("%s must be a regular file with mode 0600", path)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Getuid() {
		return nil, fmt.Errorf("%s is not owned by the current user", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := os.Remove(path); err != nil {
		return nil, err
	}
	var vars map[string]string
	if err := json.Unmarshal(raw, &vars); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	env := make([]string, 0, len(vars))
	for k, v := range vars {
		if k == "" || strings.ContainsAny(k, "=\x00") || strings.Contains(v, "\x00") {
			return nil, fmt.Errorf("%s: invalid variable %q", path, k)
		}
		env = append(env, k+"="+v)
	}
	slices.Sort(env)
	return env, nil
}

// hcTerminalEnv reports whether an inherited variable is one hc sets for the terminal it starts: TERM, COLORTERM,
// TERM_PROGRAM and TERM_PROGRAM_VERSION, PWD, OSC7577_TOKEN and every HC_* name.
func hcTerminalEnv(name string) bool {
	switch name {
	case "TERM", "COLORTERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "PWD", "OSC7577_TOKEN":
		return true
	}
	return strings.HasPrefix(name, "HC_")
}

// mergeHCEnv is the environment of the agent: of the inherited NAME=value entries (the hc server's, as it started the
// terminal) it keeps only the ones hc sets for the terminal (hcTerminalEnv), drops the rest, then overlays the file's
// entries, which win. The result is sorted.
func mergeHCEnv(inherited, file []string) []string {
	vars := map[string]string{}
	for _, e := range inherited {
		if name, value, ok := strings.Cut(e, "="); ok && hcTerminalEnv(name) {
			vars[name] = value
		}
	}
	for _, e := range file {
		name, value, _ := strings.Cut(e, "=")
		vars[name] = value
	}
	env := make([]string, 0, len(vars))
	for k, v := range vars {
		env = append(env, k+"="+v)
	}
	slices.Sort(env)
	return env
}

// runHCExec replaces this process with argv, whose first element must be an absolute path, under the environment
// mergeHCEnv builds from the terminal's own variables and the file's.
func runHCExec(envFile string, argv []string) error {
	if !filepath.IsAbs(argv[0]) {
		return subcommandError{fmt.Errorf("worker hc-exec: %s is not an absolute path", argv[0])}
	}
	fileEnv, err := readHCEnvFile(envFile)
	if err != nil {
		return subcommandError{fmt.Errorf("worker hc-exec: %w", err)}
	}
	env := mergeHCEnv(os.Environ(), fileEnv)
	return subcommandError{fmt.Errorf("worker hc-exec: %w", syscall.Exec(argv[0], argv, env))}
}
