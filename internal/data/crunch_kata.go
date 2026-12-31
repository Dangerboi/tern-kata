package data

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// What a Crunch run keeps on Issues in Kata.
const (
	crunchRunLabel    = "crunch-run"
	crunchRunKey      = "tern-kata.crunch.run"
	crunchFinishedKey = "tern-kata.crunch.finished"
	verifyRequiredKey = "verify.required"
	needsReviewLabel  = "needs-review"
	// crunchTeammate marks the comments a run writes, so that they never read as the person's.
	crunchTeammate = "crunch"
	// teammateKey is the metadata that names the teammate holding a claim.
	teammateKey = "teammate"
)

// EvidenceConfirmedClaim cites a claim comment another agent confirmed, which kata asks of a close under `verify.required`.
const EvidenceConfirmedClaim model.CloseEvidenceKind = "confirmed"

// planLabels mark the Issues the todo mirror makes, which are nobody's work to take.
var planLabels = []string{"kata-plan", "kata-session-parent", "omp-session"}

// CrunchMark says that a run finished an Issue's work and where the work is.
type CrunchMark struct {
	Commit   string    `json:"commit"`
	Branch   string    `json:"branch"`
	Checkout string    `json:"checkout"`
	At       time.Time `json:"at"`
	// Closed says the Issue was closed on the commit. On an open Issue such a mark is left over from before it was reopened.
	Closed bool `json:"closed,omitempty"`
}

// crunchBlocker is a closed blocker that carries a finished mark, with the commit that may not be merged yet and the pull request
// it has, if any.
type crunchBlocker struct {
	UID, Ref, Commit, PRURL string
	// Checkout is where the commit was made, which for a blocker of another Project is another repository.
	Checkout string
}

// readPullRequests fills in the pull request of each of closed, of the run's Project, whose commit is not merged in its checkout:
// after a squash or a rebase only that says whether the work is there. Another Project's blocker came with its metadata.
func (c *Client) readPullRequests(ctx context.Context, run model.CrunchRun, closed ...map[string][]crunchBlocker) error {
	var missing []*crunchBlocker
	for _, held := range closed {
		for _, blockers := range held {
			for i := range blockers {
				b := &blockers[i]
				if project, _, _ := strings.Cut(b.Ref, "#"); project == run.Project && b.PRURL == "" && !crunchMerged(ctx, run.Checkout, b.Commit) {
					missing = append(missing, b)
				}
			}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	// A compact list carries only the metadata it is filtered by, so those with a pull request are listed by that too.
	urls := map[string]string{}
	err := c.eachFinishedIssue(ctx, run.ProjectID, []string{crunchFinishedKey, model.WorkPRURLKey}, func(issue g.IssueOut) {
		urls[issue.UID], _ = issue.Metadata[model.WorkPRURLKey].(string)
	})
	for _, b := range missing {
		b.PRURL = urls[b.UID]
	}
	return err
}

// eachFinishedIssue visits the closed Issues of a Project that carry all of the metadata keys, with those keys only.
func (c *Client) eachFinishedIssue(ctx context.Context, projectID int64, keys []string, visit func(g.IssueOut)) error {
	closed, limit, compact := g.ListIssuesQueryStatusClosed, int64(remoteAgentsPage), true
	var cursor *string
	for {
		page, err := c.ListIssuesWithResponse(ctx, &g.ListIssuesRequestOptions{
			PathParams: &g.ListIssuesPath{ProjectID: projectID},
			Query:      &g.ListIssuesQuery{Status: &closed, Meta: keys, Compact: &compact, Limit: &limit, Cursor: cursor}})
		if err != nil {
			return daemonError(err)
		}
		body := page.JSON200
		for _, issue := range body.Issues {
			visit(issue)
		}
		if cursor = body.NextCursor; cursor == nil || *cursor == "" {
			if body.Truncated {
				return errors.New("kata cut the list of closed Issues off")
			}
			return nil
		}
	}
}

// CrunchClaim is an Issue's latest claim comment that was ruled on or replaces one; Confirmation is nil unless kata counts it as
// confirmed with no refutation open.
type CrunchClaim struct {
	// Comment is kata's handle of the comment, as a close cites it.
	Comment      string
	Actor        string
	Teammate     string
	Confirmation *CrunchConfirmation
}

// CrunchConfirmation is who confirmed a claim.
type CrunchConfirmation struct {
	Actor    string
	Teammate string
}

// CrunchIssueState is an Issue as the run's checks need it.
type CrunchIssueState struct {
	Status       string
	ClosedReason string
	// ClosedBy is the teammate name a close was made under, "" for a close without one, which is a person's.
	ClosedBy string
	// ClosedAt is when the close was made, which tells one close from the next.
	ClosedAt time.Time
	// Teammate is the name the claim is held under, and Session the omp session kata-plugin says delegated it.
	Teammate string
	Session  string
	// Subagent is the id of the subagent kata-plugin says holds the claim.
	Subagent     string
	Evidence     []model.CloseEvidence
	Owner        string
	Labels       []string
	Attention    string
	AttentionMsg string
	// VerifyRequired is `verify.required`, nil when the Issue has none.
	VerifyRequired *bool
	Mark           *CrunchMark
	Claim          *CrunchClaim
	// PRURL is `work.pr_url`, whatever the pull request's state.
	PRURL string
}

// CrunchCandidates reads every open Issue of the Project, the ready ones first in kata's order and then the others. BlockedBy
// holds every blocker kata names, closed ones too, so that the plan can hold a dependent until a finished blocker is merged.
// Merged is left to the caller, which asks git.
func (c *Client) CrunchCandidates(ctx context.Context, projectID int64, teams []model.Team) ([]model.CrunchCandidate, error) {
	candidates, _, err := c.crunchCandidates(ctx, projectID, teams)
	return candidates, err
}

// crunchCandidates is CrunchCandidates with the open Issues it listed, as their blockers are read from them.
func (c *Client) crunchCandidates(ctx context.Context, projectID int64, teams []model.Team) ([]model.CrunchCandidate, []g.IssueOut, error) {
	var open []g.IssueOut
	err := c.eachOpenIssuePage(ctx, projectID, func(page *g.ListIssuesResp) error {
		body := page.JSON200
		if body.Truncated && (body.NextCursor == nil || *body.NextCursor == "") {
			return errors.New("kata cut the list of open Issues off")
		}
		open = append(open, body.Issues...)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	ready, err := c.ReadyIssuesWithResponse(ctx, &g.ReadyIssuesRequestOptions{PathParams: &g.ReadyIssuesPath{ProjectID: projectID}})
	if err != nil {
		return nil, nil, daemonError(err)
	}
	rank := make(map[string]int, len(ready.JSON200.Issues))
	for i, issue := range ready.JSON200.Issues {
		rank[issue.UID] = i
	}
	place := func(i g.IssueOut) int {
		if at, ok := rank[i.UID]; ok {
			return at
		}
		return len(rank)
	}
	slices.SortStableFunc(open, func(a, b g.IssueOut) int { return place(a) - place(b) })

	candidates := make([]model.CrunchCandidate, 0, len(open))
	for _, issue := range open {
		_, isReady := rank[issue.UID]
		candidate := crunchCandidate(issue, isReady, teams)
		if mark := crunchMark(issue.Metadata); mark != nil && !mark.Closed {
			shown, err := c.crunchShow(ctx, issue.UID)
			// An Issue closed or deleted since the list is no longer open.
			if _, gone := errors.AsType[errNoSuchIssue](err); gone {
				continue
			}
			if err != nil {
				return nil, nil, err
			}
			if shown.Issue.Status != "open" {
				continue
			}
			candidate.Finished = true
			if commentsCut(shown) {
				// Whether the person asked for changes cannot be known, so this Issue is left out and the others go on.
				candidate.Unreadable = "kata cut its comments off, so a reply asking for changes could be missed"
			} else {
				candidate.ChangesAsked = crunchChangesAsked(shown, mark)
			}
		}
		candidates = append(candidates, candidate)
	}
	return candidates, open, nil
}

// crunchClosedBlockers maps each of open to its blockers, and to its children, that are closed as done and carry a finished mark.
// The Project's own are read in one list, however many there are, which leaves their pull requests out (readPullRequests);
// another Project's blockers one by one.
func (c *Client) crunchClosedBlockers(ctx context.Context, projectID int64, open []g.IssueOut) (held, children map[string][]crunchBlocker, err error) {
	// own are the closed blockers of this Project, others those of another one.
	own, others := map[string]bool{}, map[string]bool{}
	for _, issue := range open {
		project, _, _ := strings.Cut(issue.QualifiedID, "#")
		for _, blocker := range issue.BlockedBy {
			switch {
			case blocker.Status == "open":
			case blocker.Project == project:
				own[blocker.UID] = true
			default:
				others[blocker.UID] = true
			}
		}
	}
	parents := map[string]bool{}
	for _, issue := range open {
		parents[issue.UID] = true
	}
	marked := map[string]crunchBlocker{}
	children = map[string][]crunchBlocker{}
	keep := func(uid, ref string, reason *string, metadata map[string]any) {
		if mark := crunchMark(metadata); mark != nil && derefString(reason) == string(model.ReasonDone) {
			url, _ := metadata[model.WorkPRURLKey].(string)
			marked[uid] = crunchBlocker{UID: uid, Ref: ref, Commit: mark.Commit, PRURL: url, Checkout: mark.Checkout}
		}
	}
	if len(open) > 0 {
		if err := c.eachFinishedIssue(ctx, projectID, []string{crunchFinishedKey}, func(issue g.IssueOut) {
			if own[issue.UID] {
				keep(issue.UID, issue.QualifiedID, issue.ClosedReason, issue.Metadata)
			}
			if issue.Parent != nil && parents[issue.Parent.UID] && derefString(issue.ClosedReason) == string(model.ReasonDone) {
				if mark := crunchMark(issue.Metadata); mark != nil {
					children[issue.Parent.UID] = append(children[issue.Parent.UID],
						crunchBlocker{UID: issue.UID, Ref: issue.QualifiedID, Commit: mark.Commit, Checkout: mark.Checkout})
				}
			}
		}); err != nil {
			return nil, nil, err
		}
	}
	for uid := range others {
		shown, err := c.crunchShow(ctx, uid)
		if _, gone := errors.AsType[errNoSuchIssue](err); gone {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		name := ""
		for _, issue := range open {
			for _, blocker := range issue.BlockedBy {
				if blocker.UID == uid {
					name = blocker.QualifiedID
				}
			}
		}
		keep(uid, name, shown.Issue.ClosedReason, shown.Issue.Metadata)
	}
	held = map[string][]crunchBlocker{}
	for _, issue := range open {
		for _, blocker := range issue.BlockedBy {
			if found, ok := marked[blocker.UID]; ok {
				held[issue.UID] = append(held[issue.UID], found)
			}
		}
	}
	return held, children, nil
}

func crunchCandidate(issue g.IssueOut, ready bool, teams []model.Team) model.CrunchCandidate {
	candidate := model.CrunchCandidate{
		UID: issue.UID, Ref: issue.QualifiedID, Title: issue.Title, Labels: issue.Labels, Owner: derefString(issue.Owner), Ready: ready,
		RunIssue: slices.Contains(issue.Labels, crunchRunLabel),
		Plan:     slices.ContainsFunc(planLabels, func(label string) bool { return slices.Contains(issue.Labels, label) }),
	}
	if issue.Priority != nil {
		priority := int(*issue.Priority)
		candidate.Priority = &priority
	}
	if issue.Parent != nil {
		candidate.ParentUID = issue.Parent.UID
		candidate.InTeam = slices.ContainsFunc(teams, func(t model.Team) bool { return t.ParentUID == issue.Parent.UID })
	}
	for _, blocker := range issue.BlockedBy {
		candidate.BlockedBy = append(candidate.BlockedBy, blocker.UID)
		if blocker.Status != "open" {
			candidate.ClosedBlockers = append(candidate.ClosedBlockers, blocker.UID)
		}
	}
	// A pull request whose state nobody wrote counts as open.
	if state := issue.Metadata[model.WorkPRStateKey]; state != "merged" && state != "closed" {
		candidate.PRURL, _ = issue.Metadata[model.WorkPRURLKey].(string)
	}
	return candidate
}

// crunchChangesAsked says whether the person has replied on the Issue since its work was finished.
func crunchChangesAsked(shown *g.ShowIssueResponseBody, mark *CrunchMark) bool {
	return slices.ContainsFunc(shown.Comments, func(comment g.CommentOut) bool {
		return comment.CreatedAt.After(mark.At) && commentTeammate(comment) == ""
	})
}

// crunchMark is the finished mark in metadata, nil when there is none that names a commit and a time.
func crunchMark(metadata map[string]any) *CrunchMark {
	value, ok := metadata[crunchFinishedKey]
	if !ok {
		return nil
	}
	raw, err := json.Marshal(value)
	var mark CrunchMark
	if err != nil || json.Unmarshal(raw, &mark) != nil || mark.Commit == "" || mark.At.IsZero() {
		return nil
	}
	return &mark
}

func commentTeammate(comment g.CommentOut) string {
	if name := derefString(comment.Teammate); name != "" {
		return name
	}
	return derefString(comment.AttributedTeammate)
}

// crunchShow reads an Issue by uid with its comments. A reader of those asks commentsCut first.
func (c *Client) crunchShow(ctx context.Context, uid string) (*g.ShowIssueResponseBody, error) {
	r, err := c.ShowIssueByUIDWithResponse(ctx, &g.ShowIssueByUIDRequestOptions{PathParams: &g.ShowIssueByUIDPath{UID: uid}})
	if err != nil {
		if client.StatusCode(err) == http.StatusNotFound {
			return nil, errNoSuchIssue{daemonError(err)}
		}
		return nil, daemonError(err)
	}
	return r.JSON200, nil
}

// commentsCut reports that kata left comments out. It offers no way to page through them.
func commentsCut(shown *g.ShowIssueResponseBody) bool {
	return shown.CommentsTruncated != nil && *shown.CommentsTruncated
}

// crunchCreateUnsure is a create that may have been stored: its start is repeated with the same key.
type crunchCreateUnsure struct{ error }

func (e crunchCreateUnsure) Unwrap() error { return e.error }

// createCrunchRunIssue makes the run's own Issue for one start. The start's key is kept in stateDir until kata has answered, so
// that a start repeated after a timeout gets the Issue the first one made.
func (c *Client) createCrunchRunIssue(ctx context.Context, stateDir string, projectID int64, actor string, flags model.CrunchFlags) (uid, ref string, err error) {
	path := filepath.Join(stateDir, fmt.Sprintf("crunch-start-%d.key", projectID))
	// kata refuses a key that comes back with another request, so the file says which request its key is for.
	request := fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%s\x00%s", actor, model.CrunchFlagsText(flags))))
	held, readErr := os.ReadFile(path)
	if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
		return "", "", readErr
	}
	key, found := strings.CutPrefix(string(held), request+" ")
	if !found {
		key = "tern-kata-crunch-" + rand.Text()
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			return "", "", err
		}
		if err := os.WriteFile(path, []byte(request+" "+key), 0o600); err != nil {
			return "", "", err
		}
	}
	uid, ref, err = c.CreateCrunchIssue(ctx, projectID, actor, key, flags)
	if _, unsure := errors.AsType[crunchCreateUnsure](err); !unsure {
		// A key that could not be removed only hands a later start this Issue again, which refuses it once it is closed.
		_ = os.Remove(path)
	}
	return uid, ref, err
}

// CreateCrunchIssue makes the run's own Issue. key is new for each start and the same when that start is repeated.
func (c *Client) CreateCrunchIssue(ctx context.Context, projectID int64, actor, key string, flags model.CrunchFlags) (uid, ref string, err error) {
	names, err := c.projectNames(ctx)
	if err != nil {
		// Nothing was sent, but an earlier try of this start may have made the Issue.
		return "", "", crunchCreateUnsure{err}
	}
	text := model.CrunchFlagsText(flags)
	// kata refuses a title like an older one, which every run's is.
	force := true
	body := g.CreateIssueBody{Title: "Crunch run", Body: &text, Actor: &actor, Labels: []string{crunchRunLabel}, ForceNew: &force,
		Metadata: map[string]any{crunchRunKey: map[string]any{"flags": flags, "state": model.CrunchRunning}}}
	r, err := c.CreateIssueWithResponse(ctx, &g.CreateIssueRequestOptions{
		PathParams: &g.CreateIssuePath{ProjectID: strconv.FormatInt(projectID, 10)}, Body: &body,
		Header: &g.CreateIssueHeaders{IdempotencyKey: &key}})
	if ambiguousWrite(err) {
		return "", "", crunchCreateUnsure{daemonError(err)}
	}
	if err != nil {
		return "", "", daemonError(err)
	}
	ref = names[projectID] + "#" + r.JSON200.Issue.ShortID
	if r.JSON200.Issue.Status != "open" {
		return "", "", fmt.Errorf("%s, made by an earlier try of this start, is closed; start again", ref)
	}
	return r.JSON200.Issue.UID, ref, nil
}

// ClaimCrunchIssue claims uid without an expiry, only if nobody owns it. claimed is false when it has an owner, actor included.
func (c *Client) ClaimCrunchIssue(ctx context.Context, uid, actor string) (claimed bool, owner string, err error) {
	shown, err := c.crunchShow(ctx, uid)
	if err != nil {
		return false, "", err
	}
	if shown.Issue.Status != "open" {
		return false, "", fmt.Errorf("%s is closed", shown.Issue.ShortID)
	}
	unowned := true
	r, err := c.ClaimIssueWithResponse(ctx, &g.ClaimIssueRequestOptions{
		PathParams: &g.ClaimIssuePath{ProjectID: shown.Issue.ProjectID, Ref: uid},
		Body:       &g.ClaimIssueBody{Actor: &actor, IfUnowned: &unowned}})
	if envelope, ok := errors.AsType[g.ErrorEnvelope](err); ok && envelope.ErrorData.Code == "already_claimed" {
		owner, _ = envelope.ErrorData.Data["current_owner"].(string)
		return false, owner, nil
	}
	if err != nil {
		return false, "", daemonError(err)
	}
	return r.JSON200.Changed, derefString(r.JSON200.Issue.Owner), nil
}

// SetCrunchTeammate says which teammate of actor holds uid's claim: kata-plugin passes a claim on to a subagent only from the
// teammate that holds it.
func (c *Client) SetCrunchTeammate(ctx context.Context, uid, actor, teammate string) error {
	if teammate == "" {
		return nil
	}
	return c.patchCrunch(ctx, uid, actor, map[string]any{teammateKey: teammate})
}

// sessionKey is where kata-plugin names the session of the lead that delegated a claim, subagentKey the subagent it delegated to,
// in omp's namespace; the other hosts write the same keys under their own.
const (
	sessionKey  = "omp.session_id"
	subagentKey = "omp.subagent_id"
)

// delegateHosts are the namespaces kata-plugin writes its marks under for the programs that can lead a Crunch.
var delegateHosts = []string{"omp", "claude", "codex", "pi"}

// freeOfDelegate is the metadata patch that takes kata-plugin's marks of a subagent off an Issue. The plugin hands an Issue that
// keeps them to no other subagent, and one that went with its lead takes none of them off.
func freeOfDelegate() map[string]any {
	patch := map[string]any{}
	for _, host := range delegateHosts {
		patch[host+".subagent_id"], patch[host+".delegate_session_id"], patch[host+".session_id"] = nil, nil, nil
	}
	return patch
}

// ClearCrunchDelegate takes the marks of a subagent that is gone off uid.
func (c *Client) ClearCrunchDelegate(ctx context.Context, uid, actor string) error {
	return c.patchCrunch(ctx, uid, actor, freeOfDelegate())
}

// ReleaseCrunchIssue gives up actor's claim on uid, with the teammate that held it. Another owner's claim stays.
func (c *Client) ReleaseCrunchIssue(ctx context.Context, uid, actor string) error {
	shown, err := c.crunchShow(ctx, uid)
	if err != nil {
		return err
	}
	if derefString(shown.Issue.Owner) != actor {
		return nil
	}
	tag := etag(shown.Issue.Revision)
	_, err = c.UnassignIssueWithResponse(ctx, &g.UnassignIssueRequestOptions{
		PathParams: &g.UnassignIssuePath{ProjectID: shown.Issue.ProjectID, Ref: uid},
		Body:       &g.UnassignIssueBody{Actor: &actor}, Header: &g.UnassignIssueHeaders{IfMatch: &tag}})
	if err != nil {
		return daemonError(err)
	}
	// Left behind, it would keep the next session from taking the Issue.
	patch := freeOfDelegate()
	patch[teammateKey] = nil
	return c.patchCrunch(ctx, uid, actor, patch)
}

// ReopenCrunchIssue reopens shown, the Issue as the caller read it: a change since then refuses the reopen.
func (c *Client) ReopenCrunchIssue(ctx context.Context, shown *g.ShowIssueResponseBody, actor string) error {
	tag := etag(shown.Issue.Revision)
	_, err := c.ReopenIssueWithResponse(ctx, &g.ReopenIssueRequestOptions{
		PathParams: &g.ReopenIssuePath{ProjectID: shown.Issue.ProjectID, Ref: shown.Issue.UID},
		Body:       &g.ReopenIssueBody{Actor: &actor}, Header: &g.ReopenIssueHeaders{IfMatch: &tag}})
	return daemonError(err)
}

// RelateCrunchIssue links uid to the run's Issue as related.
func (c *Client) RelateCrunchIssue(ctx context.Context, run, uid, actor string) error {
	shown, err := c.crunchShow(ctx, uid)
	if err != nil {
		return err
	}
	_, err = c.CreateLinkWithResponse(ctx, &g.CreateLinkRequestOptions{
		PathParams: &g.CreateLinkPath{ProjectID: shown.Issue.ProjectID, Ref: uid},
		Body:       &g.CreateLinkBody{Actor: &actor, Type: g.CreateLinkRequestBodyTypeRelated, ToRef: run}})
	return daemonError(err)
}

// patchCrunch writes metadata on uid; a nil value removes its key.
func (c *Client) patchCrunch(ctx context.Context, uid, actor string, patch map[string]any) error {
	shown, err := c.crunchShow(ctx, uid)
	if err != nil {
		return err
	}
	options, _ := metadataPatch(shown.Issue.ProjectID, uid, actor, patch)
	_, err = c.PatchIssueMetadataWithResponse(ctx, options)
	return daemonError(err)
}

// SetCrunchVerify sets `verify.required` on uid, and removes it for nil.
func (c *Client) SetCrunchVerify(ctx context.Context, uid, actor string, required *bool) error {
	return c.patchCrunch(ctx, uid, actor, map[string]any{verifyRequiredKey: required})
}

// MarkCrunchFinished records that the work on uid is finished.
func (c *Client) MarkCrunchFinished(ctx context.Context, uid, actor string, mark CrunchMark) error {
	return c.patchCrunch(ctx, uid, actor, map[string]any{crunchFinishedKey: mark})
}

// ClearCrunchFinished removes the finished mark, for an Issue that is taken again.
func (c *Client) ClearCrunchFinished(ctx context.Context, uid, actor string) error {
	return c.patchCrunch(ctx, uid, actor, map[string]any{crunchFinishedKey: nil})
}

// ClearCrunchSignals removes what an earlier hand-over left on an Issue that is worked again: the finished mark, needs-review and
// the attention signal.
func (c *Client) ClearCrunchSignals(ctx context.Context, uid, actor string) error {
	shown, err := c.crunchShow(ctx, uid)
	if err != nil {
		return err
	}
	if _, _, err := c.updateLabels(ctx, shown.Issue.ProjectID, uid, actor, nil, []string{needsReviewLabel}); err != nil {
		return daemonError(err)
	}
	return c.patchCrunch(ctx, uid, actor, map[string]any{crunchFinishedKey: nil, model.WorkAttentionKey: nil, model.WorkAttentionMsgKey: nil})
}

// CloseCrunchIssue closes uid as done with evidence. An Issue already closed as done is left as it is.
func (c *Client) CloseCrunchIssue(ctx context.Context, uid, actor string, evidence []model.CloseEvidence) error {
	shown, err := c.crunchShow(ctx, uid)
	if err != nil {
		return err
	}
	if shown.Issue.Status != "open" {
		if reason := derefString(shown.Issue.ClosedReason); reason != string(model.ReasonDone) {
			return fmt.Errorf("%s is already closed as %s", shown.Issue.ShortID, reason)
		}
		return nil
	}
	body := closeBody(model.CloseIssueCmd{Actor: actor, Reason: model.ReasonDone, Evidence: evidence,
		// Each message names its Issue: kata can be set to refuse the same close message on siblings.
		Message: fmt.Sprintf("Closed by the Crunch run: the work on %s is finished and its evidence is attached.", shown.Issue.ShortID)})
	// closeBody reads a kind it does not know as an Issue ref; a confirmed claim names a comment.
	for i, e := range evidence {
		if e.Kind == EvidenceConfirmedClaim {
			body.Evidence[i] = g.Evidence{Type: string(e.Kind), Comment: &e.Value}
		}
	}
	// The revision tells this close from one before a reopen. Without a key kata answers 200 for an Issue already closed.
	key := fmt.Sprintf("tern-kata-crunch-close-%s-%d", uid, shown.Issue.Revision)
	_, err = c.CloseIssueWithResponse(ctx, &g.CloseIssueRequestOptions{
		PathParams: &g.CloseIssuePath{ProjectID: shown.Issue.ProjectID, Ref: uid},
		Header:     &g.CloseIssueHeaders{IdempotencyKey: &key}, Body: &body})
	return daemonError(err)
}

// HandOverCrunchIssue hands uid to the person: the needs-review label, a needs-human signal with message, and no claim.
func (c *Client) HandOverCrunchIssue(ctx context.Context, uid, actor, message string) error {
	shown, err := c.crunchShow(ctx, uid)
	if err != nil {
		return err
	}
	if _, _, err := c.updateLabels(ctx, shown.Issue.ProjectID, uid, actor, []string{needsReviewLabel}, nil); err != nil {
		return daemonError(err)
	}
	if err := c.patchCrunch(ctx, uid, actor, map[string]any{
		model.WorkAttentionKey: model.WorkAttentionNeedsHuman, model.WorkAttentionMsgKey: message,
	}); err != nil {
		return err
	}
	// Released last, so that the Issue is not ready for another session before it says why it was handed over.
	return c.ReleaseCrunchIssue(ctx, uid, actor)
}

// CommentCrunch writes body as a comment of the run whose Issue is run on uid and returns the comment's uid.
func (c *Client) CommentCrunch(ctx context.Context, run, uid, actor, body string) (commentUID string, err error) {
	shown, err := c.crunchShow(ctx, uid)
	if err != nil {
		return "", err
	}
	// The name goes in the body, as `kata comment` sends it: a teammate tagged on the request only is display attribution, which
	// kata does not count when it weighs who confirmed a claim.
	name := crunchTeammate
	// A repeat of a command whose answer was lost gets the comment it made, not a second one. Another run that writes the
	// same words writes its own.
	key := fmt.Sprintf("tern-kata-crunch-comment-%x", sha256.Sum256([]byte(run+"\x00"+uid+"\x00"+body)))
	r, err := c.CreateCommentWithResponse(ctx, &g.CreateCommentRequestOptions{
		PathParams: &g.CreateCommentPath{ProjectID: strconv.FormatInt(shown.Issue.ProjectID, 10), Ref: uid},
		Body:       &g.CreateCommentBody{Actor: &actor, Body: body, Teammate: &name},
		Header:     &g.CreateCommentHeaders{IdempotencyKey: &key}})
	if err != nil {
		return "", daemonError(err)
	}
	return r.JSON200.Comment.UID, nil
}

// ReadCrunchIssue reads what the run's checks look at on uid.
func (c *Client) ReadCrunchIssue(ctx context.Context, uid string) (CrunchIssueState, error) {
	shown, err := c.crunchShow(ctx, uid)
	if err != nil {
		return CrunchIssueState{}, err
	}
	issue := shown.Issue
	state := CrunchIssueState{
		Status: issue.Status, ClosedReason: derefString(issue.ClosedReason), Owner: derefString(issue.Owner),
		Mark: crunchMark(issue.Metadata), Claim: crunchClaim(shown),
	}
	state.PRURL, _ = issue.Metadata[model.WorkPRURLKey].(string)
	state.claimMarks(issue.Metadata)
	state.ClosedAt = derefTime(issue.ClosedAt)
	state.Attention, _ = issue.Metadata[model.WorkAttentionKey].(string)
	state.AttentionMsg, _ = issue.Metadata[model.WorkAttentionMsgKey].(string)
	if required, ok := issue.Metadata[verifyRequiredKey].(bool); ok {
		state.VerifyRequired = &required
	}
	if issue.Status != "open" {
		if state.ClosedBy, err = c.crunchCloser(ctx, uid); err != nil {
			return CrunchIssueState{}, err
		}
	}
	for _, label := range shown.Labels {
		state.Labels = append(state.Labels, label.Label)
	}
	for _, e := range shown.CloseEvidence {
		state.Evidence = append(state.Evidence, crunchEvidence(e))
	}
	return state, nil
}

// claimMarks reads who holds the claim from an Issue's metadata.
func (s *CrunchIssueState) claimMarks(metadata map[string]any) {
	s.Teammate, _ = metadata[teammateKey].(string)
	// kata-plugin makes the teammate of the subagent's name where its host has one, else of its id. An Issue may keep the
	// marks of an earlier host, so those the teammate is made of win.
	s.Session, s.Subagent = "", ""
	for _, host := range delegateHosts {
		id, _ := metadata[host+".subagent_id"].(string)
		if id == "" {
			continue
		}
		name, _ := metadata[host+".subagent_name"].(string)
		session, _ := metadata[host+".session_id"].(string)
		if made := cmp.Or(name, id); s.Subagent == "" || crunchMadeOf(s.Teammate, made) {
			s.Session, s.Subagent = session, made
		}
	}
}

func derefTime(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

// crunchCloser is the teammate name of the request that closed uid, "" when it named none. kata keeps it on the close event.
func (c *Client) crunchCloser(ctx context.Context, uid string) (string, error) {
	view, history := model.DetailDaemonView(), true
	response, err := c.ReadUISnapshotWithResponse(ctx, &g.ReadUISnapshotRequestOptions{
		Query: &g.ReadUISnapshotQuery{View: &view, SelectedIssueUID: &uid, IncludeHistory: &history},
	}, plainOverSocket)
	if err != nil {
		return "", daemonError(err)
	}
	selected := response.JSON200.Selected
	if selected == nil {
		return "", fmt.Errorf("kata returned no history for the closed Issue %s", uid)
	}
	if event := selected.EffectiveCloseEvent; event != nil {
		var payload struct {
			Teammate string `json:"attributed_teammate"`
		}
		if err := json.Unmarshal([]byte(event.Payload), &payload); err != nil {
			return "", err
		}
		return payload.Teammate, nil
	}
	for _, e := range slices.Backward(selected.History) {
		if e.Type == "issue.closed" {
			return derefString(e.AttributedTeammate), nil
		}
	}
	return "", nil
}

func crunchEvidence(e g.RetainedEvidence) model.CloseEvidence {
	value := func(values ...*string) string {
		for _, v := range values {
			if s := derefString(v); s != "" {
				return s
			}
		}
		return strings.Join(e.Paths, ",")
	}
	// Each kind fills one of these fields.
	return model.CloseEvidence{Kind: model.CloseEvidenceKind(e.Type),
		Value: value(e.Sha, e.URL, e.Command, e.Comment, e.IssueRef, e.Rationale, e.Account, e.AttachmentID)}
}

// crunchDesignHead starts the comment that holds a design. A second agent's answer to it rules on the design, not on work.
const crunchDesignHead = "Crunch design\n\n"

// crunchClaim finds the latest claim: a comment someone confirmed or refuted, or one that supersedes another, a design apart.
// kata has no mark of its own for a claim nobody has answered. Comments come oldest first.
func crunchClaim(shown *g.ShowIssueResponseBody) *CrunchClaim {
	claims := map[string]bool{}
	if commentsCut(shown) {
		return nil
	}
	for _, comment := range shown.Comments {
		switch derefString(comment.ReplyKind) {
		case "confirm", "refute":
			claims[derefString(comment.ReplyToUID)] = true
		case "supersede":
			claims[comment.UID] = true
		}
	}
	var latest *g.CommentOut
	for i := range shown.Comments {
		comment := &shown.Comments[i]
		kind := derefString(comment.ReplyKind)
		if claims[comment.UID] && kind != "confirm" && kind != "refute" && !strings.HasPrefix(comment.Body, crunchDesignHead) {
			latest = comment
		}
	}
	if latest == nil {
		return nil
	}
	claim := &CrunchClaim{Comment: derefString(latest.Handle), Actor: latest.Author, Teammate: commentTeammate(*latest)}
	if claim.Comment == "" {
		claim.Comment = "c:" + strings.ToLower(latest.UID)
	}
	if shown.Verification == nil || !slices.ContainsFunc(shown.Verification.Confirmed, func(confirmed g.ConfirmedClaim) bool {
		return confirmed.Comment == claim.Comment
	}) {
		return claim
	}
	for _, comment := range slices.Backward(shown.Comments) {
		if derefString(comment.ReplyKind) != "confirm" || derefString(comment.ReplyToUID) != latest.UID {
			continue
		}
		by := CrunchConfirmation{Actor: comment.Author, Teammate: commentTeammate(comment)}
		// kata counts no confirmation by the claim's own author under its teammate, or one too short.
		if (by.Actor == claim.Actor && by.Teammate == claim.Teammate) || len([]rune(strings.Join(strings.Fields(comment.Body), " "))) < 40 {
			continue
		}
		claim.Confirmation = &by
		break
	}
	return claim
}
