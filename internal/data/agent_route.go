package data

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"go.kenn.io/kit/consolewindow"

	"github.com/Dangerboi/tern-kata/internal/data/ompext"
	"github.com/Dangerboi/tern-kata/internal/model"
)

// AgentRoute is the kata daemon the Pane talks to, as far as it differs from what a block Tern starts would pick by itself. Tern's
// daemon gives a block its own environment, not the Pane's, so `tern-kata agent` sets the kata variables from the route before it
// runs the agent: the agent's KATA_REF then names an Issue on the daemon its own `kata` commands reach.
// No flag carries a secret: a token never rides on the command line, which Tern shows as the block's title and a process list shows to
// everyone. The Pane writes the token it uses to a private file (startAgent) and the route names that file; the wrapper reads it.
type AgentRoute struct {
	// Home is the Pane's KATA_HOME, or the default home it resolves to once the route is not zero; empty for a zero route.
	Home string
	// Daemon is the catalog entry the Pane switched to on the Daemons Page. It outranks Server, as it does for the Pane.
	Daemon string
	// Server is the Pane's KATA_SERVER, with AllowInsecure its KATA_ALLOW_INSECURE and TrustPrivate its KATA_TRUST_PRIVATE_NETWORK (read as
	// kata reads them: "1" or "true"). kata's client honours both when it connects, so the agent must see the same values.
	Server        string
	AllowInsecure bool
	TrustPrivate  bool
	// TokenFile is the private file startAgent writes for the bearer token the Pane uses (a copy: the Pane's KATA_AUTH_TOKEN, or a switched
	// entry's token). The wrapper reads it into the agent's KATA_AUTH_TOKEN and leaves it, so a chat Tern reopens can read it again; it goes
	// with the prompt file when the agent's entry is retired (removePrompt).
	TokenFile string
	// AuthFile is the Pane's own KATA_AUTH_TOKEN_FILE, passed on as it is (a path, never read or deleted here).
	AuthFile string
	// Token is the token itself, in the Pane only: Args leaves it out, and startAgent moves it into TokenFile before the route is used.
	Token string
	// DB, Schema and DSN are the Pane's KATA_DB (made absolute), KATA_POSTGRES_SCHEMA and KATA_DSN, carried only to a route that keeps the
	// Pane's own home: kata hashes them into <KATA_HOME>/runtime/<hash> and starts a daemon when none runs there, so the block's own
	// values must never mix with another home. A DSN may hold a password, so it travels like the token: DSN is the Pane's copy, which
	// startAgent moves into DSNFile, a private file the wrapper reads into KATA_DSN and leaves for a reopen; removePrompt removes it.
	DB, Schema, DSN, DSNFile string
	// Creds are the Pane's values of the variables the home's config.toml names as credential sources (each [[daemon]] token_env and
	// [auth].token_env), as NAME=value lines; startAgent moves them into EnvFile, a private file the wrapper reads and sets under their own
	// names, and leaves for a reopen; removePrompt removes it. kata then scopes each token to its entry for the agent exactly as for the Pane, in whatever checkout the agent
	// runs, which a single KATA_AUTH_TOKEN (kata sends it to every remote target) could not do.
	Creds, EnvFile string
	// Socket is the unix:/// address the Pane's preflight found for a local entry with no home of its own whose route the checkout's pin
	// would refuse. The wrapper uses it as it is and never asks kata again, so a start the Pane accepted cannot be refused afterwards.
	Socket string
}

func (r AgentRoute) IsZero() bool { return r == AgentRoute{} }

// Args is the wrapper's flags for the route, the secret files' last: none for a zero route.
func (r AgentRoute) Args() []string {
	var args []string
	for _, f := range []struct{ flag, value string }{{"--home", r.Home}, {"--daemon", r.Daemon}, {"--server", r.Server}, {"--auth-file", r.AuthFile}, {"--db", r.DB}, {"--schema", r.Schema}, {"--socket", r.Socket}} {
		if f.value != "" {
			args = append(args, f.flag, f.value)
		}
	}
	for _, s := range SecretFiles {
		if file := *s.File(&r); file != "" {
			args = append(args, "--"+s.Flag, file)
		}
	}
	if r.AllowInsecure {
		args = append(args, "--allow-insecure")
	}
	if r.TrustPrivate {
		args = append(args, "--trust-private-network")
	}
	return args
}

// CurrentAgentRoute is the route of the daemon the Pane talks to now, by the order the Pane's own connection follows: the entry it
// switched to, else KATA_SERVER; otherwise the daemon KATA_HOME (or the default home) selects, which the agent resolves the same
// way once it has the same KATA_HOME. A Pane on the default daemon has a zero route, which starts the agent exactly as before.
// Once the route is not zero the agent gets the credential the Pane uses: a switched remote entry's token (its inline token, the file its token_file
// names, or what its token_env holds in the Pane's environment), else the Pane's KATA_AUTH_TOKEN or KATA_AUTH_TOKEN_FILE. A token_file or token_env the Pane
// cannot read is an error, as it is for the Pane's own connection.
func (g *Gateway) CurrentAgentRoute() (AgentRoute, error) {
	g.mu.Lock()
	current := g.current
	g.mu.Unlock()
	route := AgentRoute{Daemon: current}
	if home := os.Getenv("KATA_HOME"); home != "" {
		// Absolute: the agent's block starts in its checkout, not in the Pane's working directory.
		var err error
		if route.Home, err = filepath.Abs(home); err != nil {
			return AgentRoute{}, fmt.Errorf("resolve KATA_HOME: %w", err)
		}
	}
	switch {
	case current != "":
		var err error
		if route.Home, err = paneHome(); err != nil {
			return AgentRoute{}, err
		}
		catalog, err := ReadCatalog()
		if err != nil {
			return AgentRoute{}, err
		}
		entry, found := catalog.Entry(current)
		if !found {
			return AgentRoute{}, fmt.Errorf("daemon %q is not in the daemon catalog", current)
		}
		if route.Token, err = entry.Token(); err != nil {
			return AgentRoute{}, err
		}
		if entry.Local {
			if route.Token == "" {
				route.paneCredential() // a local entry with no token of its own is reached with the Pane's, as the Pane connects to it
			}
			if err := route.paneStorage(); err != nil {
				return AgentRoute{}, err
			}
			route.Creds = paneCredentialEnv(route.Home, true)
		}
		return route, nil
	case os.Getenv("KATA_SERVER") != "":
		route.Server = os.Getenv("KATA_SERVER")
		route.AllowInsecure = envTruthy("KATA_ALLOW_INSECURE")
	}
	if route.IsZero() {
		return route, nil
	}
	// The route always names the Pane's home, so the block's own KATA_HOME (and the [auth] and catalog of that home) never decides
	// which credential the agent sends or which catalog its daemon resolves in.
	if route.Home == "" {
		var err error
		if route.Home, err = paneHome(); err != nil {
			return AgentRoute{}, err
		}
	}
	route.TrustPrivate = envTruthy("KATA_TRUST_PRIVATE_NETWORK")
	route.paneCredential()
	route.Creds = paneCredentialEnv(route.Home, route.Server == "")
	if route.Server == "" {
		if err := route.paneStorage(); err != nil {
			return AgentRoute{}, err
		}
	}
	return route, nil
}

func paneHome() (string, error) {
	home, err := kataHome()
	if err != nil {
		return "", err
	}
	return filepath.Abs(home)
}

func (r *AgentRoute) paneStorage() error {
	if db := strings.TrimSpace(os.Getenv("KATA_DB")); db != "" {
		abs, err := filepath.Abs(db)
		if err != nil {
			return fmt.Errorf("resolve KATA_DB: %w", err)
		}
		r.DB = abs
	}
	r.Schema = strings.TrimSpace(os.Getenv("KATA_POSTGRES_SCHEMA"))
	r.DSN = strings.TrimSpace(os.Getenv("KATA_DSN"))
	return nil
}

// paneCredentialEnv is the Pane's values of the credential variables home's config.toml names, as NAME=value lines: every
// [[daemon]] token_env and [auth].token_env, or only [auth].token_env when all is false (a KATA_SERVER route reaches no catalog entry,
// so the other entries' tokens stay out of the agent). Unset variables, ownedNames, and values spanning lines are left out.
func paneCredentialEnv(home string, all bool) string {
	var names []string
	if all {
		if catalog, err := ReadCatalogAt(home); err == nil {
			for _, d := range catalog.Daemons {
				names = append(names, d.TokenEnv)
			}
		}
	}
	if auth, err := readHomeAuth(home); err == nil {
		names = append(names, auth.TokenEnv)
	}
	var out strings.Builder
	seen := map[string]bool{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		value := strings.TrimSpace(os.Getenv(name))
		if name == "" || seen[name] || !credentialName(name) || value == "" || strings.ContainsAny(value, "\r\n") {
			continue
		}
		seen[name] = true
		out.WriteString(name + "=" + value + "\n")
	}
	return out.String()
}

// routeNames are the variables that choose which daemon a kata command reaches, and how it signs in: the route replaces them, so the
// agent starts without the Pane's.
var routeNames = []string{"KATA_SERVER", "KATA_AUTH_TOKEN", "KATA_AUTH_TOKEN_FILE", "KATA_ALLOW_INSECURE", "KATA_TRUST_PRIVATE_NETWORK", "KATA_DSN", "KATA_DB", "KATA_POSTGRES_SCHEMA"}

// ownedNames are the variables the route, the wrapper or kata's own routing and identity settings own (kata v0.20.0 refuses them as a
// local profile's credential references too); an env file may not set them. Other KATA_ names are legitimate token_env names.
var ownedNames = slices.Concat(routeNames, []string{
	"KATA_HOME", "KATA_POSTGRES_SCHEMA_MODE", "KATA_POSTGRES_SCHEMA_OWNER", "KATA_POSTGRES_ALLOW_INSECURE",
	"KATA_AUTOSTART", "KATA_AUTOSTART_IDLE_TIMEOUT", "KATA_SKIP_DAEMON_VERSION_CHECK", "KATA_HTTP_TIMEOUT", "KATA_LISTEN",
	"KATA_AUTHOR", "KATA_TEAMMATE", "KATA_INBOX_USER", "KATA_REF", "KATA_SESSION_ID", "KATA_TRUSTED_ACTOR_HEADER", "KATA_TRUSTED_PROXY_LISTENERS",
})

func credentialName(name string) bool {
	if name == "" || slices.ContainsFunc(ownedNames, func(owned string) bool { return strings.EqualFold(owned, name) }) {
		return false
	}
	for i, c := range name {
		if c != '_' && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func (r *AgentRoute) paneCredential() {
	if r.Token = strings.TrimSpace(os.Getenv("KATA_AUTH_TOKEN")); r.Token == "" {
		r.AuthFile = strings.TrimSpace(os.Getenv("KATA_AUTH_TOKEN_FILE"))
	}
}

// envTruthy is kata's reading of KATA_ALLOW_INSECURE and KATA_TRUST_PRIVATE_NETWORK: "1" or "true" (any case), with surrounding space ignored.
func envTruthy(name string) bool { return truthy(os.Getenv(name)) }

func truthy(value string) bool {
	v := strings.TrimSpace(value)
	return v == "1" || strings.EqualFold(v, "true")
}

// PaneEnvNames are the variables a Pane's `--env` option accepts: KATA_HOME and the route variables that are not secrets (never
// KATA_AUTH_TOKEN or KATA_DSN, which hold credentials that must not ride on a command line Tern stores).
var PaneEnvNames = slices.DeleteFunc(slices.Concat([]string{"KATA_HOME"}, routeNames), func(name string) bool {
	return name == "KATA_AUTH_TOKEN" || name == "KATA_DSN"
})

// PaneRouteNames are the route variables a Pane started with --env takes only from its --env options: every name CarriedPaneEnv can
// carry, and KATA_AUTH_TOKEN and KATA_DSN, which it never carries.
var PaneRouteNames = slices.Concat(PaneEnvNames, []string{"KATA_AUTH_TOKEN", "KATA_DSN"})

// CarriedPaneEnv is the daemon route the environment selects, as the NAME=VALUE pairs a restored Pane takes with `--env`: KATA_HOME
// (the Pane's default home, from home, when it is unset),
// KATA_AUTH_TOKEN_FILE (absolute) and KATA_TRUST_PRIVATE_NETWORK (as "1" when truthy), which kata's client reads for any daemon, as
// CurrentAgentRoute carries them; then, with KATA_SERVER, it and KATA_ALLOW_INSECURE, or without it KATA_DB (absolute) and
// KATA_POSTGRES_SCHEMA. KATA_AUTH_TOKEN is left out. It reports false when the route cannot be carried safely: KATA_DSN is set (it may
// hold a password), KATA_SERVER holds user information or cannot be read as a URL, or a path cannot be made absolute.
func CarriedPaneEnv(lookup func(string) (string, bool), abs func(string) (string, error), home func() (string, error)) ([]string, bool) {
	get := func(name string) string {
		value, _ := lookup(name)
		return value
	}
	var pairs []string
	add := func(name string, absolute bool) bool {
		value := get(name)
		if strings.TrimSpace(value) == "" {
			return true
		}
		if absolute {
			var err error
			if value, err = abs(value); err != nil {
				return false
			}
		}
		pairs = append(pairs, name+"="+value)
		return true
	}
	if strings.TrimSpace(get("KATA_DSN")) != "" {
		return nil, false
	}
	if strings.TrimSpace(get("KATA_HOME")) == "" {
		// The restore pins the home the Pane used, so another environment cannot bring it back on another daemon.
		dir, err := home()
		if err != nil {
			return nil, false
		}
		if dir, err = abs(dir); err != nil {
			return nil, false
		}
		pairs = append(pairs, "KATA_HOME="+dir)
	} else if !add("KATA_HOME", true) {
		return nil, false
	}
	server := strings.TrimSpace(get("KATA_SERVER"))
	if server != "" {
		u, err := url.Parse(server)
		if err != nil || u.User != nil {
			return nil, false
		}
		pairs = append(pairs, "KATA_SERVER="+server)
	}
	if !add("KATA_AUTH_TOKEN_FILE", true) {
		return nil, false
	}
	if server != "" && truthy(get("KATA_ALLOW_INSECURE")) {
		pairs = append(pairs, "KATA_ALLOW_INSECURE=1")
	}
	if truthy(get("KATA_TRUST_PRIVATE_NETWORK")) {
		pairs = append(pairs, "KATA_TRUST_PRIVATE_NETWORK=1")
	}
	if server == "" && (!add("KATA_DB", true) || !add("KATA_POSTGRES_SCHEMA", false)) {
		return nil, false
	}
	return pairs, true
}

const (
	agentTokenSuffix = ".token"
	agentDSNSuffix   = ".dsn"
	agentEnvSuffix   = ".env"
)

// SecretFile is a secret the route holds inline in the Pane (Value) and moves into a private file beside the prompt file, named
// by the prompt file's name and Suffix; File is the route field that names that file, and Flag the wrapper flag that carries it.
type SecretFile struct {
	Flag   string // without its dashes
	What   string // the flag's value, for the flag table
	Suffix string
	Value  func(*AgentRoute) *string
	File   func(*AgentRoute) *string
}

// SecretFiles is the route's secrets that travel in private files: the Pane's token, its DSN and its token_env values. Args, the
// wrapper's flag table, withSecretFiles, Forked and removePrompt all read it, and reopen.luau's SECRET_FILE_FLAGS names its flags.
var SecretFiles = []SecretFile{
	{Flag: "token-file", What: "the private token file the Pane wrote", Suffix: agentTokenSuffix,
		Value: func(r *AgentRoute) *string { return &r.Token }, File: func(r *AgentRoute) *string { return &r.TokenFile }},
	{Flag: "dsn-file", What: "the private DSN file the Pane wrote", Suffix: agentDSNSuffix,
		Value: func(r *AgentRoute) *string { return &r.DSN }, File: func(r *AgentRoute) *string { return &r.DSNFile }},
	{Flag: "env-file", What: "the private credential env file the Pane wrote", Suffix: agentEnvSuffix,
		Value: func(r *AgentRoute) *string { return &r.Creds }, File: func(r *AgentRoute) *string { return &r.EnvFile }},
}

// withSecretFiles moves the route's inline secrets into new private files beside promptFile (created as kata's own credential
// files are, so they pass its checks on every OS) and names them in the route's file fields. Nothing else changes. A failure
// leaves the files already written to startAgent, which removes everything beside the prompt file when it stops.
func (r AgentRoute) withSecretFiles(promptFile string) (AgentRoute, error) {
	for _, s := range SecretFiles {
		secret, file := s.Value(&r), s.File(&r)
		if *secret == "" {
			continue
		}
		path := promptFile + s.Suffix
		if err := writePrivateFile(path, *secret); err != nil {
			return r, err
		}
		*file, *secret = path, ""
	}
	return r, nil
}

// forkFilePrefix begins the name of a forked chat's own copy of a secret file: fork-<its block>-<the copied file's name>, in the
// copied file's folder. The Pane removes the copies of blocks Tern no longer lists (retireForkFiles).
const forkFilePrefix = "fork-"

// forkCopy is the path of the copy the fork in block makes of the secret file base in dir.
func forkCopy(dir, block, base string) string {
	return filepath.Join(dir, forkFilePrefix+block+"-"+base)
}

// Forked is the route of a chat Tern forked from another one (`tern-kata agent --forked-from <block>`, which the host half's reopen
// hook adds), block being the fork's own block id (TERN_PANE) and from the block it was forked from. Each secret file the Pane wrote
// (TokenFile, DSNFile, EnvFile) is swapped for the fork's own copy beside it, made on the fork's first start from that file, or, once
// the Pane has removed it with the original agent's entry, from the copy of the fork it was forked from (fork-<from>-<name>). Tern
// runs the line its hook returned for the fork again when it reopens the fork, and that start finds the copy, so the fork no longer
// depends on the original agent's files. A fork reopened soon after it was made comes back as a fork of its own block,
// so from may equal block; the copy is found first all the same. A file the Pane did not write (a line typed by hand) and a start
// outside a block keep the route as it is.
func (r AgentRoute) Forked(block, from string) (AgentRoute, error) {
	if !blockID(block) {
		return r, nil
	}
	for _, s := range SecretFiles {
		file := s.File(&r)
		dir, base := filepath.Split(*file)
		if !strings.HasPrefix(base, "prompt-") || !strings.HasSuffix(base, s.Suffix) || filepath.Base(dir) != AgentPromptsFolder {
			continue
		}
		own := forkCopy(dir, block, base)
		if _, err := os.Lstat(own); err != nil {
			secret, err := readTokenFile(*file)
			if err != nil && blockID(from) {
				var parentErr error
				if secret, parentErr = readTokenFile(forkCopy(dir, from, base)); parentErr == nil {
					err = nil
				}
			}
			if err != nil {
				return r, err
			}
			if err := writePrivateFile(own, secret); err != nil {
				return r, err
			}
		}
		*file = own
	}
	return r, nil
}

// blockID is whether s is a Tern block id: decimal digits only.
func blockID(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// Env resolves the route into what the agent's environment must say: set holds NAME=value entries, and unset the names to drop first.
// dir is the agent's checkout ("" for the working directory), whose .kata.local.toml pin kata reads.
// A route that is not zero always drops the block's own KATA_SERVER, KATA_AUTH_TOKEN, KATA_AUTH_TOKEN_FILE, KATA_ALLOW_INSECURE and
// KATA_TRUST_PRIVATE_NETWORK, so what the block inherited (the Tern daemon's default remote, its credential, its trust settings) neither
// picks the daemon nor is sent to the Pane's. The Pane's token goes to the agent as KATA_AUTH_TOKEN, which kata ranks above every other
// credential source ([auth] in config.toml included), read from the route's token file.
// The Pane's own KATA_AUTH_TOKEN_FILE goes on as KATA_AUTH_TOKEN_FILE, so kata ranks it as it ranks it for the Pane.
//
// KATA_SERVER outranks a checkout's .kata.local.toml pin in kata's resolution (`kata --help`: "KATA_SERVER, workspace,
// active_daemon, local"), so a remote route wins over the pin of the agent's checkout: the agent talks to the Pane's daemon, the one
// its KATA_REF names. From kata v0.25 KATA_SERVER also takes unix:///path, and a local entry whose daemon `kata daemon locate --daemon
// <name>` reports on a socket is routed by that address, which no pin outranks. Otherwise kata has no variable that names a local
// daemon, so the entry is expressed by KATA_HOME alone: the entry's own home when it has one, else the current home, which must already select that
// entry. Such a route is refused when the checkout's pin would win over it (a url, a daemon that is not this profile, or a daemon pin
// at all for an entry with no home, which kata rejects), and when the home's active_daemon selects another daemon. A pin that names
// the profile itself already selects it in the Pane's home, which then stays. A remote entry with no token of its own is refused when
// the home's [auth] section holds a credential, which kata sends to every KATA_SERVER and the Pane does not send to such an entry.
func (r AgentRoute) Env(dir string) (set, unset []string, err error) {
	set, unset, _, err = r.resolve(context.Background(), dir, true, false)
	return set, unset, err
}

// Preflight runs the refusals Env makes, for the Pane to report before it starts a block, without reading a token file.
// Where the pin refuses a local entry with no home of its own and kata v0.25 locates its socket, the returned route carries that
// address in Socket, for the wrapper to use without asking kata again.
func (r AgentRoute) Preflight(ctx context.Context, dir string) (AgentRoute, error) {
	_, _, socket, err := r.resolve(ctx, dir, false, true)
	if err != nil {
		return r, err
	}
	if socket != "" {
		r.Socket = socket
	}
	return r, nil
}

func (r AgentRoute) resolve(ctx context.Context, dir string, wrapper, probe bool) (set, unset []string, socket string, err error) {
	if r.IsZero() {
		return nil, nil, "", nil
	}
	unset = slices.Clone(routeNames)
	if r.Home != "" {
		set = append(set, "KATA_HOME="+r.Home)
	}
	// take is a secret the route holds: in the wrapper it is read from its file. The file stays: Tern runs the same line again when it
	// reopens the chat after its daemon died, and that wrapper must read it too; a fork reads its own copy (Forked). The agent's
	// environment holds the secret for as long as it runs anyway, and the Pane removes the file with the prompt file when it retires
	// the agent's entry.
	take := func(inline, file string) (string, error) {
		if file == "" || !wrapper {
			return inline, nil
		}
		return readTokenFile(file)
	}
	token, err := take(r.Token, r.TokenFile)
	if err != nil {
		return nil, nil, "", err
	}
	dsn, err := take(r.DSN, r.DSNFile)
	if err != nil {
		return nil, nil, "", err
	}
	storage := func() {
		if r.DB != "" {
			set = append(set, "KATA_DB="+r.DB)
		}
		if r.Schema != "" {
			set = append(set, "KATA_POSTGRES_SCHEMA="+r.Schema)
		}
		if dsn != "" {
			set = append(set, "KATA_DSN="+dsn)
		}
	}
	envText, err := take("", r.EnvFile)
	if err != nil {
		return nil, nil, "", err
	}
	var creds []string
	for _, line := range strings.Split(envText, "\n") {
		if name, _, ok := strings.Cut(line, "="); ok && credentialName(name) {
			creds = append(creds, line)
		}
	}
	credential := func() {
		set = append(set, creds...)
		if token != "" {
			set = append(set, "KATA_AUTH_TOKEN="+token)
		}
		if r.AuthFile != "" {
			set = append(set, "KATA_AUTH_TOKEN_FILE="+r.AuthFile)
		}
	}
	if r.Daemon == "" {
		if r.Server != "" {
			set = append(set, "KATA_SERVER="+r.Server)
		}
		credential()
		if r.Server == "" {
			storage()
		}
		if r.AllowInsecure {
			set = append(set, "KATA_ALLOW_INSECURE=1")
		}
		if r.TrustPrivate {
			set = append(set, "KATA_TRUST_PRIVATE_NETWORK=1")
		}
		return set, unset, "", nil
	}
	home := r.Home
	if home == "" {
		if home, err = kataHome(); err != nil {
			return nil, nil, "", err
		}
	}
	catalog, err := ReadCatalogAt(home)
	if err != nil {
		return nil, nil, "", err
	}
	entry, found := catalog.Entry(r.Daemon)
	if !found {
		return nil, nil, "", fmt.Errorf("daemon %q is not in the catalog of %s", r.Daemon, home)
	}
	if !entry.Local {
		if token == "" {
			if token, err = entry.Token(); err != nil {
				return nil, nil, "", err
			}
		}
		if token == "" {
			if credential, err := homeAuthCredential(home); err != nil || credential != "" {
				return nil, nil, "", cmp.Or(err, fmt.Errorf("daemon %q carries no token, but %s has an [auth] %s that kata would send to it", entry.Name, filepath.Join(home, "config.toml"), credential))
			}
		}
		set = append(set, "KATA_SERVER="+entry.URL)
		if token != "" {
			set = append(set, "KATA_AUTH_TOKEN="+token)
		}
		if entry.AllowInsecure {
			set = append(set, "KATA_ALLOW_INSECURE=1")
		}
		return set, unset, "", nil
	}
	if r.Socket != "" && entry.Home == "" {
		set = append(set, "KATA_SERVER="+r.Socket)
		credential()
		return set, unset, "", nil
	}
	pinned, err := checkLocalRoute(catalog, entry, home, dir)
	if pin, isPin := errors.AsType[pinRefusal](err); isPin && probe && entry.Home == "" {
		// The pin outranks KATA_HOME, but not KATA_SERVER: a socket kata locates for the entry (v0.25 and later) gets around it.
		env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
			name, _, _ := strings.Cut(kv, "=")
			return slices.Contains(routeNames, name) || name == "KATA_HOME"
		})
		env = append(env, "KATA_HOME="+home)
		if r.DB != "" {
			env = append(env, "KATA_DB="+r.DB)
		}
		if r.Schema != "" {
			env = append(env, "KATA_POSTGRES_SCHEMA="+r.Schema)
		}
		if dsn != "" {
			env = append(env, "KATA_DSN="+dsn)
		}
		network, address, lerr := locateDaemon(ctx, env, entry.Name)
		if lerr == nil && network == "unix" && address != "" {
			set = append(set, "KATA_SERVER="+address)
			credential()
			return set, unset, address, nil
		}
		if lerr != nil {
			return nil, nil, "", fmt.Errorf("%w; kata daemon locate found no Unix socket for it either: %w", pin, lerr)
		}
		return nil, nil, "", fmt.Errorf("%w; kata daemon locate found no Unix socket for it either: it reported %s %s, not a Unix socket", pin, cmp.Or(network, "no network"), address)
	}
	if err != nil {
		return nil, nil, "", err
	}
	if entry.Home != "" && !pinned {
		creds = nil                               // that home's catalog is the one kata reads, not the Pane's: the Pane's token variables are none of its business
		set = []string{"KATA_HOME=" + entry.Home} // the entry's own home replaces the Pane's: it holds the daemon's state, and the Pane's storage settings are not its own
	} else {
		storage()
	}
	credential()
	return set, unset, "", nil
}

// locateMinKata is the first kata whose `daemon locate` names a daemon by --daemon and reports a Unix socket as unix:///path.
const locateMinKata = "v0.25.0"

// locateDaemon asks the kata on PATH where the local catalog entry name listens, in env: network is "unix" for a socket
// and address its unix:/// URL. An error means no answer (no kata, one older than locateMinKata, a stopped daemon, unreadable output),
// and the caller keeps the pin refusal. Tests replace it.
var locateDaemon = func(ctx context.Context, env []string, name string) (network, address string, err error) {
	kata := kataExecutable()
	if kata == "" {
		return "", "", errors.New("kata is not on PATH")
	}
	version, _ := ompext.KataCLIVersion(ctx, kata)
	if version == "" {
		return "", "", errors.New("could not read the kata version")
	}
	if model.DaemonOlderThan(version, locateMinKata) {
		return "", "", fmt.Errorf("kata %s is older than %s", version, locateMinKata)
	}
	ctx, cancel := context.WithTimeout(ctx, connectDeadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, kata, "daemon", "locate", "--daemon", name, "--json")
	cmd.Env = env
	cmd.WaitDelay = ompext.KataRunWaitDelay
	consolewindow.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", "", locateFailure(err)
	}
	var answer struct {
		Network string `json:"network"`
		Address string `json:"address"`
	}
	if err := json.Unmarshal(out, &answer); err != nil {
		return "", "", fmt.Errorf("unreadable locate answer: %w", err)
	}
	if answer.Network == "unix" && answer.Address == "" {
		return "", "", errors.New("kata reported a Unix socket with no address")
	}
	return answer.Network, answer.Address, nil
}

// locateFailure is a failed `kata daemon locate` run's error with the first line of its stderr (at most 200 bytes), which says why.
func locateFailure(err error) error {
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return err
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n")
	if len(line) > 200 {
		line = strings.ToValidUTF8(line[:200], "") + "…"
	}
	if line == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, line)
}

// pinRefusal is checkLocalRoute's refusal because the checkout's pin would win over KATA_HOME.
type pinRefusal struct{ error }

func (p pinRefusal) Unwrap() error { return p.error }

// checkLocalRoute refuses a local route that a variable cannot express: the checkout's pin would win over it, or the home's
// active_daemon selects another daemon than the entry. pinned reports that the checkout's pin names this profile, which the Pane's
// home already selects.
func checkLocalRoute(catalog Catalog, entry CatalogEntry, home, dir string) (pinned bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), connectDeadline)
	defer cancel()
	pin, err := workspacePin(ctx, dir)
	if err != nil {
		return false, err
	}
	pinned = pin.Daemon != "" && pin.Daemon == entry.Name && entry.Home != ""
	if pin.URL != "" || pin.Daemon != "" && !pinned {
		return false, pinRefusal{fmt.Errorf("daemon %q is a local daemon, which kata names only through KATA_HOME, and this checkout's .kata.local.toml pins %s; the pin would win", entry.Name, cmp.Or(pin.URL, "daemon "+pin.Daemon))}
	}
	if !pinned && entry.Home == "" && catalog.Active != "" && catalog.Active != entry.Name {
		if active, _ := catalog.Entry(catalog.Active); !active.Local || active.Home != "" {
			return false, fmt.Errorf("daemon %q is a local daemon of %s, but the agent's kata would use active_daemon %q; kata has no variable that names a local daemon", entry.Name, home, catalog.Active)
		}
	}
	return pinned, nil
}

// homeAuth is the [auth] section of home's config.toml.
type homeAuth struct {
	Token     string `toml:"token"`
	TokenFile string `toml:"token_file"`
	TokenEnv  string `toml:"token_env"`
}

// readHomeAuth is home's [auth] section; a home with no config.toml has none.
func readHomeAuth(home string) (homeAuth, error) {
	raw, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if errors.Is(err, os.ErrNotExist) {
		return homeAuth{}, nil
	}
	if err != nil {
		return homeAuth{}, err
	}
	var f struct {
		Auth homeAuth `toml:"auth"`
	}
	if _, err := toml.Decode(string(raw), &f); err != nil {
		return homeAuth{}, err
	}
	return f.Auth, nil
}

// homeAuthCredential is the key of the credential home's [auth] section holds, "" when it holds none.
func homeAuthCredential(home string) (string, error) {
	auth, err := readHomeAuth(home)
	if err != nil {
		return "", err
	}
	for _, key := range []struct{ name, value string }{{"token", auth.Token}, {"token_file", auth.TokenFile}, {"token_env", auth.TokenEnv}} {
		if strings.TrimSpace(key.value) != "" {
			return key.name, nil
		}
	}
	return "", nil
}
