package data

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"
	"golang.org/x/mod/semver"

	"github.com/Dangerboi/tern-kata/internal/kataversion"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

type Client struct {
	*client.Client
	kind model.DaemonKind
	// version is the daemon's release as its last ping read it; refreshVersion reads it again, so it is only read through
	// daemonVersion.
	version   string
	versionMu sync.RWMutex
	// name is the daemon's name in kata's catalog, empty when the connection is not a catalog entry. entry is that catalog entry as
	// it read when the connection was made, zero when the catalog has none by that name: its token and allow_insecure are the auth
	// policy of this connection, and everything that names or authenticates the connected daemon reads them here, never the
	// catalog's active_daemon, which a switch leaves where it was.
	name  string
	entry CatalogEntry
	// pinURL is the endpoint a workspace's [server].url pin gave this unnamed connection, empty otherwise.
	pinURL string
	// deadline bounds the instance read that names the daemon's account; the data client has no HTTP timeout of its own: each one-shot call is bounded by the Gateway's callBudget. Zero reads
	// as connectDeadline.
	deadline time.Duration
	// instance is the daemon's kata instance uid, read once (see instanceUID) and kept for the connection's life; empty until a read
	// answers it.
	instanceMu sync.Mutex
	instance   string
	// instanceFailedAt is when the last instance read failed (zero when none did since the last answer): another read waits for
	// instanceRetryAfter, so a stream of callers does not each send one to a daemon that does not answer it.
	instanceFailedAt time.Time
	// instanceReadFailed says describe's read failed and instanceUID has not yet dated it.
	instanceReadFailed bool
	// titles caches the titles of Issues read for a list that names them, by Issue UID: a detail's Links and a page of Runs (see issueTitles).
	titles sync.Map
	// successors caches the Issue a duplicate or superseded close names, by closed Issue UID and revision (see closeSuccessor).
	successors sync.Map
}

type Target struct {
	Client *client.Client
	// Remote reports whether the daemon is remote; a client built from an explicit endpoint reads as local.
	Remote bool
}

type Locator func(ctx context.Context, workspace string) (Target, error)

const connectDeadline = 10 * time.Second

const noDaemonHint = "start the kata daemon (kata daemon start) or run `kata doctor`"

func LocateWithKata(ctx context.Context, workspace string) (Target, error) {
	c, err := client.Discover(ctx, client.DiscoverOptions{Workspace: workspace})
	if err != nil {
		if errors.Is(err, client.ErrDaemonUnavailable) {
			err = fmt.Errorf("%w\n%s", err, noDaemonHint)
		}
		return Target{}, err
	}
	discovered, _ := c.Discovered()
	return Target{Client: c, Remote: discovered.Remote}, nil
}

func connect(ctx context.Context, target Target) (*Client, error) {
	c := target.Client
	normalized, err := readVersion(ctx, c)
	if err != nil {
		if _, refused := errors.AsType[versionRefused](err); refused {
			return nil, err
		}
		noStatus := client.StatusCode(err) == 0
		err = daemonError(err)
		if noStatus {
			err = unreachableError{fmt.Errorf("%w\n%s", err, noDaemonHint)}
		}
		return nil, err
	}
	kind := model.DaemonLocal
	if target.Remote {
		kind = model.DaemonRemote
	}
	return &Client{Client: c, kind: kind, version: normalized}, nil
}

// unreachableError marks a failure to reach the daemon at all: the connection was refused or the ping got no answer, as against
// a daemon that answered with a refusal.
type unreachableError struct{ error }

func (e unreachableError) Unwrap() error { return e.error }

// DaemonUnreachable says err is the connection's failure, from the gateway's own connect and locate steps: no daemon answered. A
// daemon that answered with any status, or a call that ran out of its budget after connecting, is not.
func DaemonUnreachable(err error) bool {
	_, marked := errors.AsType[unreachableError](err)
	return marked || errors.Is(err, client.ErrDaemonUnavailable)
}

// versionRefused is a ping that answered with a daemon tern-kata cannot work with: a version it cannot read, or one older than it
// supports.
type versionRefused struct{ error }

func (e versionRefused) Unwrap() error { return e.error }

// readVersion pings the daemon and returns its release as a semver with a leading v, or versionRefused for a release the Pane
// cannot use.
func readVersion(ctx context.Context, c *client.Client) (string, error) {
	ping, err := c.PingWithResponse(ctx)
	if err != nil {
		return "", err
	}
	version := ping.JSON200.Version
	normalized := "v" + strings.TrimPrefix(version, "v")
	if !semver.IsValid(normalized) {
		return "", versionRefused{fmt.Errorf("cannot verify kata daemon version %q; tern-kata requires %s or newer", version, worker.MinKataVersion)}
	}
	if !kataversion.AtLeast(normalized, worker.MinKataVersion) {
		return "", versionRefused{fmt.Errorf("kata daemon %s is too old; tern-kata requires %s or newer; upgrade kata", version, worker.MinKataVersion)}
	}
	return normalized, nil
}

// refreshVersion pings the daemon again and keeps the release it answers with, so a daemon replaced by another version while the
// connection stayed cached stops getting requests only the old one understood. It reports the release now held. A versionRefused
// error means the daemon runs a release the Pane cannot use, and the caller drops the connection; any other error says nothing about
// the connection, which keeps the release it had.
func (c *Client) refreshVersion(ctx context.Context) (string, error) {
	normalized, err := readVersion(ctx, c.Client)
	if err != nil {
		return "", err
	}
	c.versionMu.Lock()
	c.version = normalized
	c.versionMu.Unlock()
	return normalized, nil
}

func (c *Client) daemonVersion() string {
	c.versionMu.RLock()
	defer c.versionMu.RUnlock()
	return c.version
}

// atLeast reports whether the daemon is at least floor, a semver with a leading v, by the version it answered its ping with. The
// version counts by its base release (kataversion.Base): a build after a tag (v0.27.0-3-gabc) counts as that tag. A version that
// cannot be read counts as older, so a feature is used only once the daemon has said it has it; model.DaemonOlderThan reads an
// unknown version as new, since it refuses a daemon for its age only when that age is known.
func (c *Client) atLeast(floor string) bool {
	return kataversion.AtLeast(c.daemonVersion(), floor)
}

// unixSocketHost is the host kata's client names in every request it sends over a daemon's Unix socket: a reserved .invalid
// name, which no network address answers to.
const unixSocketHost = "kata.invalid"

// plainOverSocket asks for an uncompressed answer when the request goes over a daemon's Unix socket. kata gzips every JSON answer
// to a client that accepts gzip, and Go's transport accepts it unasked; over a socket that costs the daemon a compress and the
// Pane a decompress of every snapshot, and a snapshot read takes longer for it. Over TCP, loopback included, gzip stays: there
// the plain body is the slower read. Should kata name its socket requests differently, every read simply stays compressed.
func plainOverSocket(_ context.Context, req *http.Request) error {
	if req.URL.Host == unixSocketHost {
		req.Header.Set("Accept-Encoding", "identity")
	}
	return nil
}

// moreChildrenCommand matches the CLI command kata ends a long list of open children with; the Pane keeps the count.
var moreChildrenCommand = regexp.MustCompile(`(?m)^(  \.\.\. \(\d+ more), see .*\)$`)

// daemonError is the text the Pane shows for any daemon failure: kata's message, then its recovery hint on its
// own line, without the status-and-code prefix kata's error type carries. A kata failure with no message shows the
// status text, or kata's code when there is no status. A parent's close refused over open children shows the message
// alone: it lists the children, the hint only repeats their refs, and both name a CLI command.
func daemonError(err error) error {
	envelope, ok := errors.AsType[g.ErrorEnvelope](err)
	if !ok {
		return err
	}
	message := envelope.ErrorData.Message
	if envelope.ErrorData.Code == "cron_permission_denied" {
		// kata's hint names the missing grant and how to read the policy.
		message = "The daemon owner limits who may change cron jobs or report their runs in this Project, and you are not among them."
	}
	if message == "" {
		status := client.StatusCode(err)
		if status == 0 {
			status = int(envelope.Status)
		}
		if message = http.StatusText(status); message == "" {
			message = envelope.ErrorData.Code
		}
	}
	if message == "" {
		return err
	}
	if envelope.ErrorData.Code == "parent_has_open_children" {
		message = moreChildrenCommand.ReplaceAllString(message, "$1)")
	} else if hint := envelope.ErrorData.Hint; hint != nil && *hint != "" {
		message += "\n" + *hint
	}
	if refusesWrite(envelope) {
		return writeRefused{errors.New(message)}
	}
	return errors.New(message)
}

// refusesWrite says kata refused because the connection takes no writes: a read-only token (403 token_read_only), or a daemon run
// with --insecure-readonly, whose 401 has the code of a missing token and says so only in its message.
func refusesWrite(envelope g.ErrorEnvelope) bool {
	return envelope.ErrorData.Code == "token_read_only" ||
		envelope.ErrorData.Code == "auth_required" && strings.Contains(envelope.ErrorData.Message, "--insecure-readonly")
}

// writeRefused is daemonError's text of such a refusal, which errors.Is reads as model.ErrWriteRefused.
type writeRefused struct{ error }

func (writeRefused) Is(target error) bool { return target == model.ErrWriteRefused }

func daemonCode(err error) string {
	envelope, _ := errors.AsType[g.ErrorEnvelope](err)
	return envelope.ErrorData.Code
}
