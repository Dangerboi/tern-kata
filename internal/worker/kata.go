package worker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/doordash-oss/oapi-codegen-dd/v3/pkg/runtime"
	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"
	"golang.org/x/mod/semver"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/cronjobclient"
	"github.com/Dangerboi/tern-kata/internal/kataversion"
	"github.com/Dangerboi/tern-kata/internal/teammate"
)

// Limits on the worker's calls (ADR-0004): at most four one-shot kata calls at once across Projects, each with a
// deadline that starts when it takes its slot. Event streams take no slot.
const (
	maxCalls        = 4
	callTimeout     = 60 * time.Second
	readAttempts    = 3
	firstReadRetry  = time.Second
	secondReadRetry = 2 * time.Second
)

// Kata is the worker's whole view of the daemon: kata's HTTP client behind the calls the worker makes (ADR-0001: the
// worker runs no `kata` binary). The worker's other files speak these model types, never the generated ones.
type Kata struct {
	c       *client.Client
	slots   chan struct{}
	timeout time.Duration
	retries [readAttempts - 1]time.Duration
	// teammate is the executor name every call sends as kata's teammate; empty when the executor is not a name kata takes.
	teammate string
}

type KataOption func(*Kata)

func WithCallTimeout(d time.Duration) KataOption { return func(k *Kata) { k.timeout = d } }

// WithTeammate makes every call carry name as the teammate kata records for the Issue writes. A name kata would refuse is
// dropped, and the calls go out as before.
func WithTeammate(name string) KataOption {
	return func(k *Kata) {
		if teammate.Valid(name) {
			k.teammate = name
		}
	}
}

func WithReadRetryDelays(first, second time.Duration) KataOption {
	return func(k *Kata) { k.retries = [readAttempts - 1]time.Duration{first, second} }
}

func NewKata(c *client.Client, opts ...KataOption) *Kata {
	k := &Kata{c: c, slots: make(chan struct{}, maxCalls), timeout: callTimeout, retries: [readAttempts - 1]time.Duration{firstReadRetry, secondReadRetry}}
	for _, o := range opts {
		o(k)
	}
	return k
}

// call runs one kata request inside a slot with its own deadline. A read-only request that ran out of time is tried
// again, up to three times in all, after the first and then the second retry delay; a mutation is never repeated here,
// its journal intent decides (ADR-0006).
func call[T any](ctx context.Context, k *Kata, readOnly bool, f func(context.Context) (T, error)) (T, error) {
	attempts := 1
	if readOnly {
		attempts = readAttempts
	}
	for attempt := 0; ; attempt++ {
		select {
		case k.slots <- struct{}{}:
		case <-ctx.Done():
			var zero T
			return zero, ctx.Err()
		}
		callCtx, cancel := context.WithTimeout(ctx, k.timeout)
		out, err := f(teammate.With(callCtx, k.teammate))
		expired := err != nil && callCtx.Err() != nil && ctx.Err() == nil
		cancel()
		<-k.slots
		if !expired {
			return out, err
		}
		if attempt+1 >= attempts {
			return out, fmt.Errorf("kata did not answer within %s: %w", k.timeout, err)
		}
		select {
		case <-time.After(k.retries[attempt]):
		case <-ctx.Done():
			return out, ctx.Err()
		}
	}
}

var (
	// ErrNotFound is kata's `not_found` for a Run, Issue or job that doesn't exist.
	ErrNotFound = errors.New("not found")
	// ErrConflict is a 409: a different identity or a stale revision.
	ErrConflict = errors.New("conflict")
	// ErrRevisionConflict is a 412: a conditional write lost to another writer.
	ErrRevisionConflict = errors.New("revision conflict")
)

type APIError struct {
	Status  int
	Code    string
	Message string
	// Data is the envelope's machine-readable detail for the code, nil when kata sent none.
	Data map[string]any
	kind error
}

func (e *APIError) Error() string { return e.Message }
func (e *APIError) Unwrap() error { return e.kind }

// Refused reports a 4xx other than a timeout or rate limit: kata understood the request and said no, so repeating
// it changes nothing (ADR-0002 `create_rejected`).
func (e *APIError) Refused() bool {
	return e.Status >= 400 && e.Status < 500 && e.Status != http.StatusRequestTimeout && e.Status != http.StatusTooManyRequests
}

// readMayPass is whether a failed read can succeed when tried again: kata or the network did not answer (a timeout, a
// stop that cut the read, a connection error, a 5xx, a 408 or 429). A refusal (403), a body that cannot be decoded or a missing document never passes.
func readMayPass(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true // a stop or a timeout cut the read, wherever in the client it surfaced
	}
	if e, ok := errors.AsType[*APIError](err); ok {
		return !e.Refused() && e.Status >= 400
	}
	if status := client.StatusCode(err); status != 0 {
		return status >= 500 || status == http.StatusRequestTimeout || status == http.StatusTooManyRequests
	}
	_, isNet := errors.AsType[net.Error](err)
	return isNet || errors.Is(err, io.ErrUnexpectedEOF)
}

func apiError(err error) error {
	if err == nil {
		return nil
	}
	envelope, ok := errors.AsType[g.ErrorEnvelope](err)
	if !ok {
		return err
	}
	status := client.StatusCode(err)
	if status == 0 {
		status = int(envelope.Status)
	}
	text := envelope.ErrorData.Message
	if envelope.ErrorData.Code == "cron_permission_denied" { // any run report or job write; kata's hint names the grant
		text = "the daemon owner limits who may change cron jobs or report their runs in this Project, and the worker's identity is not among them"
	}
	if hint := envelope.ErrorData.Hint; hint != nil && *hint != "" {
		text += " (" + *hint + ")"
	}
	if text == "" {
		text = http.StatusText(status)
	}
	e := &APIError{Status: status, Code: envelope.ErrorData.Code, Message: text, Data: envelope.ErrorData.Data}
	switch {
	case status == http.StatusNotFound && envelope.ErrorData.Code == "not_found":
		e.kind, e.Message = ErrNotFound, ErrNotFound.Error()+": "+text
	case status == http.StatusConflict:
		e.kind, e.Message = ErrConflict, ErrConflict.Error()+": "+text
	case status == http.StatusPreconditionFailed:
		e.kind, e.Message = ErrRevisionConflict, ErrRevisionConflict.Error()+": "+text
	}
	return e
}

func refused(err error) bool {
	e, ok := errors.AsType[*APIError](err)
	return ok && e.Refused()
}

// MinKataVersion is the oldest kata daemon the Pane and the Worker accept: kata v0.21 upgrades its database to schema 43, which older kata binaries cannot open.
const MinKataVersion = "v0.21.0"

type KataTooOldError struct{ Version string }

func (e *KataTooOldError) Error() string {
	return fmt.Sprintf("kata daemon %s is too old; the worker requires %s or newer; upgrade kata", e.Version, MinKataVersion)
}

func (k *Kata) Ping(ctx context.Context) (string, error) {
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.PingResp, error) { return k.c.PingWithResponse(ctx) })
	if err != nil {
		return "", apiError(err)
	}
	v := "v" + strings.TrimPrefix(r.JSON200.Version, "v")
	if !semver.IsValid(v) {
		return "", fmt.Errorf("cannot verify kata daemon version %q; the worker requires %s or newer", r.JSON200.Version, MinKataVersion)
	}
	if !kataversion.AtLeast(v, MinKataVersion) {
		return "", &KataTooOldError{Version: r.JSON200.Version}
	}
	return v, nil
}

// Project is a kata Project with its metadata, where the lease lives.
type Project struct {
	ID       int64
	UID      string
	Name     string
	Revision int64
	Metadata map[string]any
}

func projectOf(p g.ProjectOut) Project {
	return Project{ID: p.ID, UID: p.UID, Name: p.Name, Revision: p.Revision, Metadata: p.Metadata}
}

func (k *Kata) Projects(ctx context.Context) ([]Project, error) {
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.ListProjectsResp, error) {
		return k.c.ListProjectsWithResponse(ctx, &g.ListProjectsRequestOptions{})
	})
	if err != nil {
		return nil, apiError(err)
	}
	var out []Project
	for _, p := range r.JSON200.Projects {
		if p.DeletedAt == nil {
			out = append(out, projectOf(p))
		}
	}
	return out, nil
}

func (k *Kata) Project(ctx context.Context, id int64) (Project, error) {
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.ShowProjectResp, error) {
		return k.c.ShowProjectWithResponse(ctx, &g.ShowProjectRequestOptions{PathParams: &g.ShowProjectPath{ProjectID: id}})
	})
	if err != nil {
		return Project{}, apiError(err)
	}
	return projectOf(r.JSON200.Project), nil
}

// PatchProjectMetadata writes patch only while the Project is still at revision (ADR-0003).
func (k *Kata) PatchProjectMetadata(ctx context.Context, id, revision int64, actor string, patch map[string]any) error {
	etag := `"rev-` + strconv.FormatInt(revision, 10) + `"`
	_, err := call(ctx, k, false, func(ctx context.Context) (*g.PatchProjectMetadataResp, error) {
		return k.c.PatchProjectMetadataWithResponse(ctx, &g.PatchProjectMetadataRequestOptions{
			PathParams: &g.PatchProjectMetadataPath{ProjectID: id},
			Body:       &g.PatchProjectMetadataBody{Actor: actor, Patch: patch},
			Header:     &g.PatchProjectMetadataHeaders{IfMatch: &etag},
		})
	})
	if err != nil {
		return apiError(err)
	}
	return nil
}

// ExecutionPolicy is what the daemon lets this member execute of a replicated Project's cron jobs (kata's
// `cron_execution_not_enabled`): Mode is "all", "none" or "owned" (only jobs created by MemberActor). ObserveDenied is set
// when kata's capabilities say the worker's identity lacks the cron observe grant (kata v0.27), so kata would refuse every
// run it reports (`cron_permission_denied`); a daemon that reports no grants leaves it unset.
type ExecutionPolicy struct {
	Mode          string
	MemberActor   string
	Replica       bool
	ObserveDenied bool
}

// ProjectPause is a Project's cron pause in kata. Invalid is set when kata holds a pause it cannot read.
type ProjectPause struct {
	Reason  string
	By      string
	At      time.Time
	Invalid bool
}

type Capabilities struct {
	Features     []string
	ProjectUID   string
	Controls     []string
	Execution    *ExecutionPolicy
	ProjectPause *ProjectPause
}

func (c Capabilities) Has(feature string) bool { return slices.Contains(c.Features, feature) }

func projectPauseOf(reason string, by *string, at *time.Time, invalid *bool) *ProjectPause {
	p := &ProjectPause{Reason: reason, By: cronjobclient.Str(by)}
	if at != nil {
		p.At = *at
	}
	p.Invalid = invalid != nil && *invalid
	return p
}

// observeDenied reads kata's cron grants from the capabilities body (API 0.128.0). The generated type reads an absent
// `access`, as an older daemon sends, as no grants, so the body is read again to tell the two apart.
func observeDenied(body []byte) bool {
	var raw struct {
		Access *struct {
			Observe bool `json:"observe"`
		} `json:"access"`
	}
	return json.Unmarshal(body, &raw) == nil && raw.Access != nil && !raw.Access.Observe
}

func executionOf(e *g.CronExecutionPolicy) *ExecutionPolicy {
	if e == nil {
		return nil
	}
	return &ExecutionPolicy{Mode: string(e.Mode), MemberActor: cronjobclient.Str(e.MemberActor), Replica: e.Replica}
}

func (k *Kata) Capabilities(ctx context.Context, projectID int64) (Capabilities, error) {
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.GetCronCapabilitiesResp, error) {
		return k.c.GetCronCapabilitiesWithResponse(ctx, &g.GetCronCapabilitiesRequestOptions{PathParams: &g.GetCronCapabilitiesPath{ProjectID: projectID}})
	})
	if err != nil {
		return Capabilities{}, apiError(err)
	}
	b := r.JSON200
	c := Capabilities{Features: b.EventFeatures, ProjectUID: b.ProjectUID, Controls: b.Controls, Execution: executionOf(b.Execution)}
	if observeDenied(r.Body) {
		if c.Execution == nil { // no policy: Mode stays empty, which policyKey reads as none
			c.Execution = &ExecutionPolicy{}
		}
		c.Execution.ObserveDenied = true
	}
	if p := b.ProjectPause; p != nil {
		c.ProjectPause = projectPauseOf(p.Reason, p.PausedBy, p.PausedAt, p.Invalid)
	}
	return c, nil
}

type Instance struct {
	UID   string
	Actor string
}

func (k *Kata) Instance(ctx context.Context) (Instance, error) {
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.InstanceResp, error) { return k.c.InstanceWithResponse(ctx) })
	if err != nil {
		return Instance{}, apiError(err)
	}
	return Instance{UID: r.JSON200.InstanceUID, Actor: cronjobclient.Str(r.JSON200.Auth.Actor)}, nil
}

// Passover is a discard cutoff kata holds for a job: occurrences at or before Through were discarded by a person.
// Invalid is set when kata holds a cutoff it cannot read.
type Passover struct {
	Through time.Time
	Scope   string
	Invalid bool
}

// JobList is a Project's live jobs with the cron controls kata offers, the Project's pause and each job's discard cutoff
// (keyed by job uid).
type JobList struct {
	Jobs      []cronjob.Job
	Controls  []string
	Pause     *ProjectPause
	Passovers map[string]Passover
}

func (k *Kata) Jobs(ctx context.Context, projectID int64) (JobList, error) {
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.ListCronJobsResp, error) {
		return k.c.ListCronJobsWithResponse(ctx, &g.ListCronJobsRequestOptions{PathParams: &g.ListCronJobsPath{ProjectID: projectID}})
	})
	if err != nil {
		return JobList{}, apiError(err)
	}
	b := r.JSON200
	list := JobList{Jobs: make([]cronjob.Job, len(b.Jobs)), Controls: b.Controls}
	for i, j := range b.Jobs {
		list.Jobs[i] = cronjobclient.Job(j)
	}
	if p := b.ProjectPause; p != nil {
		list.Pause = projectPauseOf(p.Reason, p.PausedBy, p.PausedAt, p.Invalid)
	}
	for uid, p := range b.Passovers {
		if p == nil {
			continue
		}
		if list.Passovers == nil {
			list.Passovers = map[string]Passover{}
		}
		po := Passover{Scope: cronjobclient.Str(p.Scope), Invalid: p.Invalid != nil && *p.Invalid}
		if p.Through != nil {
			po.Through = *p.Through
		}
		list.Passovers[uid] = po
	}
	return list, nil
}

// ShowRun reads a Run; ErrNotFound means kata holds no evidence of it.
func (k *Kata) ShowRun(ctx context.Context, projectID int64, uid string) (cronjob.Run, error) {
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.ShowCronRunResp, error) {
		return k.c.ShowCronRunWithResponse(ctx, &g.ShowCronRunRequestOptions{PathParams: &g.ShowCronRunPath{ProjectID: projectID, RunUID: uid}})
	})
	if err != nil {
		return cronjob.Run{}, apiError(err)
	}
	return cronjobclient.Run(r.JSON200.Run), nil
}

// maxRunPages bounds a filtered read against a daemon that ignores the filter and would page through every run.
const maxRunPages = 20

// Runs lists the Project's runs, newest first. Without statuses it is the newest 100. With statuses it is every run
// with any of them, read page by page, so a Project with more than 100 running runs is read whole (a daemon older
// than kata v0.25 ignores the filter, so callers still check each run's status).
func (k *Kata) Runs(ctx context.Context, projectID int64, statuses ...cronjob.RunStatus) ([]cronjob.Run, error) {
	limit := int64(100)
	query := g.ListCronRunsQuery{Limit: &limit}
	for _, s := range statuses {
		query.Status = append(query.Status, g.ListCronRunsQueryStatus(s))
	}
	var runs []cronjob.Run
	for page := 1; ; page++ {
		q := query
		r, err := call(ctx, k, true, func(ctx context.Context) (*g.ListCronRunsResp, error) {
			return k.c.ListCronRunsWithResponse(ctx, &g.ListCronRunsRequestOptions{PathParams: &g.ListCronRunsPath{ProjectID: projectID}, Query: &q})
		})
		if err != nil {
			return nil, apiError(err)
		}
		for _, run := range r.JSON200.Runs {
			runs = append(runs, cronjobclient.Run(run))
		}
		next := r.JSON200.NextBeforeUID
		if len(statuses) == 0 || page >= maxRunPages || next == nil || *next == "" || len(r.JSON200.Runs) == 0 {
			return runs, nil
		}
		query.BeforeUID = next
	}
}

// Observation is what the worker tells kata about a Run. Identity fields matter only at revision 0; kata refuses a
// later observation whose identity differs.
type Observation struct {
	RunUID             string
	JobUID             string
	DefinitionEventUID string
	// WorkflowUID and WorkflowDefinitionEventUID name the workflow a workflow job's run executes; both empty for a prompt job.
	WorkflowUID                string
	WorkflowDefinitionEventUID string
	OccurrenceKey              string
	IssueUID                   string
	Executor                   string
	Actor                      string
	Status                     cronjob.RunStatus
	Message                    string
	InputTokens                *int64
	OutputTokens               *int64
	StartedAt                  time.Time
	EndedAt                    *time.Time
	ExpectedRevision           int64
	// Sessions are the agent sessions the run used and SessionsIncomplete says some attempt ran under an agent whose
	// session the worker cannot name; both go to a daemon that records them (cron_run_sessions_v1).
	Sessions           []cronjob.RunSession
	SessionsIncomplete bool
	// V2 is kata's structured summary members (cron_run_summary_v2); nil sends a v1 summary.
	V2 *SummaryV2
}

// SummaryV2 is the structured part of a run summary. A member left empty is not sent.
type SummaryV2 struct {
	Reason, Trigger string
	Steps           []SummaryStep
	Usage           *SummaryUsage
}

type SummaryStep struct {
	Key, Status, Reason, Message string
	Attempts                     int
	ExitCode                     *int
	StartedAt, EndedAt           time.Time
}

// SummaryUsage is a run's model and its cost in millionths of a US dollar; nil CostMicros is an unknown cost.
type SummaryUsage struct {
	Model      string
	CostMicros *int64
}

// codeUnsupportedEventFeatures is the code of kata's refusal of a summary member the Project's event log cannot hold yet.
const codeUnsupportedEventFeatures = "unsupported_event_features"

// summaryWire is v2's members in the generated client's types.
func summaryWire(v *SummaryV2, body *g.Summary) {
	summaryMembers(v, body)
	fitSummary(body)
}

// summaryMembers copies v's members into body, with no regard for kata's size bound.
func summaryMembers(v *SummaryV2, body *g.Summary) {
	if v.Reason != "" {
		body.Reason = &v.Reason
	}
	if v.Trigger != "" {
		body.Trigger = &v.Trigger
	}
	for _, s := range v.Steps {
		step := g.SummaryStep{Key: s.Key, Status: s.Status}
		if s.Attempts > 0 {
			attempts := int64(s.Attempts)
			step.Attempts = &attempts
		}
		if s.ExitCode != nil {
			code := int32(*s.ExitCode) //nolint:gosec // G115: a process exit code
			step.ExitCode = &code
		}
		if !s.StartedAt.IsZero() {
			at := s.StartedAt.UTC().Format(time.RFC3339Nano)
			step.StartedAt = &at
		}
		if !s.EndedAt.IsZero() {
			at := s.EndedAt.UTC().Format(time.RFC3339Nano)
			step.EndedAt = &at
		}
		if s.Message != "" {
			step.Message = &s.Message
		}
		if s.Reason != "" {
			step.Reason = &s.Reason
		}
		body.Steps = append(body.Steps, step)
	}
	if u := v.Usage; u != nil {
		usage := &g.SummaryUsage{Model: u.Model, CostMicros: u.CostMicros}
		if u.CostMicros != nil {
			currency := summaryCurrency
			usage.Currency = &currency
		}
		body.Usage = usage
	}
}

// maxEncodedSummary is the size the structured summary may reach, 63 KiB, with the message as Worker.observation sends it
// (cut to 60 KiB as the client encodes it, by truncateSummary). kata bounds the canonical summary at 64 KiB
// (cron.SummaryLimit, checked by cron.ParseSummary in db/cron_run_sql.go) and the whole observation request at 96 KiB
// (db.CronObservationLimit, the MaxBodyBytes of observeCronRun). The size is measured as this client encodes the summary,
// which escapes <, > and & and so is never smaller than kata's re-encode of it.
const maxEncodedSummary = 63 * 1024

// fitSummary makes the structured members of a summary fit maxEncodedSummary. It never cuts the message: older readers read
// it and the worker compares it with kata's after a conflict. The message is cut before it gets here (truncateSummary, 60 KiB
// as encoded), so a summary of only a message fits. It trims the step messages, then drops them, then drops the steps, then
// every other structured member, so what remains is a plain v1 summary.
func fitSummary(s *g.Summary) {
	for _, keep := range []int{1024, 256, 64, 0} {
		if encodedSummarySize(s) <= maxEncodedSummary {
			return
		}
		for i := range s.Steps {
			if m := s.Steps[i].Message; m != nil {
				if cut := cutUTF8(*m, keep); cut == "" {
					s.Steps[i].Message = nil
				} else {
					s.Steps[i].Message = &cut
				}
			}
		}
	}
	if encodedSummarySize(s) <= maxEncodedSummary {
		return
	}
	s.Steps = nil
	if encodedSummarySize(s) <= maxEncodedSummary {
		return
	}
	s.Reason, s.Trigger, s.Usage = nil, nil, nil
}

func encodedSummarySize(s *g.Summary) int {
	raw, _ := json.Marshal(s)
	return len(raw)
}

// cutUTF8 is s cut to at most n bytes on a character boundary.
func cutUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// maxRunSessions is how many sessions kata takes in one Run summary.
const maxRunSessions = 64

func (k *Kata) Observe(ctx context.Context, projectID int64, o Observation) (cronjob.Run, error) {
	msg := o.Message
	body := &g.ObserveCronRunBody{
		Actor: &o.Actor, JobUID: &o.JobUID, DefinitionEventUID: &o.DefinitionEventUID, OccurrenceKey: &o.OccurrenceKey,
		ExecutorLabel: &o.Executor, Status: g.ObserveCronRunBodyStatus(o.Status),
		Summary: g.Summary{Version: 1, Message: &msg, InputTokens: o.InputTokens, OutputTokens: o.OutputTokens},
		EndedAt: o.EndedAt, ExpectedRevision: o.ExpectedRevision,
	}
	body.Summary.Sessions, body.Summary.SessionsIncomplete = sessionsWire(o.Sessions, o.SessionsIncomplete)
	if o.V2 != nil {
		summaryWire(o.V2, &body.Summary)
	}
	if !o.StartedAt.IsZero() { // a skipped Run never started
		body.StartedAt = &o.StartedAt
	}
	if o.IssueUID != "" { // a report of work not done has no Issue (ADR-0020)
		body.IssueUID = &o.IssueUID
	}
	if o.WorkflowUID != "" {
		body.WorkflowUID, body.WorkflowDefinitionEventUID = &o.WorkflowUID, &o.WorkflowDefinitionEventUID
	}
	r, err := call(ctx, k, false, func(ctx context.Context) (*g.ObserveCronRunResp, error) {
		return k.c.ObserveCronRunWithResponse(ctx, &g.ObserveCronRunRequestOptions{PathParams: &g.ObserveCronRunPath{ProjectID: projectID, RunUID: o.RunUID}, Body: body})
	})
	if err != nil {
		err = apiError(err)
		// A Project whose event log does not take structured summaries yet refuses them; the same observation goes out as v1.
		if apiErr, ok := errors.AsType[*APIError](err); ok && o.V2 != nil && apiErr.Code == codeUnsupportedEventFeatures {
			o.V2 = nil
			return k.Observe(ctx, projectID, o)
		}
		return cronjob.Run{}, err
	}
	return cronjobclient.Run(r.JSON200.Run), nil
}

type Issue struct {
	ID        int64
	UID       string
	ShortID   string
	Title     string
	Body      string
	Status    string
	ProjectID int64
	Labels    []string
	Comments  []string
	Owner     string
	Author    string
	// Metadata is the Issue's metadata, where inbox requests live.
	Metadata map[string]any
}

func (i Issue) Open() bool { return i.Status == "open" }

func (i Issue) Someday() bool {
	v, _ := i.Metadata["someday"].(bool)
	return v
}

// CreateIssue creates the per-run Issue, always keyed and with force_new (ADR-0002).
func (k *Kata) CreateIssue(ctx context.Context, projectID int64, actor, key, title, body string, metadata map[string]any) (Issue, error) {
	force := true
	r, err := call(ctx, k, false, func(ctx context.Context) (*g.CreateIssueResp, error) {
		return k.c.CreateIssueWithResponse(ctx, &g.CreateIssueRequestOptions{
			PathParams: &g.CreateIssuePath{ProjectID: strconv.FormatInt(projectID, 10)},
			Body:       &g.CreateIssueBody{Actor: &actor, Title: title, Body: &body, ForceNew: &force, Metadata: metadata},
			Header:     &g.CreateIssueHeaders{IdempotencyKey: &key},
		})
	})
	if err != nil {
		return Issue{}, apiError(err)
	}
	i := r.JSON200.Issue
	return Issue{ID: i.ID, UID: i.UID, ShortID: i.ShortID, Title: i.Title, Body: i.Body, Status: i.Status, ProjectID: i.ProjectID}, nil
}

func (k *Kata) ShowIssue(ctx context.Context, projectID int64, uid string) (Issue, error) {
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.ShowIssueResp, error) {
		return k.c.ShowIssueWithResponse(ctx, &g.ShowIssueRequestOptions{PathParams: &g.ShowIssuePath{ProjectID: projectID, Ref: uid}})
	})
	if err != nil {
		return Issue{}, apiError(err)
	}
	i := r.JSON200.Issue
	issue := Issue{ID: i.ID, UID: i.UID, ShortID: i.ShortID, Title: i.Title, Body: i.Body, Status: i.Status, ProjectID: i.ProjectID, Labels: i.Labels, Owner: cronjobclient.Str(i.Owner), Author: i.Author, Metadata: i.Metadata}
	for _, c := range r.JSON200.Comments {
		issue.Comments = append(issue.Comments, c.Body)
	}
	return issue, nil
}

// PlanningDates are an Issue's scheduled and deadline instants as kata resolves them (the Issue's zone, the
// recurrence's, the daemon default, then UTC). A date the Issue lacks is the zero time.
type PlanningDates struct {
	Revision  int64
	Scheduled time.Time
	Deadline  time.Time
}

func (k *Kata) PlanningDates(ctx context.Context, projectID int64, issueUID string) (PlanningDates, error) {
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.IssuePlanningDatesResp, error) {
		return k.c.IssuePlanningDatesWithResponse(ctx, &g.IssuePlanningDatesRequestOptions{PathParams: &g.IssuePlanningDatesPath{ProjectID: projectID, Ref: issueUID}})
	})
	if err != nil {
		return PlanningDates{}, apiError(err)
	}
	d := PlanningDates{Revision: r.JSON200.Revision}
	if s := r.JSON200.ScheduledOn; s != nil {
		d.Scheduled = s.Instant.UTC()
	}
	if dl := r.JSON200.DeadlineOn; dl != nil {
		d.Deadline = dl.Instant.UTC()
	}
	return d, nil
}

// inboxSlot is the metadata key of the inbox request for recipient: one slot per Issue and recipient.
func inboxSlot(recipient string) string {
	return "notify." + base64.RawURLEncoding.EncodeToString([]byte(recipient))
}

func (i Issue) InboxRequest(recipient string) (from, message string, ok bool) {
	slot, _ := i.Metadata[inboxSlot(recipient)].(map[string]any)
	if slot == nil {
		return "", "", false
	}
	from, _ = slot["from"].(string)
	message, _ = slot["message"].(string)
	return from, message, true
}

// Notify puts an inbox request for recipient on the Issue: the ordinary metadata write `kata notify` makes, one slot
// per Issue and recipient, so sending the same request again changes nothing.
func (k *Kata) Notify(ctx context.Context, projectID int64, actor, issueUID, recipient, teammate, message string) error {
	value := map[string]any{"from": actor, "message": message}
	if teammate != "" {
		value["teammate"] = teammate
	}
	_, err := call(ctx, k, false, func(ctx context.Context) (*g.PatchIssueMetadataResp, error) {
		return k.c.PatchIssueMetadataWithResponse(ctx, &g.PatchIssueMetadataRequestOptions{
			PathParams: &g.PatchIssueMetadataPath{ProjectID: projectID, Ref: issueUID},
			Body:       &g.PatchIssueMetadataBody{Actor: &actor, Patch: map[string]any{inboxSlot(recipient): value}},
		})
	})
	return apiError(err)
}

// ErrSlotHeld is a guarded inbox write that found the recipient's slot already holding a request: nothing was written.
var ErrSlotHeld = errors.New("the inbox slot already holds a request")

const guardFailed = "metadata_guard_failed"

// NotifyIfAbsent is Notify guarded on the recipient's slot holding nothing, as a person's message to an agent is: a
// request another actor wrote since the slot was read is never overwritten (ErrSlotHeld, nothing written). teammate
// names the sending worker; the wake passes "" so the agent reads its request as the sender's own message and not as
// one from a peer agent.
func (k *Kata) NotifyIfAbsent(ctx context.Context, projectID int64, actor, issueUID, recipient, teammate, message string) error {
	key := inboxSlot(recipient)
	return k.writeSlot(ctx, projectID, actor, issueUID, key, inboxValue(actor, teammate, message),
		runtime.NewEitherFromB[g.MetadataPatchGuard_OneOf_0, g.MetadataPatchGuard_OneOf_1](g.MetadataPatchGuard_OneOf_1{Key: key, IfAbsent: g.True}))
}

// ReplaceInboxRequest overwrites the recipient's request with a new one, but only while the slot still holds the value
// read in issue: a request written since is never overwritten (ErrSlotHeld, nothing written).
func (k *Kata) ReplaceInboxRequest(ctx context.Context, projectID int64, actor, issueUID, recipient, teammate, message string, issue Issue) error {
	key := inboxSlot(recipient)
	raw, err := json.Marshal(issue.Metadata[key])
	if err != nil {
		return err
	}
	return k.writeSlot(ctx, projectID, actor, issueUID, key, inboxValue(actor, teammate, message),
		runtime.NewEitherFromA[g.MetadataPatchGuard_OneOf_0, g.MetadataPatchGuard_OneOf_1](g.MetadataPatchGuard_OneOf_0{Key: key, IfValue: string(raw)}))
}

func inboxValue(actor, teammate, message string) map[string]any {
	value := map[string]any{"from": actor, "message": message}
	if teammate != "" {
		value["teammate"] = teammate
	}
	return value
}

func (k *Kata) writeSlot(ctx context.Context, projectID int64, actor, issueUID, key string, value any, guard runtime.Either[g.MetadataPatchGuard_OneOf_0, g.MetadataPatchGuard_OneOf_1]) error {
	err := k.patchSlot(ctx, projectID, actor, issueUID, key, value, guard)
	if e, ok := errors.AsType[*APIError](err); ok && e.Code == guardFailed {
		return ErrSlotHeld
	}
	return err
}

// ClearInboxRequest removes the recipient's inbox request while it is still the one from from with message: a request
// that is gone, or a newer one, is left alone.
func (k *Kata) ClearInboxRequest(ctx context.Context, projectID int64, actor, issueUID, recipient, from, message string) error {
	return k.clearInboxRequestIf(ctx, projectID, actor, issueUID, recipient, func(f, m string) bool { return f == from && m == message })
}

func (k *Kata) clearInboxRequestIf(ctx context.Context, projectID int64, actor, issueUID, recipient string, mine func(from, message string) bool) error {
	issue, err := k.ShowIssue(ctx, projectID, issueUID)
	if err != nil {
		return err
	}
	key := inboxSlot(recipient)
	slot, _ := issue.Metadata[key].(map[string]any)
	f, _ := slot["from"].(string)
	m, _ := slot["message"].(string)
	if slot == nil || !mine(f, m) {
		return nil
	}
	raw, err := json.Marshal(slot)
	if err != nil {
		return err
	}
	err = k.patchSlot(ctx, projectID, actor, issueUID, key, nil,
		runtime.NewEitherFromA[g.MetadataPatchGuard_OneOf_0, g.MetadataPatchGuard_OneOf_1](g.MetadataPatchGuard_OneOf_0{Key: key, IfValue: string(raw)}))
	if e, ok := errors.AsType[*APIError](err); ok && e.Code == guardFailed {
		return nil
	}
	return err
}

func (k *Kata) patchSlot(ctx context.Context, projectID int64, actor, issueUID, key string, value any, guard runtime.Either[g.MetadataPatchGuard_OneOf_0, g.MetadataPatchGuard_OneOf_1]) error {
	_, err := call(ctx, k, false, func(ctx context.Context) (*g.PatchIssueMetadataResp, error) {
		return k.c.PatchIssueMetadataWithResponse(ctx, &g.PatchIssueMetadataRequestOptions{
			PathParams: &g.PatchIssueMetadataPath{ProjectID: projectID, Ref: issueUID},
			Body: &g.PatchIssueMetadataBody{Actor: &actor, Patch: map[string]any{key: value},
				Guard: &g.MetadataPatchGuard{MetadataPatchGuard_OneOf: &g.MetadataPatchGuard_OneOf{Either: guard}}},
		})
	})
	return apiError(err)
}

// Close closes the Issue as done under key: kata replays a close it already stored under that key, so a retry adds
// nothing, and an Issue somebody closed meanwhile counts as closed. message is the close reason; the evidence is the
// audit that nothing needed doing, which is what a skip exit says.
func (k *Kata) Close(ctx context.Context, projectID int64, actor, issueUID, key, message string) error {
	reason := g.CloseActionRequestBodyReason("audit-no-change")
	protocol := g.CloseActionRequestBodyRetryProtocol("close-v1")
	_, err := call(ctx, k, false, func(ctx context.Context) (*g.CloseIssueResp, error) {
		return k.c.CloseIssueWithResponse(ctx, &g.CloseIssueRequestOptions{
			PathParams: &g.CloseIssuePath{ProjectID: projectID, Ref: issueUID},
			Header:     &g.CloseIssueHeaders{IdempotencyKey: &key},
			Body: &g.CloseIssueBody{Actor: &actor, Reason: &reason, RetryProtocol: &protocol, Message: &message,
				Evidence: []g.Evidence{{Type: "no-change-audit", Rationale: &message}}},
		})
	})
	err = apiError(err)
	if e, ok := errors.AsType[*APIError](err); ok && e.Code == "issue_already_closed" {
		return nil
	}
	return err
}

// Comment adds a keyed comment, so a retry within kata's window adds nothing.
func (k *Kata) Comment(ctx context.Context, projectID int64, actor, issueUID, key, text string) error {
	_, err := call(ctx, k, false, func(ctx context.Context) (*g.CreateCommentResp, error) {
		return k.c.CreateCommentWithResponse(ctx, &g.CreateCommentRequestOptions{
			PathParams: &g.CreateCommentPath{ProjectID: strconv.FormatInt(projectID, 10), Ref: issueUID},
			Body:       &g.CreateCommentBody{Actor: &actor, Body: text},
			Header:     &g.CreateCommentHeaders{IdempotencyKey: &key},
		})
	})
	return apiError(err)
}

// AddLabel labels an Issue; adding one already there changes nothing.
func (k *Kata) AddLabel(ctx context.Context, projectID int64, actor, issueUID, label string) error {
	_, err := call(ctx, k, false, func(ctx context.Context) (*g.AddLabelResp, error) {
		return k.c.AddLabelWithResponse(ctx, &g.AddLabelRequestOptions{
			PathParams: &g.AddLabelPath{ProjectID: strconv.FormatInt(projectID, 10), Ref: issueUID},
			Body:       &g.AddLabelBody{Actor: &actor, Label: label},
		})
	})
	return apiError(err)
}

type Event struct {
	ID   int64
	Type string
	// Data is the frame's JSON, as kata sent it.
	Data []byte
}

// changesCronControl reports whether a project.metadata_updated event may have changed a cron control (a key under
// `cron.`): the Project's pause, a discard cutoff or a run request. The lease and other keys do not. An event whose
// changed keys cannot be read counts as one that did.
func (e Event) changesCronControl() bool { return e.changesKeyUnder("cron.") }

// changesCronRequest reports whether a project.metadata_updated event may have written a run or cancel request (a key
// under `cron.request.`), counting one whose changed keys cannot be read.
func (e Event) changesCronRequest() bool { return e.changesKeyUnder("cron.request.") }

func (e Event) changesKeyUnder(prefix string) bool {
	var frame struct {
		Diff    map[string]json.RawMessage `json:"diff"`
		Payload json.RawMessage            `json:"payload"`
	}
	if json.Unmarshal(e.Data, &frame) != nil {
		return true
	}
	diff := frame.Diff
	if diff == nil && len(frame.Payload) > 0 {
		var inner struct {
			Diff map[string]json.RawMessage `json:"diff"`
		}
		raw := frame.Payload
		var text string
		if json.Unmarshal(raw, &text) == nil { // a payload kata sent as encoded text
			raw = json.RawMessage(text)
		}
		if json.Unmarshal(raw, &inner) != nil {
			return true
		}
		diff = inner.Diff
	}
	if diff == nil {
		return true
	}
	for key := range diff {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// ResetRequired ends a stream whose cursor kata no longer holds (or whose replay was too long to send). The caller
// refreshes everything and resumes after After; After is zero when the frame carried no usable position.
type ResetRequired struct{ After int64 }

func (r *ResetRequired) Error() string {
	return "kata asked for a full refresh (sync.reset_required)"
}

// Stream reads the Project's event stream from after until it ends, calling handle for each event. It returns
// *ResetRequired on a stale cursor and the transport's error otherwise; cancelling ctx ends it (ADR-0004). A frame
// kata's client skipped for its size reaches handle as an event with no Type at its position, which the caller must treat as
// possibly any type.
func (k *Kata) Stream(ctx context.Context, projectID, after int64, opened func(), handle func(Event)) error {
	for e, err := range FollowEvents(ctx, k.c, client.EventsOptions{ProjectID: &projectID, LastEventID: after}, opened, false) {
		if err != nil {
			return apiError(err)
		}
		if e.Reset != nil {
			return &ResetRequired{After: max(e.ID, 0)}
		}
		handle(Event{ID: e.ID, Type: e.Type, Data: e.Data})
	}
	return nil
}

// Workflow is a kata workflow at one version: its identity and the definition the Worker validates and plans from. The
// definition keeps each step's raw options so the Worker can refuse the keys it does not run (ADR-0008).
type Workflow struct {
	UID                string
	Name               string
	DefinitionEventUID string
	Deleted            bool
	// Author is who created the workflow; kata's `owned` execution policy checks it.
	Author string
	cronjob.WorkflowDefinition
}

func (k *Kata) Workflow(ctx context.Context, projectID int64, uid string) (Workflow, error) {
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.ShowCronWorkflowResp, error) {
		return k.c.ShowCronWorkflowWithResponse(ctx, &g.ShowCronWorkflowRequestOptions{PathParams: &g.ShowCronWorkflowPath{ProjectID: projectID, CronUID: uid}})
	})
	if err != nil {
		return Workflow{}, apiError(err)
	}
	w := r.JSON200.Workflow
	return Workflow{UID: w.UID, Name: w.Name, DefinitionEventUID: w.DefinitionEventUID, Deleted: w.DeletedAt != nil, Author: w.Author, WorkflowDefinition: cronjobclient.WorkflowDefinition(w.Definition)}, nil
}

// InputValue is one resolved job input in its canonical text.
type InputValue struct{ Name, Value string }

// JobInputs is what kata resolved a job's typed inputs to (options.inputs with options.input_values and defaults).
// Errors are kata's diagnostics, one line each; Values omit the inputs with no value.
type JobInputs struct {
	DefinitionEventUID string
	// WorkflowDefinitionEventUID is the version of the job's workflow the inputs were declared for, empty for a prompt job.
	WorkflowDefinitionEventUID string
	Values                     []InputValue
	Errors                     []string
}

// JobInputs asks kata to resolve a job's inputs; ErrNotFound means kata does not hold the job.
func (k *Kata) JobInputs(ctx context.Context, projectID int64, jobUID string) (JobInputs, error) {
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.GetCronJobInputsResp, error) {
		return k.c.GetCronJobInputsWithResponse(ctx, &g.GetCronJobInputsRequestOptions{PathParams: &g.GetCronJobInputsPath{ProjectID: projectID, CronUID: jobUID}})
	})
	if err != nil {
		if _, ok := errors.AsType[g.ErrorEnvelope](err); !ok && client.StatusCode(err) == http.StatusNotFound {
			return JobInputs{}, ErrNotFound // a daemon without the route answers a plain 404
		}
		return JobInputs{}, apiError(err)
	}
	out := JobInputs{DefinitionEventUID: r.JSON200.DefinitionEventUID, WorkflowDefinitionEventUID: cronjobclient.Str(r.JSON200.WorkflowDefinitionEventUID)}
	for _, e := range r.JSON200.Errors {
		text := e.Message
		if n := cronjobclient.Str(e.Name); n != "" {
			text = n + ": " + text
		}
		out.Errors = append(out.Errors, text)
	}
	for _, in := range r.JSON200.Inputs {
		if in.Source == "unset" || in.Value == nil || in.Value.CronResolvedInput_Value_OneOf == nil {
			continue
		}
		if v, ok := canonicalInput(in.Value.CronResolvedInput_Value_OneOf.Raw()); ok {
			out.Values = append(out.Values, InputValue{Name: in.Name, Value: v})
		}
	}
	return out, nil
}

// canonicalInput is an input's JSON value as text: a string as it is, a bool as true or false, an integer in decimal.
func canonicalInput(raw json.RawMessage) (string, bool) {
	var v any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return "", false
	}
	switch v := v.(type) {
	case string:
		return v, true
	case bool:
		return strconv.FormatBool(v), true
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return strconv.FormatInt(n, 10), true
		}
		return v.String(), true
	}
	return "", false
}

// CronRequest is a pending run or cancel request in kata (ADR-0023): a person asked for a run of a job (Kind "run", with
// the job and the definition version they saw) or for a run to be cancelled (Kind "cancel", with the run).
type CronRequest struct {
	UID                string
	Kind               string
	JobUID             string
	RunUID             string
	DefinitionEventUID string
	RequestedBy        string
	RequestedAt        time.Time
	ExpiresAt          time.Time
}

// Requests lists the Project's pending requests: unanswered and not expired.
func (k *Kata) Requests(ctx context.Context, projectID int64) ([]CronRequest, error) {
	state := g.ListCronRequestsQueryState("pending")
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.ListCronRequestsResp, error) {
		return k.c.ListCronRequestsWithResponse(ctx, &g.ListCronRequestsRequestOptions{
			PathParams: &g.ListCronRequestsPath{ProjectID: projectID}, Query: &g.ListCronRequestsQuery{State: &state}})
	})
	if err != nil {
		return nil, apiError(err)
	}
	out := make([]CronRequest, 0, len(r.JSON200.Requests))
	for _, q := range r.JSON200.Requests {
		out = append(out, CronRequest{UID: q.UID, Kind: q.Kind, JobUID: cronjobclient.Str(q.JobUID), RunUID: cronjobclient.Str(q.RunUID),
			DefinitionEventUID: cronjobclient.Str(q.DefinitionEventUID), RequestedBy: q.RequestedBy, RequestedAt: q.RequestedAt, ExpiresAt: q.ExpiresAt})
	}
	return out, nil
}

// PauseJob turns the job off in kata, guarded on the definition version the worker read, and returns the definition
// version the pause wrote. ErrConflict means the job changed since.
func (k *Kata) PauseJob(ctx context.Context, projectID int64, jobUID, expectedEventUID, actor string) (string, error) {
	r, err := call(ctx, k, false, func(ctx context.Context) (*g.PauseCronJobResp, error) {
		return k.c.PauseCronJobWithResponse(ctx, &g.PauseCronJobRequestOptions{
			PathParams: &g.PauseCronJobPath{ProjectID: projectID, CronUID: jobUID},
			Body:       &g.PauseCronJobBody{Actor: &actor, ExpectedEventUID: &expectedEventUID},
		})
	})
	if err != nil {
		return "", apiError(err)
	}
	return r.JSON200.Job.DefinitionEventUID, nil
}

// ResumeJob turns the job back on in kata without discarding what came due while it was off, guarded on the definition
// version the worker read.
func (k *Kata) ResumeJob(ctx context.Context, projectID int64, jobUID, expectedEventUID, actor string) error {
	_, err := call(ctx, k, false, func(ctx context.Context) (*g.ResumeCronJobResp, error) {
		return k.c.ResumeCronJobWithResponse(ctx, &g.ResumeCronJobRequestOptions{
			PathParams: &g.ResumeCronJobPath{ProjectID: projectID, CronUID: jobUID},
			Body:       &g.ResumeCronJobBody{Actor: &actor, ExpectedEventUID: &expectedEventUID},
		})
	})
	return apiError(err)
}

// sessionsWire is the sessions as kata's summary carries them: each (agent, session id) once, at most maxRunSessions, and
// the incomplete flag only when set. Nil sessions are sent as none.
func sessionsWire(sessions []cronjob.RunSession, incomplete bool) ([]g.Session, *bool) {
	var out []g.Session
	seen := map[[2]string]bool{}
	for _, s := range sessions {
		key := [2]string{s.Agent, s.SessionID}
		if s.Agent == "" || s.SessionID == "" || seen[key] || len(out) >= maxRunSessions {
			continue
		}
		seen[key] = true
		ws := g.Session{Agent: s.Agent, SessionID: s.SessionID}
		if s.Step != "" {
			ws.Step = &s.Step
		}
		out = append(out, ws)
	}
	var flag *bool
	if incomplete {
		flag = &incomplete
	}
	return out, flag
}
