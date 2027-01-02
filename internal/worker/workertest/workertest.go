// Package workertest holds what tests of the worker (and of the CLI around it) share: kata in process, a stub agent
// program, a manual clock and builders for Projects and jobs. Production code never imports it.
package workertest

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"go.kenn.io/kata"
	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"
)

type Daemon struct {
	Client *client.Client
	Kata   *worker.Kata
	Server *httptest.Server

	mu       sync.Mutex
	rules    []*rule
	requests []string
	inflight int
	peak     int // the most calls the client had out at once, see countingTransport
	gate     *Gate
	failing  func(*http.Request) bool
}

// Gate holds every request its match accepts until the test lets it through, so a test can freeze the worker at a
// chosen call to kata and run another request meanwhile.
type Gate struct {
	match func(*http.Request) bool
	// Arrived receives one value per held request (never blocks the daemon: it is buffered).
	Arrived chan struct{}
	pass    chan struct{}
	open    chan struct{}
	once    sync.Once
}

func (d *Daemon) Hold(match func(*http.Request) bool) *Gate {
	g := &Gate{match: match, Arrived: make(chan struct{}, 64), pass: make(chan struct{}, 64), open: make(chan struct{})}
	d.mu.Lock()
	d.gate = g
	d.mu.Unlock()
	return g
}

func (g *Gate) Release() { g.pass <- struct{}{} }

func (g *Gate) Open() { g.once.Do(func() { close(g.open) }) }

// Fail answers 503 to every request match accepts until Heal.
func (d *Daemon) Fail(match func(*http.Request) bool) {
	d.mu.Lock()
	d.failing = match
	d.mu.Unlock()
}

func (d *Daemon) Heal() { d.Fail(nil) }

func (d *Daemon) intercept(w http.ResponseWriter, r *http.Request) (served bool) {
	d.mu.Lock()
	g, failing := d.gate, d.failing
	d.mu.Unlock()
	if g != nil && g.match(r) {
		select {
		case g.Arrived <- struct{}{}:
		default:
		}
		select {
		case <-g.pass:
		case <-g.open:
		case <-r.Context().Done():
			return true
		}
	}
	if failing != nil && failing(r) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return true
	}
	return false
}

type rule struct {
	match  func(*http.Request) bool
	handle func(w http.ResponseWriter, r *http.Request, next http.Handler)
}

// stubDir holds what is built once for the whole test binary, the stub agent and the database StartKata copies; empty
// when the binary has no Main.
var stubDir string

// Main runs a test binary's tests (call it from TestMain as os.Exit(workertest.Main(m))) after pointing kata's
// discovery variables away from the real daemon, once for the binary, so tests using StartKata can run in parallel.
// It also owns the folder of what is built once, on first use (BuildStub, StartKata), and removes it at the end.
func Main(m *testing.M) int {
	dir, err := os.MkdirTemp("", "workertest")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.Mkdir(filepath.Join(dir, "kata-home"), 0o700); err != nil {
		panic(err)
	}
	for k, v := range map[string]string{"KATA_HOME": filepath.Join(dir, "kata-home"), "KATA_SERVER": "", "KATA_AUTH_TOKEN": ""} {
		if err := os.Setenv(k, v); err != nil {
			panic(err)
		}
	}
	stubDir = dir
	return m.Run()
}

func openKata(path string) (*kata.Service, error) {
	return kata.New(context.Background(), kata.Config{DSN: path, Auth: kata.AuthConfig{TrustCallerAuthentication: true}})
}

// newDB is the content of a database kata has just created, made once per test binary: under the race detector creating
// its schema is a large part of a run's CPU time.
var newDB = sync.OnceValues(func() ([]byte, error) {
	path := filepath.Join(stubDir, "new.db")
	service, err := openKata(path)
	if err != nil {
		return nil, err
	}
	if err := service.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path) // the driver kata registers
	if err != nil {
		return nil, err
	}
	// Without these rows kata gives each copy an instance of its own when it opens it; pins compare instances.
	_, err = db.Exec(`DELETE FROM meta WHERE key IN ('instance_uid', 'instance_created_at')`)
	if err := errors.Join(err, db.Close()); err != nil {
		return nil, err
	}
	// The copies are of the main file only, so nothing may be left in the write-ahead log.
	if wal, err := os.Stat(path + "-wal"); err == nil && wal.Size() > 0 {
		return nil, fmt.Errorf("%s-wal still holds %d bytes", path, wal.Size())
	}
	return os.ReadFile(path)
})

// StartKata starts kata in process. Its ping reports 0.25.0, as the in-process service reports no version. The test
// binary's TestMain must call Main, which keeps kata's discovery variables away from the real daemon.
func StartKata(t *testing.T) *Daemon {
	t.Helper()
	if stubDir == "" {
		t.Fatal("workertest.StartKata needs workertest.Main: call it from the test binary's TestMain")
	}
	content, err := newDB()
	if err != nil {
		t.Fatalf("creating the database to copy: %v", err)
	}
	path := filepath.Join(t.TempDir(), "kata.db")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	service, err := openKata(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })
	handler := service.Handler()
	d := &Daemon{}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/ping" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "service": "kata", "version": "0.25.0"})
			return
		}
		if d.intercept(w, r) {
			return
		}
		handler.ServeHTTP(w, r)
	})
	d.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		d.requests = append(d.requests, r.Method+" "+r.URL.Path)
		var intercepted func(http.ResponseWriter, *http.Request, http.Handler)
		for _, rule := range d.rules {
			if rule.match(r) {
				intercepted = rule.handle
				break
			}
		}
		d.mu.Unlock()
		if intercepted != nil {
			// kata gzips a large answer for a client that accepts gzip, and Go's transport does unasked. An intercept
			// reads or rewrites what next recorded, so it must get plain JSON.
			r.Header.Del("Accept-Encoding")
			intercepted(w, r, next)
			return
		}
		next.ServeHTTP(w, r)
	}))
	t.Cleanup(d.Server.Close)
	c, err := client.New(d.Server.URL, client.WithHTTPClient(&http.Client{Transport: &countingTransport{d: d, next: http.DefaultTransport}}))
	if err != nil {
		t.Fatal(err)
	}
	d.Client, d.Kata = c, worker.NewKata(c)
	return d
}

// Intercept answers every request match accepts with handle instead of kata, until the returned function is called;
// handle may pass the request on through next. A handler that waits should also watch r.Context(), which ends when
// the caller gives up.
func (d *Daemon) Intercept(match func(*http.Request) bool, handle func(w http.ResponseWriter, r *http.Request, next http.Handler)) (remove func()) {
	r := &rule{match: match, handle: handle}
	d.mu.Lock()
	d.rules = append(d.rules, r)
	d.mu.Unlock()
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.rules = slices.DeleteFunc(d.rules, func(x *rule) bool { return x == r })
	}
}

func (d *Daemon) Requests(text string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, r := range d.requests {
		if strings.Contains(r, text) {
			n++
		}
	}
	return n
}

// PeakInFlight is the most requests (event streams aside) the Client had out at once: from the moment it handed one
// to the transport until its answer was read to its end or closed, whichever came first, or it failed. That is what
// the worker's limit on kata calls bounds. It is counted on the client because the test server also answers requests
// that other clients send to its port, and a count taken in the server would include them.
func (d *Daemon) PeakInFlight() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.peak
}

func (d *Daemon) Project(t *testing.T, name string) worker.Project {
	t.Helper()
	actor := "tester"
	r, err := d.Client.InitProjectWithResponse(context.Background(), &g.InitProjectRequestOptions{Body: &g.InitProjectBody{Name: &name, Actor: &actor}})
	if err != nil {
		t.Fatalf("creating Project %s: %v", name, err)
	}
	p := r.JSON200.Project
	return worker.Project{ID: p.ID, UID: p.UID, Name: p.Name, Revision: p.Revision}
}

// Job describes a prompt job to create. Zero values give an enabled manual-trigger job with a per-run Issue.
type Job struct {
	Name     string
	Prompt   string
	Workflow string
	Profile  string
	Adapter  string
	// PersistentAgent is options.persistent_agent: the name of a running agent to wake instead of starting one.
	PersistentAgent string
	// MaxCost is options.max_cost, left out when nil.
	MaxCost    any
	Conditions map[string]any
	// Inputs and InputValues are options.inputs (name to declaration) and options.input_values.
	Inputs      map[string]any
	InputValues map[string]any
	Checkout    string
	IssueTitle  string
	ExistingUID string // an Issue the job reports to, instead of a per-run Issue
	Overlap     string
	Timeout     int64
	Secrets     map[string]string
	// Trigger defaults to manual.
	Trigger cronjob.Trigger
	// Catchup defaults to skip; GraceSeconds to 60.
	Catchup      string
	GraceSeconds *int64
	Disabled     bool
	// Notify makes the job a notify job on ExistingUID (or on Trigger.IssueUID for an Issue-date trigger) instead of a
	// prompt job.
	Notify                          *Notify
	ScheduledOffset, DeadlineOffset *int64
}

// Notify is a notify action: the inbox address (or "current-owner-or-author") and the text.
type Notify struct{ Recipient, Message string }

func Seconds(n int64) *int64 { return &n }

func (j Job) definition() g.CronJobDefinition {
	if j.Overlap == "" {
		j.Overlap = "allow"
	}
	if j.Catchup == "" {
		j.Catchup = "skip"
	}
	if j.GraceSeconds == nil {
		j.GraceSeconds = ptr(int64(60))
	}
	policy := &g.IssuePolicy{Kind: "per-run", Title: ptr(cmp.Or(j.IssueTitle, "Run of "+j.Name)), Body: ptr("job body"), ScheduledOffsetSeconds: j.ScheduledOffset, DeadlineOffsetSeconds: j.DeadlineOffset}
	if j.ExistingUID != "" {
		policy = &g.IssuePolicy{Kind: "existing", UID: &j.ExistingUID}
	}
	trigger := g.Trigger{Kind: cmp.Or(string(j.Trigger.Kind), "manual")}
	if t := j.Trigger; t.Kind != "" && t.Kind != cronjob.TriggerManual {
		trigger.Cron, trigger.At, trigger.Timezone = optional(t.Cron), optional(t.At), optional(t.Timezone)
		if t.IntervalSeconds != 0 {
			trigger.IntervalSeconds = &t.IntervalSeconds
		}
		trigger.IssueUID = optional(t.IssueUID)
		if t.Kind == cronjob.TriggerIssueDeadline {
			trigger.LeadSeconds = &t.LeadSeconds
		}
	}
	def := g.CronJobDefinition{
		Version: 1, Kind: "job", Enabled: !j.Disabled, Trigger: trigger,
		Action: g.Action{Kind: "execute", Prompt: &j.Prompt}, Issue: policy, Overlap: j.Overlap, Catchup: j.Catchup, GraceSeconds: j.GraceSeconds,
		SecretRefs: j.Secrets,
	}
	if n := j.Notify; n != nil {
		def.Action = g.Action{Kind: "notify", Recipient: &n.Recipient, Message: optional(n.Message)}
		def.Issue, def.GraceSeconds = nil, j.GraceSeconds
		if j.ExistingUID != "" {
			def.Issue = &g.IssuePolicy{Kind: "existing", UID: &j.ExistingUID}
		}
	}
	if j.Workflow != "" {
		def.Action = g.Action{Kind: "execute", WorkflowUID: &j.Workflow}
	}
	for key, value := range map[string]string{"profile": j.Profile, "adapter": j.Adapter, "persistent_agent": j.PersistentAgent} {
		if value == "" {
			continue
		}
		if def.Options == nil {
			def.Options = map[string]any{}
		}
		def.Options[key] = value
	}
	if j.MaxCost != nil {
		if def.Options == nil {
			def.Options = map[string]any{}
		}
		def.Options["max_cost"] = j.MaxCost
	}
	if j.Conditions != nil {
		if def.Options == nil {
			def.Options = map[string]any{}
		}
		def.Options["conditions"] = j.Conditions
	}
	for key, value := range map[string]map[string]any{"inputs": j.Inputs, "input_values": j.InputValues} {
		if value == nil {
			continue
		}
		if def.Options == nil {
			def.Options = map[string]any{}
		}
		def.Options[key] = value
	}
	if j.Checkout != "" {
		def.CheckoutKey = &j.Checkout
	}
	if j.Timeout > 0 {
		def.TimeoutSeconds = &j.Timeout
	}
	return def
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (d *Daemon) CreateJob(t *testing.T, p worker.Project, j Job) cronjob.Job {
	t.Helper()
	actor := "tester"
	if _, err := d.Client.CreateCronJobWithResponse(context.Background(), &g.CreateCronJobRequestOptions{
		PathParams: &g.CreateCronJobPath{ProjectID: p.ID}, Body: &g.CreateCronJobBody{Actor: &actor, Name: j.Name, Definition: j.definition()},
	}); err != nil {
		t.Fatalf("creating job %s: %v", j.Name, err)
	}
	return d.findJob(t, p, j.Name)
}

// ReplaceJob edits a job the way the Jobs Page does: the whole definition is replaced by j's, on the version found.
func (d *Daemon) ReplaceJob(t *testing.T, p worker.Project, found cronjob.Job, j Job) cronjob.Job {
	t.Helper()
	actor := "tester"
	if _, err := d.Client.ReplaceCronJobWithResponse(context.Background(), &g.ReplaceCronJobRequestOptions{
		PathParams: &g.ReplaceCronJobPath{ProjectID: p.ID, CronUID: found.UID},
		Body:       &g.ReplaceCronJobBody{Actor: &actor, Name: found.Name, Definition: j.definition(), ExpectedEventUID: &found.DefinitionEventUID},
	}); err != nil {
		t.Fatalf("replacing job %s: %v", found.Name, err)
	}
	return d.findJob(t, p, found.Name)
}

func (d *Daemon) findJob(t *testing.T, p worker.Project, name string) cronjob.Job {
	t.Helper()
	list, err := d.Kata.Jobs(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, found := range list.Jobs {
		if found.Name == name {
			return found
		}
	}
	t.Fatalf("job %s not listed", name)
	return cronjob.Job{}
}

// PauseProject pauses the Project's cron in kata with reason, as `kata cron pause` does.
func (d *Daemon) PauseProject(t *testing.T, p worker.Project, reason string) {
	t.Helper()
	actor := "tester"
	if err := d.onRevision(t, p, func(etag *string) error {
		_, err := d.Client.PauseCronProjectWithResponse(context.Background(), &g.PauseCronProjectRequestOptions{
			PathParams: &g.PauseCronProjectPath{ProjectID: p.ID},
			Body:       &g.PauseCronProjectBody{Actor: &actor, Reason: &reason},
			Header:     &g.PauseCronProjectHeaders{IfMatch: etag},
		})
		return err
	}); err != nil {
		t.Fatalf("pausing Project %s: %v", p.Name, err)
	}
}

// ResumeProject resumes the Project's cron; discardMissed drops the occurrences that came due while it was paused.
func (d *Daemon) ResumeProject(t *testing.T, p worker.Project, discardMissed bool) {
	t.Helper()
	actor := "tester"
	if err := d.onRevision(t, p, func(etag *string) error {
		_, err := d.Client.ResumeCronProjectWithResponse(context.Background(), &g.ResumeCronProjectRequestOptions{
			PathParams: &g.ResumeCronProjectPath{ProjectID: p.ID},
			Query:      &g.ResumeCronProjectQuery{DiscardMissed: &discardMissed},
			Body:       &g.ResumeCronProjectBody{Actor: &actor},
			Header:     &g.ResumeCronProjectHeaders{IfMatch: etag},
		})
		return err
	}); err != nil {
		t.Fatalf("resuming Project %s: %v", p.Name, err)
	}
}

// onRevision runs write with the Project's current revision as its If-Match. A running worker writes the Project too
// (its lease), so a write that lost that race reads the revision again.
func (d *Daemon) onRevision(t *testing.T, p worker.Project, write func(etag *string) error) error {
	t.Helper()
	for attempt := 1; ; attempt++ {
		fresh, err := d.Kata.Project(context.Background(), p.ID)
		if err != nil {
			t.Fatal(err)
		}
		etag := `"rev-` + strconv.FormatInt(fresh.Revision, 10) + `"`
		err = write(&etag)
		if envelope, ok := errors.AsType[g.ErrorEnvelope](err); !ok || envelope.ErrorData.Code != "revision_conflict" || attempt == 10 {
			return err
		}
	}
}

// PauseJob turns a job off in kata, as `kata cron job pause` does.
func (d *Daemon) PauseJob(t *testing.T, p worker.Project, job cronjob.Job) {
	t.Helper()
	actor := "tester"
	if _, err := d.Client.PauseCronJobWithResponse(context.Background(), &g.PauseCronJobRequestOptions{
		PathParams: &g.PauseCronJobPath{ProjectID: p.ID, CronUID: job.UID},
		Body:       &g.PauseCronJobBody{Actor: &actor},
	}); err != nil {
		t.Fatalf("pausing job %s: %v", job.Name, err)
	}
}

// ResumeJob turns a job back on in kata; discardMissed drops the occurrences that came due while it was off.
func (d *Daemon) ResumeJob(t *testing.T, p worker.Project, job cronjob.Job, discardMissed bool) {
	t.Helper()
	actor := "tester"
	if _, err := d.Client.ResumeCronJobWithResponse(context.Background(), &g.ResumeCronJobRequestOptions{
		PathParams: &g.ResumeCronJobPath{ProjectID: p.ID, CronUID: job.UID},
		Body:       &g.ResumeCronJobBody{Actor: &actor, DiscardMissed: &discardMissed},
	}); err != nil {
		t.Fatalf("resuming job %s: %v", job.Name, err)
	}
}

// RequestRun asks kata for a run of the job, as `kata cron job request-run` does, and returns the request's uid.
func (d *Daemon) RequestRun(t *testing.T, p worker.Project, job cronjob.Job) string {
	t.Helper()
	id, err := client.NewCronUID()
	if err != nil {
		t.Fatal(err)
	}
	actor := "tester"
	if _, err := d.Client.RequestCronJobRunWithResponse(context.Background(), &g.RequestCronJobRunRequestOptions{
		PathParams: &g.RequestCronJobRunPath{ProjectID: p.ID, CronUID: job.UID}, Body: &g.CronRequestBody{Actor: &actor, UID: id},
	}); err != nil {
		t.Fatalf("requesting a run of job %s: %v", job.Name, err)
	}
	return id
}

// RequestCancel asks kata to cancel a running run, as `kata cron run request-cancel` does, and returns the request's uid.
func (d *Daemon) RequestCancel(t *testing.T, p worker.Project, runUID string) string {
	t.Helper()
	id, err := client.NewCronUID()
	if err != nil {
		t.Fatal(err)
	}
	actor := "tester"
	if _, err := d.Client.RequestCronRunCancelWithResponse(context.Background(), &g.RequestCronRunCancelRequestOptions{
		PathParams: &g.RequestCronRunCancelPath{ProjectID: p.ID, RunUID: runUID}, Body: &g.CronRequestBody{Actor: &actor, UID: id},
	}); err != nil {
		t.Fatalf("requesting the cancel of run %s: %v", runUID, err)
	}
	return id
}

// RequestState is kata's state of a request ("pending", "answered", "expired"), empty when kata lists none.
func (d *Daemon) RequestState(t *testing.T, p worker.Project, requestUID string) string {
	t.Helper()
	r, err := d.Client.ListCronRequestsWithResponse(context.Background(), &g.ListCronRequestsRequestOptions{PathParams: &g.ListCronRequestsPath{ProjectID: p.ID}})
	if err != nil {
		t.Fatalf("listing requests: %v", err)
	}
	for _, q := range r.JSON200.Requests {
		if q.UID == requestUID && q.State != nil {
			return *q.State
		}
	}
	return ""
}

func (d *Daemon) PlanningDates(t *testing.T, p worker.Project, issueUID string) (scheduled, deadline time.Time) {
	t.Helper()
	r, err := d.Client.IssuePlanningDatesWithResponse(context.Background(), &g.IssuePlanningDatesRequestOptions{PathParams: &g.IssuePlanningDatesPath{ProjectID: p.ID, Ref: issueUID}})
	if err != nil {
		t.Fatalf("reading the planning dates of %s: %v", issueUID, err)
	}
	if s := r.JSON200.ScheduledOn; s != nil {
		scheduled = s.Instant
	}
	if dl := r.JSON200.DeadlineOn; dl != nil {
		deadline = dl.Instant
	}
	return scheduled, deadline
}

// SetIssueDate sets the Issue's scheduled_on or deadline_on to the minute containing t, read by kata as UTC.
func (d *Daemon) SetIssueDate(t *testing.T, p worker.Project, issueUID, field string, at time.Time) {
	t.Helper()
	d.patchIssueDate(t, p, issueUID, field, at.UTC().Format("2006-01-02T15:04"))
}

func (d *Daemon) ClearIssueDate(t *testing.T, p worker.Project, issueUID, field string) {
	t.Helper()
	d.patchIssueDate(t, p, issueUID, field, nil)
}

func (d *Daemon) patchIssueDate(t *testing.T, p worker.Project, issueUID, field string, value any) {
	t.Helper()
	actor := "tester"
	if _, err := d.Client.PatchIssueMetadataWithResponse(context.Background(), &g.PatchIssueMetadataRequestOptions{
		PathParams: &g.PatchIssueMetadataPath{ProjectID: p.ID, Ref: issueUID}, Body: &g.PatchIssueMetadataBody{Actor: &actor, Patch: map[string]any{field: value}},
	}); err != nil {
		t.Fatalf("setting %s of %s: %v", field, issueUID, err)
	}
}

// PatchIssueMetadata writes patch into the Issue's metadata as a person's command would; a nil value removes its key.
func (d *Daemon) PatchIssueMetadata(t *testing.T, p worker.Project, issueUID string, patch map[string]any) {
	t.Helper()
	actor := "tester"
	if _, err := d.Client.PatchIssueMetadataWithResponse(context.Background(), &g.PatchIssueMetadataRequestOptions{
		PathParams: &g.PatchIssueMetadataPath{ProjectID: p.ID, Ref: issueUID}, Body: &g.PatchIssueMetadataBody{Actor: &actor, Patch: patch},
	}); err != nil {
		t.Fatalf("patching the metadata of %s: %v", issueUID, err)
	}
}

func (d *Daemon) SetSomeday(t *testing.T, p worker.Project, issueUID string, someday bool) {
	t.Helper()
	if someday {
		d.patchIssueDate(t, p, issueUID, "someday", true)
		return
	}
	d.patchIssueDate(t, p, issueUID, "someday", nil)
}

func (d *Daemon) InboxRequest(t *testing.T, p worker.Project, issueUID, recipient string) (from, message string, ok bool) {
	t.Helper()
	r, err := d.Client.ShowIssueWithResponse(context.Background(), &g.ShowIssueRequestOptions{PathParams: &g.ShowIssuePath{ProjectID: p.ID, Ref: issueUID}})
	if err != nil {
		t.Fatalf("reading Issue %s: %v", issueUID, err)
	}
	slot, _ := r.JSON200.Issue.Metadata["notify."+base64.RawURLEncoding.EncodeToString([]byte(recipient))].(map[string]any)
	if slot == nil {
		return "", "", false
	}
	from, _ = slot["from"].(string)
	message, _ = slot["message"].(string)
	return from, message, true
}

// CreateNativeJob creates a recurring-child job under parent, which kata's daemon delivers and the worker never runs.
func (d *Daemon) CreateNativeJob(t *testing.T, p worker.Project, name, parentUID string) cronjob.Job {
	t.Helper()
	actor := "tester"
	def := g.CronJobDefinition{
		Version: 1, Kind: "job", Enabled: true, Trigger: g.Trigger{Kind: "interval", IntervalSeconds: ptr(int64(3600))},
		Action:  g.Action{Kind: "notify", Recipient: ptr("current-owner-or-author")},
		Issue:   &g.IssuePolicy{Kind: "per-run", ParentUID: &parentUID, Title: ptr("Child")},
		Overlap: "allow", Catchup: "all",
	}
	if _, err := d.Client.CreateCronJobWithResponse(context.Background(), &g.CreateCronJobRequestOptions{
		PathParams: &g.CreateCronJobPath{ProjectID: p.ID}, Body: &g.CreateCronJobBody{Actor: &actor, Name: name, Definition: def},
	}); err != nil {
		t.Fatalf("creating native job: %v", err)
	}
	return d.findJob(t, p, name)
}

func (d *Daemon) Issue(t *testing.T, p worker.Project, title string) worker.Issue {
	t.Helper()
	issue, err := d.Kata.CreateIssue(context.Background(), p.ID, "tester", "", title, "body", nil)
	if err != nil {
		t.Fatal(err)
	}
	return issue
}

func (d *Daemon) CloseIssue(t *testing.T, p worker.Project, issueUID string) {
	t.Helper()
	reason := g.CloseActionRequestBodyReason("done")
	protocol := g.CloseActionRequestBodyRetryProtocol("close-v1")
	source := g.CloseActionRequestBodySource("tui")
	actor, key := "tester", "close-"+issueUID
	if _, err := d.Client.CloseIssueWithResponse(context.Background(), &g.CloseIssueRequestOptions{
		PathParams: &g.CloseIssuePath{ProjectID: p.ID, Ref: issueUID}, Header: &g.CloseIssueHeaders{IdempotencyKey: &key},
		Body: &g.CloseIssueBody{Actor: &actor, Reason: &reason, RetryProtocol: &protocol, Source: &source},
	}); err != nil {
		t.Fatalf("closing Issue %s: %v", issueUID, err)
	}
}

func ptr[T any](v T) *T { return &v }

var (
	stubOnce sync.Once
	stubPath string
	stubErr  error
)

func BuildStub(t *testing.T) string {
	t.Helper()
	stubOnce.Do(func() {
		// By import path from the test's package directory: -trimpath leaves runtime.Caller no real source path.
		stubPath = filepath.Join(stubDir, "stub")
		if runtime.GOOS == "windows" {
			stubPath += ".exe"
		}
		cmd := exec.Command("go", "build", "-o", stubPath, "github.com/Dangerboi/tern-kata/internal/worker/workertest/stub")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if output, err := cmd.CombinedOutput(); err != nil {
			stubErr = fmt.Errorf("%w\n%s", err, output)
		}
	})
	if stubErr != nil {
		t.Fatalf("building the stub agent: %v", stubErr)
	}
	return stubPath
}

type ManualClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters []waiter
}

type waiter struct {
	at time.Time
	ch chan time.Time
}

// NewManualClock starts at the real now, so timestamps kata also stamps stay comparable.
func NewManualClock() *ManualClock {
	return &ManualClock{now: time.Now().UTC().Truncate(time.Millisecond)}
}

func (c *ManualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *ManualClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	if d <= 0 {
		ch <- c.now
		return ch
	}
	c.waiters = append(c.waiters, waiter{at: c.now.Add(d), ch: ch})
	return ch
}

func (c *ManualClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	kept := c.waiters[:0]
	for _, w := range c.waiters {
		if !w.at.After(c.now) {
			w.ch <- c.now
		} else {
			kept = append(kept, w)
		}
	}
	c.waiters = kept
}

func WriteConfig(t *testing.T, toml string) worker.Dirs {
	t.Helper()
	dirs := worker.Dirs{Config: t.TempDir(), State: shortTemp(t)}
	if err := os.WriteFile(dirs.ConfigPath(), []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	return dirs
}

// shortTemp is a folder whose path is short enough for a unix socket.
func shortTemp(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "tk") //nolint:usetesting // t.TempDir's path is too long for a unix socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

type Step struct {
	Key     string
	Command string
	Argv    []string
	Prompt  string
	After   []string
	Retries int64
	Options map[string]any
}

func (d *Daemon) CreateWorkflow(t *testing.T, p worker.Project, name string, steps ...Step) worker.Workflow {
	t.Helper()
	return d.CreateWorkflowWithOptions(t, p, name, nil, steps...)
}

// CreateWorkflowWithOptions is CreateWorkflow with the workflow's options (its typed inputs, for one).
func (d *Daemon) CreateWorkflowWithOptions(t *testing.T, p worker.Project, name string, options map[string]any, steps ...Step) worker.Workflow {
	t.Helper()
	actor := "tester"
	def := g.CronWorkflowDefinition{Version: 1, About: ptr("workflow about"), Options: options}
	for _, s := range steps {
		step := g.CronWorkflowStep{Key: s.Key, Kind: "prompt", Prompt: optional(s.Prompt), After: s.After, Options: s.Options}
		if s.Command != "" {
			step.Kind, step.Command = "command", &s.Command
		}
		if s.Argv != nil {
			step.Kind, step.Argv = "argv", s.Argv
		}
		if s.Retries > 0 {
			step.Retries = &s.Retries
		}
		def.Steps = append(def.Steps, step)
	}
	r, err := d.Client.CreateCronWorkflowWithResponse(context.Background(), &g.CreateCronWorkflowRequestOptions{
		PathParams: &g.CreateCronWorkflowPath{ProjectID: p.ID}, Body: &g.CreateCronWorkflowBody{Actor: &actor, Name: name, Definition: def},
	})
	if err != nil || r.JSON201 == nil {
		t.Fatalf("creating workflow %s: %v (%d %s)", name, err, r.StatusCode, r.Body)
	}
	wf, err := d.Kata.Workflow(context.Background(), p.ID, r.JSON201.Workflow.UID)
	if err != nil {
		t.Fatal(err)
	}
	return wf
}

// EditIssue changes an Issue's title and owner as a person would; an empty argument leaves that field alone.
func (d *Daemon) EditIssue(t *testing.T, p worker.Project, issueUID, title, owner string) {
	t.Helper()
	actor := "tester"
	body := &g.EditIssueBody{Actor: &actor}
	if title != "" {
		body.Title = &title
	}
	if owner != "" {
		body.Owner = &owner
	}
	_, err := d.Client.EditIssueWithResponse(context.Background(), &g.EditIssueRequestOptions{
		PathParams: &g.EditIssuePath{ProjectID: strconv.FormatInt(p.ID, 10), Ref: issueUID}, Body: body,
	})
	if err != nil {
		t.Fatalf("editing Issue %s: %v", issueUID, err)
	}
}

// countingTransport counts the requests its client has out: one starts when RoundTrip is called and ends when RoundTrip
// fails or the response body is read to its end or closed, whichever comes first. Event streams are left out.
type countingTransport struct {
	d    *Daemon
	next http.RoundTripper
}

func (t *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.Contains(r.URL.Path, "/events") {
		return t.next.RoundTrip(r)
	}
	t.d.mu.Lock()
	t.d.inflight++
	t.d.peak = max(t.d.peak, t.d.inflight)
	t.d.mu.Unlock()
	var once sync.Once
	done := func() {
		once.Do(func() {
			t.d.mu.Lock()
			t.d.inflight--
			t.d.mu.Unlock()
		})
	}
	resp, err := t.next.RoundTrip(r)
	if err != nil {
		done()
		return nil, err
	}
	resp.Body = &countedBody{ReadCloser: resp.Body, done: done}
	return resp, nil
}

type countedBody struct {
	io.ReadCloser
	done func()
}

func (b *countedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.done()
	}
	return n, err
}

func (b *countedBody) Close() error {
	b.done()
	return b.ReadCloser.Close()
}
