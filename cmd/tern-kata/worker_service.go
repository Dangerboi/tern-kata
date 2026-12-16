package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/atomicfile"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

const (
	serviceUnitName  = "tern-kata-worker.service"
	serviceLabel     = "io.github.dangerboi.tern-kata-worker"
	serviceUsage     = "usage: tern-kata worker service install | uninstall | status"
	serviceLogName   = "worker.log"
	serviceUnsupport = "worker service is not needed on this system: Tern starts and restarts the worker itself (see `tern-kata worker supervised`)"
)

// serviceRunner runs the supervisor's own command (systemctl, launchctl) and returns its combined output.
// Tests replace it so no real supervisor is touched.
type serviceRunner func(ctx context.Context, name string, args ...string) (string, error)

func execServiceRunner(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// serviceEnv is everything `worker service` reads from the machine, so tests can supply it.
type serviceEnv struct {
	GOOS string
	Home string
	// XDGConfig is XDG_CONFIG_HOME; empty means Home/.config.
	XDGConfig string
	// Exe is the absolute, symlink-resolved path of this binary.
	Exe string
	// Path is the PATH the supervised worker gets, since systemd and launchd start jobs with a minimal one.
	Path string
	UID  int
	User string
	// StateDir holds the log launchd writes the worker's output to.
	StateDir string
	Run      serviceRunner
}

func newServiceEnv(dirs worker.Dirs) (serviceEnv, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return serviceEnv{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return serviceEnv{}, err
	}
	// Only where a service is supported: on Windows the resolve can fail below a junction, and the refusal that says
	// "Linux/macOS only" must come first.
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		if exe, err = filepath.EvalSymlinks(exe); err != nil {
			return serviceEnv{}, err
		}
	}
	return serviceEnv{GOOS: runtime.GOOS, Home: home, XDGConfig: os.Getenv("XDG_CONFIG_HOME"), Exe: exe, Path: os.Getenv("PATH"),
		UID: os.Getuid(), User: os.Getenv("USER"), StateDir: dirs.State, Run: execServiceRunner}, nil
}

func (e serviceEnv) unitPath() string {
	base := e.XDGConfig
	if base == "" {
		base = filepath.Join(e.Home, ".config")
	}
	return filepath.Join(base, "systemd", "user", serviceUnitName)
}

func (e serviceEnv) plistPath() string {
	return filepath.Join(e.Home, "Library", "LaunchAgents", serviceLabel+".plist")
}

func (e serviceEnv) domain() string { return "gui/" + strconv.Itoa(e.UID) }

// systemdQuote quotes one word of an ExecStart= line; systemd expands % specifiers and $ variables there, so both are doubled.
func systemdQuote(s string) string {
	return systemdQuoteWith(s, true)
}

// systemdQuoteEnv quotes an Environment= assignment: specifiers (%) are expanded there but $ is literal, so only % is doubled.
func systemdQuoteEnv(s string) string {
	return systemdQuoteWith(s, false)
}

func systemdQuoteWith(s string, dollar bool) string {
	pairs := []string{`\`, `\\`, `"`, `\"`, "%", "%%"}
	if dollar {
		pairs = append(pairs, "$", "$$")
	}
	return `"` + strings.NewReplacer(pairs...).Replace(s) + `"`
}

// renderUnit is the systemd user unit that runs `tern-kata worker` in the foreground and restarts it on failure.
func renderUnit(exe, path string) string {
	var b strings.Builder
	b.WriteString("[Unit]\nDescription=tern-kata worker\nAfter=network-online.target\nWants=network-online.target\n\n")
	b.WriteString("[Service]\nType=simple\n")
	fmt.Fprintf(&b, "ExecStart=%s worker\n", systemdQuote(exe))
	fmt.Fprintf(&b, "Environment=%s\n", systemdQuoteEnv("PATH="+path))
	b.WriteString("Restart=on-failure\nRestartSec=5\n\n[Install]\nWantedBy=default.target\n")
	return b.String()
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(s)
}

// renderPlist is the LaunchAgent that runs `tern-kata worker` at load and restarts it unless it exited cleanly.
func renderPlist(exe, path, log string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
`)
	fmt.Fprintf(&b, "\t<key>Label</key>\n\t<string>%s</string>\n", serviceLabel)
	fmt.Fprintf(&b, "\t<key>ProgramArguments</key>\n\t<array>\n\t\t<string>%s</string>\n\t\t<string>worker</string>\n\t</array>\n", xmlEscape(exe))
	b.WriteString("\t<key>RunAtLoad</key>\n\t<true/>\n")
	b.WriteString("\t<key>KeepAlive</key>\n\t<dict>\n\t\t<key>SuccessfulExit</key>\n\t\t<false/>\n\t</dict>\n")
	fmt.Fprintf(&b, "\t<key>EnvironmentVariables</key>\n\t<dict>\n\t\t<key>PATH</key>\n\t\t<string>%s</string>\n\t</dict>\n", xmlEscape(path))
	fmt.Fprintf(&b, "\t<key>StandardOutPath</key>\n\t<string>%s</string>\n\t<key>StandardErrorPath</key>\n\t<string>%s</string>\n", xmlEscape(log), xmlEscape(log))
	b.WriteString("</dict>\n</plist>\n")
	return b.String()
}

// runWorkerService is `tern-kata worker service install|uninstall|status`: it sets up an OS service (launchd or systemd)
// that runs the worker when Tern is not running, for example on Herdr. ADR-0012 covers Tern's own supervision.
func runWorkerService(ctx context.Context, operands []string, env workerEnv, out io.Writer) error {
	if len(operands) != 2 {
		return subcommandError{errors.New(serviceUsage)}
	}
	se, err := newServiceEnv(env.Dirs)
	if err != nil {
		return subcommandError{err}
	}
	return serviceCommand(ctx, operands[1], se, env.Dirs, out)
}

func serviceCommand(ctx context.Context, action string, se serviceEnv, dirs worker.Dirs, out io.Writer) error {
	if se.GOOS != "linux" && se.GOOS != "darwin" {
		return subcommandError{errors.New(serviceUnsupport)}
	}
	var err error
	switch action {
	case "install":
		if dirs.SupervisionOn() {
			fmt.Fprintf(out, "note: Tern also supervises the worker here (%s); two supervisors will contend for worker.lock. Create %s beside %s to leave it to the OS.\n",
				worker.SupervisionRule, worker.ManualFileName, worker.ConfigFileName)
		}
		err = se.install(ctx, out)
	case "uninstall":
		err = se.uninstall(ctx, out)
	case "status":
		err = se.status(ctx, out)
	default:
		return subcommandError{errors.New(serviceUsage)}
	}
	if err != nil {
		return subcommandError{err}
	}
	return nil
}

func (e serviceEnv) file() string {
	if e.GOOS == "darwin" {
		return e.plistPath()
	}
	return e.unitPath()
}

func (e serviceEnv) write(path, text string) error {
	return atomicfile.Write(path, []byte(text), atomicfile.Options{Mode: 0o600, DirMode: 0o750})
}

func (e serviceEnv) install(ctx context.Context, out io.Writer) error {
	path := e.file()
	if e.GOOS == "darwin" {
		if err := os.MkdirAll(e.StateDir, 0o750); err != nil {
			return err
		}
		if err := e.write(path, renderPlist(e.Exe, e.Path, filepath.Join(e.StateDir, serviceLogName))); err != nil {
			return err
		}
		// A loaded job must be booted out first, or bootstrap fails and the old definition stays.
		if _, err := e.Run(ctx, "launchctl", "print", e.domain()+"/"+serviceLabel); err == nil {
			if out, err := e.Run(ctx, "launchctl", "bootout", e.domain()+"/"+serviceLabel); err != nil {
				return fmt.Errorf("launchctl bootout: %w: %s", err, out)
			}
		}
		if o, err := e.Run(ctx, "launchctl", "bootstrap", e.domain(), path); err != nil {
			return fmt.Errorf("launchctl bootstrap: %w: %s", err, o)
		}
		fmt.Fprintf(out, "installed %s and loaded it; worker output goes to %s\n", path, filepath.Join(e.StateDir, serviceLogName))
		return nil
	}
	if err := e.write(path, renderUnit(e.Exe, e.Path)); err != nil {
		return err
	}
	// enable --now starts a stopped unit but leaves a running one on its old definition; restart does both.
	for _, args := range [][]string{{"--user", "daemon-reload"}, {"--user", "enable", serviceUnitName}, {"--user", "restart", serviceUnitName}} {
		if o, err := e.Run(ctx, "systemctl", args...); err != nil {
			return fmt.Errorf("systemctl %s: %w: %s", strings.Join(args, " "), err, o)
		}
	}
	user := e.User
	if user == "" {
		user = "$USER"
	}
	fmt.Fprintf(out, "installed %s and started it.\nTo keep it running without a login session: loginctl enable-linger %s\n", path, user)
	return nil
}

func (e serviceEnv) uninstall(ctx context.Context, out io.Writer) error {
	path := e.file()
	if e.GOOS == "darwin" {
		// Not loaded is fine: the point is that it is gone afterwards.
		_, _ = e.Run(ctx, "launchctl", "bootout", e.domain()+"/"+serviceLabel)
	} else {
		// Same for a unit that is not enabled.
		_, _ = e.Run(ctx, "systemctl", "--user", "disable", "--now", serviceUnitName)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if e.GOOS == "linux" {
		_, _ = e.Run(ctx, "systemctl", "--user", "daemon-reload")
	}
	fmt.Fprintf(out, "removed %s\n", path)
	return nil
}

func (e serviceEnv) status(ctx context.Context, out io.Writer) error {
	path := e.file()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(out, "not installed (%s does not exist)\n", path)
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "file: %s\nprogram: %s\n", path, programOf(e.GOOS, string(raw)))
	var o string
	if e.GOOS == "darwin" {
		o, err = e.Run(ctx, "launchctl", "print", e.domain()+"/"+serviceLabel)
	} else {
		o, err = e.Run(ctx, "systemctl", "--user", "is-active", serviceUnitName)
	}
	if o == "" && err != nil {
		o = err.Error()
	}
	fmt.Fprintf(out, "supervisor: %s\n", o)
	return nil
}

// programOf reads the worker's path back out of the installed file.
func programOf(goos, text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if goos == "darwin" {
			if rest, ok := strings.CutPrefix(line, "<string>"); ok && strings.HasPrefix(rest, "/") {
				return strings.TrimSuffix(rest, "</string>")
			}
		} else if rest, ok := strings.CutPrefix(line, "ExecStart="); ok {
			return strings.Trim(strings.TrimSuffix(rest, " worker"), `"`)
		}
	}
	return "unknown"
}
