package worker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/doordash-oss/oapi-codegen-dd/v3/pkg/runtime"
	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"
	"golang.org/x/mod/semver"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/cronjobclient"
	"github.com/Dangerboi/tern-kata/internal/kataversion"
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
}

type KataOption func(*Kata)

func WithCallTimeout(d time.Duration) KataOption { return func(k *Kata) { k.timeout = d } }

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
		out, err := f(callCtx)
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
	kind    error
}

func (e *APIError) Error() string { return e.Message }
func (e *APIError) Unwrap() error { return e.kind }

// Refused reports a 4xx other than a timeout or rate limit: kata understood the request and said no, so repeating
// it changes nothing (ADR-0002 `create_rejected`).
func (e *APIError) Refused() bool {
	return e.Status >= 400 && e.Status < 500 && e.Status != http.StatusRequestTimeout && e.Status != http.StatusTooManyRequests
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
	if hint := envelope.ErrorData.Hint; hint != nil && *hint != "" {
		text += " (" + *hint + ")"
	}
	if text == "" {
		text = http.StatusText(status)
	}
	e := &APIError{Status: status, Code: envelope.ErrorData.Code, Message: text}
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

type Capabilities struct {
	Features   []string
	ProjectUID string
}

func (c Capabilities) Has(feature string) bool { return slices.Contains(c.Features, feature) }

func (k *Kata) Capabilities(ctx context.Context, projectID int64) (Capabilities, error) {
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.GetCronCapabilitiesResp, error) {
		return k.c.GetCronCapabilitiesWithResponse(ctx, &g.GetCronCapabilitiesRequestOptions{PathParams: &g.GetCronCapabilitiesPath{ProjectID: projectID}})
	})
	if err != nil {
		return Capabilities{}, apiError(err)
	}
	return Capabilities{Features: r.JSON200.EventFeatures, ProjectUID: r.JSON200.ProjectUID}, nil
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

func (k *Kata) Jobs(ctx context.Context, projectID int64) ([]cronjob.Job, error) {
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.ListCronJobsResp, error) {
		return k.c.ListCronJobsWithResponse(ctx, &g.ListCronJobsRequestOptions{PathParams: &g.ListCronJobsPath{ProjectID: projectID}})
	})
	if err != nil {
		return nil, apiError(err)
	}
	jobs := make([]cronjob.Job, len(r.JSON200.Jobs))
	for i, j := range r.JSON200.Jobs {
		jobs[i] = cronjobclient.Job(j)
	}
	return jobs, nil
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

// Runs lists the newest runs of the Project (at most 100).
func (k *Kata) Runs(ctx context.Context, projectID int64) ([]cronjob.Run, error) {
	limit := int64(100)
	r, err := call(ctx, k, true, func(ctx context.Context) (*g.ListCronRunsResp, error) {
		return k.c.ListCronRunsWithResponse(ctx, &g.ListCronRunsRequestOptions{PathParams: &g.ListCronRunsPath{ProjectID: projectID}, Query: &g.ListCronRunsQuery{Limit: &limit}})
	})
	if err != nil {
		return nil, apiError(err)
	}
	runs := make([]cronjob.Run, len(r.JSON200.Runs))
	for i, run := range r.JSON200.Runs {
		runs[i] = cronjobclient.Run(run)
	}
	return runs, nil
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
}

func (k *Kata) Observe(ctx context.Context, projectID int64, o Observation) (cronjob.Run, error) {
	msg := o.Message
	body := &g.ObserveCronRunBody{
		Actor: &o.Actor, JobUID: &o.JobUID, DefinitionEventUID: &o.DefinitionEventUID, OccurrenceKey: &o.OccurrenceKey,
		ExecutorLabel: &o.Executor, Status: g.ObserveCronRunBodyStatus(o.Status),
		Summary:   g.Summary{Version: 1, Message: &msg, InputTokens: o.InputTokens, OutputTokens: o.OutputTokens},
		StartedAt: &o.StartedAt, EndedAt: o.EndedAt, ExpectedRevision: o.ExpectedRevision,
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
		return cronjob.Run{}, apiError(err)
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

// ClearRunInboxRequest removes the recipient's inbox request while it is still one the run runUID wrote as from: its
// words start "Run <runUID> ". A request that is gone, or anybody else's, is left alone.
func (k *Kata) ClearRunInboxRequest(ctx context.Context, projectID int64, actor, issueUID, recipient, from, runUID string) error {
	return k.clearInboxRequestIf(ctx, projectID, actor, issueUID, recipient, func(f, m string) bool {
		return f == from && strings.HasPrefix(m, "Run "+runUID+" ")
	})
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
// audit that nothing needed doing, which is what a closed gate says.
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
		handle(Event{ID: e.ID, Type: e.Type})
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
	return Workflow{UID: w.UID, Name: w.Name, DefinitionEventUID: w.DefinitionEventUID, Deleted: w.DeletedAt != nil, WorkflowDefinition: cronjobclient.WorkflowDefinition(w.Definition)}, nil
}
