package data

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// This file is the only place that runs `gh`. Every call is an argument array, never a shell string, ends after ghTimeout and reads
// JSON where `gh` has it. Titles, bodies and branch names reach `gh` as the value of a `--flag=value` argument, so none of them
// reads as a flag.

const (
	ghTimeout = time.Minute
	// ghMaxFiles is the most files GitHub lists for a pull request.
	ghMaxFiles = 3000
)

// netUntilKey carries the time by which the calls to GitHub under a context, all together, have to be over.
type netUntilKey struct{}

// withNetUntil ends every `gh` call and fetch made under ctx by until. Calls to Kata are not held to it, so that no write is
// cut off halfway.
func withNetUntil(ctx context.Context, until time.Time) context.Context {
	return context.WithValue(ctx, netUntilKey{}, until)
}

// netContext is the context for one call to GitHub under ctx.
func netContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if until, ok := ctx.Value(netUntilKey{}).(time.Time); ok {
		return context.WithDeadline(ctx, until)
	}
	return ctx, func() {}
}

// ghDeniedError is a failure whose GraphQL answer says by its kind that GitHub will not show what was asked for.
type ghDeniedError struct{ error }

// ghFailed is the error of a `gh` that printed out and then failed, saying said.
func ghFailed(args []string, out []byte, said string) error {
	err := fmt.Errorf("gh %s: %s", ghVerb(args), said)
	var answer struct {
		Errors []struct {
			Type string `json:"type"`
		} `json:"errors"`
	}
	if json.Unmarshal(out, &answer) == nil {
		for _, e := range answer.Errors {
			switch e.Type {
			case "NOT_FOUND", "FORBIDDEN", "INSUFFICIENT_SCOPES":
				return ghDeniedError{err}
			}
		}
	}
	return err
}

// sleptKey carries the flag that a `gh` call under a context sets when the machine slept during it.
type sleptKey struct{}

// withSleepWatch sets slept when a `gh` call under ctx takes longer than any call may: only a machine that slept does that.
func withSleepWatch(ctx context.Context, slept *bool) context.Context {
	return context.WithValue(ctx, sleptKey{}, slept)
}

// runGH runs `gh` in dir and returns what it printed.
func (g *Gateway) runGH(ctx context.Context, dir string, args ...string) ([]byte, error) {
	if slept, ok := ctx.Value(sleptKey{}).(*bool); ok {
		// The wall clock: the monotonic one that bounds the call may stand still while the machine sleeps.
		start := g.now().Round(0)
		defer func() {
			if g.now().Round(0).Sub(start) > ghTimeout+10*time.Second {
				*slept = true
			}
		}()
	}
	ctx, until := netContext(ctx)
	defer until()
	ctx, cancel := context.WithTimeout(ctx, ghTimeout)
	defer cancel()
	if g.gh != nil {
		return g.gh(ctx, dir, args...)
	}
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1")
	// A child of `gh` that keeps the pipes open would otherwise hold the call past its limit.
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		switch {
		case errors.Is(err, exec.ErrNotFound):
			return nil, errors.New("`gh`, GitHub's command line, is not installed")
		case ctx.Err() != nil:
			return nil, fmt.Errorf("gh %s did not answer: %w", ghVerb(args), ctx.Err())
		}
		return nil, ghFailed(args, stdout.Bytes(), cmp.Or(ghSaid(stderr.String()), err.Error()))
	}
	return stdout.Bytes(), nil
}

// ghVerb names a call in an error without its arguments, which may hold a whole PR body.
func ghVerb(args []string) string { return strings.Join(args[:min(len(args), 2)], " ") }

// ghSaid is what `gh` printed about a failure, on one line and bounded.
func ghSaid(stderr string) string {
	said := []rune(oneLine(strings.Join(strings.Fields(stderr), " ")))
	if len(said) > 300 {
		return string(said[:300]) + "…"
	}
	return string(said)
}

func (g *Gateway) ghJSON(ctx context.Context, dir string, into any, args ...string) error {
	out, err := g.runGH(ctx, dir, args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(out, into); err != nil {
		return fmt.Errorf("gh %s printed what cannot be read: %w", ghVerb(args), err)
	}
	return nil
}

// ghRepository is a repository pull requests go to. Methods are the merge methods it allows, the preferred one first.
type ghRepository struct {
	Name string
	// Full is the name GitHub gives it now, with Name's host: after a rename it differs from Name.
	Full          string
	DefaultBranch string
	Permission    string
	Methods       []string
}

// mayMerge says whether the permission GitHub gives the viewer includes merging.
func (r ghRepository) mayMerge() bool {
	return r.Permission == "ADMIN" || r.Permission == "MAINTAIN" || r.Permission == "WRITE"
}

// ghRepoInfo reads the repository name: owner/repo, with the host in front off github.com.
func (g *Gateway) ghRepoInfo(ctx context.Context, dir, name string) (ghRepository, error) {
	var view struct {
		DefaultBranchRef struct {
			Name string `json:"name"`
		} `json:"defaultBranchRef"`
		NameWithOwner      string `json:"nameWithOwner"`
		ViewerPermission   string `json:"viewerPermission"`
		SquashMergeAllowed bool   `json:"squashMergeAllowed"`
		MergeCommitAllowed bool   `json:"mergeCommitAllowed"`
		RebaseMergeAllowed bool   `json:"rebaseMergeAllowed"`
	}
	if err := g.ghJSON(ctx, dir, &view, "repo", "view", name, "--json",
		"nameWithOwner,defaultBranchRef,viewerPermission,squashMergeAllowed,mergeCommitAllowed,rebaseMergeAllowed"); err != nil {
		return ghRepository{}, err
	}
	repo := ghRepository{Name: name, Full: view.NameWithOwner, DefaultBranch: view.DefaultBranchRef.Name, Permission: view.ViewerPermission}
	if host, _ := ghHost(name); host != "" && repo.Full != "" {
		repo.Full = host + "/" + repo.Full
	}
	for _, method := range []struct {
		name    string
		allowed bool
	}{{"squash", view.SquashMergeAllowed}, {"merge", view.MergeCommitAllowed}, {"rebase", view.RebaseMergeAllowed}} {
		if method.allowed {
			repo.Methods = append(repo.Methods, method.name)
		}
	}
	return repo, nil
}

type ghCheckState string

const (
	ghCheckPending ghCheckState = "pending"
	ghCheckPassed  ghCheckState = "passed"
	ghCheckFailed  ghCheckState = "failed"
)

type ghCheck struct {
	Name  string
	State ghCheckState
}

// ghPullRequest is one read of a pull request. State, Mergeable, MergeState and ReviewDecision are GitHub's words.
type ghPullRequest struct {
	URL    string
	Number int
	// State is OPEN, CLOSED or MERGED.
	State string
	Draft bool
	// Head is the commit the branch HeadBranch of the repository of HeadOwner stands at; Base is a branch name.
	Head       string
	HeadBranch string
	HeadOwner  string
	Base       string
	// Mergeable is MERGEABLE, CONFLICTING or UNKNOWN. MergeState says BEHIND only where the base is protected for it: ghBehindBy
	// tells for any.
	Mergeable        string
	MergeState       string
	ReviewDecision   string
	ChangesRequested bool
	Rollup           []ghRollup
	MergeCommit      string
}

// ghRollup is one entry of statusCheckRollup: a check run, or a commit status with its own names.
type ghRollup struct {
	Name         string    `json:"name"`
	WorkflowName string    `json:"workflowName"`
	Status       string    `json:"status"`
	Conclusion   string    `json:"conclusion"`
	Context      string    `json:"context"`
	State        string    `json:"state"`
	StartedAt    time.Time `json:"startedAt"`
	// DetailsURL of a check run of GitHub Actions names its workflow run.
	DetailsURL string `json:"detailsUrl"`
}

// run is the number of the workflow run of the entry, 0 for any other check.
func (r ghRollup) run() int64 {
	_, rest, found := strings.Cut(r.DetailsURL, "/actions/runs/")
	if !found {
		return 0
	}
	id, _, _ := strings.Cut(rest, "/")
	n, _ := strconv.ParseInt(id, 10, 64)
	return n
}

func (r ghRollup) state() ghCheckState {
	word := r.State
	if r.Status != "" {
		if r.Status != "COMPLETED" {
			return ghCheckPending
		}
		word = r.Conclusion
	}
	switch word {
	case "SUCCESS", "NEUTRAL", "SKIPPED":
		return ghCheckPassed
	case "PENDING", "EXPECTED", "":
		return ghCheckPending
	}
	return ghCheckFailed
}

// ghChecks are the checks of the rollup by workflow and name. Of a check that the same event ran again only its newest run
// counts, events saying which event started each workflow run. Any other entries of one name count together, the worst of them
// deciding: nothing tells which replaced which. So do the jobs of one workflow run that have one name, as a matrix gives.
func ghChecks(rollup []ghRollup, events map[int64]string) []ghCheck {
	type key struct{ workflow, name, event string }
	var keys []key
	var newest []ghRollup
	at := map[key]int{}
	worst := map[ghCheckState]int{ghCheckPassed: 0, ghCheckPending: 1, ghCheckFailed: 2}
	for _, r := range rollup {
		k := key{r.WorkflowName, cmp.Or(r.Name, r.Context), events[r.run()]}
		i, seen := at[k]
		switch {
		case !seen:
			at[k] = len(keys)
			keys, newest = append(keys, k), append(newest, r)
		case k.event == "" || r.run() == newest[i].run():
			if worst[r.state()] > worst[newest[i].state()] {
				newest[i] = r
			}
		// A queued run has the time it was queued; one without a time has not started either and is the newest.
		case r.StartedAt.IsZero() || !newest[i].StartedAt.IsZero() && r.StartedAt.After(newest[i].StartedAt):
			newest[i] = r
		}
	}
	checks := make([]ghCheck, len(keys))
	for i, k := range keys {
		name := k.name
		if k.workflow != "" {
			name = k.workflow + " / " + name
		}
		checks[i] = ghCheck{Name: name, State: newest[i].state()}
	}
	return checks
}

// ghHost splits the host off a repository name that carries one.
func ghHost(repo string) (host, path string) {
	if parts := strings.Split(repo, "/"); len(parts) == 3 {
		return parts[0], parts[1] + "/" + parts[2]
	}
	return "", repo
}

// ghHeadRuns reads the workflow runs of the commit head: which event started each, and the names of those not completed.
func (g *Gateway) ghHeadRuns(ctx context.Context, dir, repo, head string) (events map[int64]string, running []string, err error) {
	out, err := g.runGH(ctx, dir, ghAPIArgs(repo, "actions/runs?per_page=100&head_sha="+url.QueryEscape(head), "--paginate")...)
	if err != nil {
		return nil, nil, err
	}
	events = map[int64]string{}
	total := 0
	// `gh api --paginate` prints one object for each page.
	for pages := json.NewDecoder(bytes.NewReader(out)); ; {
		var page struct {
			Total *int `json:"total_count"`
			Runs  []struct {
				ID     int64  `json:"id"`
				Name   string `json:"name"`
				Event  string `json:"event"`
				Status string `json:"status"`
			} `json:"workflow_runs"`
		}
		if err := pages.Decode(&page); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, nil, fmt.Errorf("gh api printed workflow runs that cannot be read: %w", err)
		}
		if page.Total == nil {
			return nil, nil, errors.New("gh api did not say how many workflow runs there are")
		}
		total = *page.Total
		for _, run := range page.Runs {
			events[run.ID] = run.Event
			if run.Status != "completed" {
				running = append(running, run.Name)
			}
		}
	}
	if len(events) < total {
		running = append(running, "some that GitHub does not list")
	}
	return events, running, nil
}

// ghMergeQueue says whether the base of the pull request takes it through a merge queue only, where `gh pr merge` would queue it
// and report success. `gh pr view` does not tell.
func (g *Gateway) ghMergeQueue(ctx context.Context, dir, repo string, number int) (bool, error) {
	host, path := ghHost(repo)
	owner, name, _ := strings.Cut(path, "/")
	args := []string{"api", "graphql"}
	if host != "" {
		args = append(args, "--hostname="+host)
	}
	args = append(args, "-f", "query=query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){pullRequest(number:$number){isMergeQueueEnabled}}}",
		"-f", "owner="+owner, "-f", "name="+name, "-F", "number="+strconv.Itoa(number))
	var out struct {
		Data struct {
			Repository struct {
				PullRequest struct {
					Queue *bool `json:"isMergeQueueEnabled"`
				} `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := g.ghJSON(ctx, dir, &out, args...); err != nil {
		return false, err
	}
	if out.Data.Repository.PullRequest.Queue == nil {
		return false, errors.New("gh api did not say whether the base has a merge queue")
	}
	return *out.Data.Repository.PullRequest.Queue, nil
}

// ghPR reads the pull request number of repo afresh. number may also be its URL, with repo "".
func (g *Gateway) ghPR(ctx context.Context, dir, repo string, number int) (ghPullRequest, error) {
	return g.ghViewPR(ctx, dir, strconv.Itoa(number), "--repo="+repo)
}

// ghPRAt reads the pull request at url.
func (g *Gateway) ghPRAt(ctx context.Context, dir, url string) (ghPullRequest, error) {
	return g.ghViewPR(ctx, dir, url)
}

func (g *Gateway) ghViewPR(ctx context.Context, dir string, which ...string) (ghPullRequest, error) {
	var view struct {
		URL             string `json:"url"`
		Number          int    `json:"number"`
		State           string `json:"state"`
		IsDraft         bool   `json:"isDraft"`
		HeadRefOid      string `json:"headRefOid"`
		HeadRefName     string `json:"headRefName"`
		BaseRefName     string `json:"baseRefName"`
		Mergeable       string `json:"mergeable"`
		MergeStateState string `json:"mergeStateStatus"`
		ReviewDecision  string `json:"reviewDecision"`
		HeadOwner       struct {
			Login string `json:"login"`
		} `json:"headRepositoryOwner"`
		Reviews []struct {
			State  string `json:"state"`
			Author struct {
				Login string `json:"login"`
			} `json:"author"`
		} `json:"reviews"`
		StatusCheckRollup []ghRollup `json:"statusCheckRollup"`
		MergeCommit       *struct {
			OID string `json:"oid"`
		} `json:"mergeCommit"`
	}
	args := append(append([]string{"pr", "view"}, which...), "--json", "url,number,state,isDraft,headRefOid,headRefName,"+
		"headRepositoryOwner,baseRefName,mergeable,mergeStateStatus,reviewDecision,reviews,statusCheckRollup,mergeCommit")
	if err := g.ghJSON(ctx, dir, &view, args...); err != nil {
		return ghPullRequest{}, err
	}
	pr := ghPullRequest{URL: view.URL, Number: view.Number, State: view.State, Draft: view.IsDraft, Head: view.HeadRefOid,
		HeadBranch: view.HeadRefName, HeadOwner: view.HeadOwner.Login, Base: view.BaseRefName, Mergeable: view.Mergeable,
		MergeState: view.MergeStateState, ReviewDecision: view.ReviewDecision, Rollup: view.StatusCheckRollup}
	// Each reviewer's last verdict counts, the reviews coming oldest first: a comment replaces none, and neither does asking them
	// again, which `latestReviews` would both do.
	verdicts := map[string]string{}
	for _, review := range view.Reviews {
		switch review.State {
		case "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			verdicts[review.Author.Login] = review.State
		}
	}
	for _, verdict := range verdicts {
		pr.ChangesRequested = pr.ChangesRequested || verdict == "CHANGES_REQUESTED"
	}
	pr.ChangesRequested = pr.ChangesRequested || view.ReviewDecision == "CHANGES_REQUESTED"
	if view.MergeCommit != nil {
		pr.MergeCommit = view.MergeCommit.OID
	}
	return pr, nil
}

// ghAPIArgs calls the REST path of repo, on the host its name carries.
func ghAPIArgs(repo, path string, extra ...string) []string {
	args := []string{"api"}
	host, repo := ghHost(repo)
	if host != "" {
		args = append(args, "--hostname="+host)
	}
	return append(append(args, extra...), "repos/"+repo+"/"+path)
}

// ghComparison is how the commit head stands to base: how many of its commits head lacks and where head left it.
type ghComparison struct {
	BehindBy  *int `json:"behind_by"`
	MergeBase struct {
		SHA string `json:"sha"`
	} `json:"merge_base_commit"`
}

func (g *Gateway) ghCompare(ctx context.Context, dir, repo, base, head string) (compared ghComparison, err error) {
	path := "compare/" + escapeRef(base) + "..." + escapeRef(head) + "?per_page=1"
	err = g.ghJSON(ctx, dir, &compared, ghAPIArgs(repo, path)...)
	return compared, err
}

// ghBehindBy is how many commits of the branch base the commit head lacks.
func (g *Gateway) ghBehindBy(ctx context.Context, dir, repo, base, head string) (int, error) {
	compared, err := g.ghCompare(ctx, dir, repo, base, head)
	if err != nil {
		return 0, err
	}
	if compared.BehindBy == nil {
		return 0, errors.New("gh api did not say how far the branch is behind")
	}
	return *compared.BehindBy, nil
}

// ghFileAt is the content of the file at path at ref, found false when GitHub says there is none.
func (g *Gateway) ghFileAt(ctx context.Context, dir, repo, path, ref string) (content []byte, found bool, err error) {
	parts := strings.Split(path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	out, err := g.runGH(ctx, dir, ghAPIArgs(repo, "contents/"+strings.Join(parts, "/")+"?ref="+url.QueryEscape(ref),
		"-H", "Accept: application/vnd.github.raw+json")...)
	switch {
	case err != nil && strings.Contains(err.Error(), "HTTP 404"):
		return nil, false, nil
	case err != nil:
		return nil, false, err
	}
	return out, true, nil
}

// ghHasChecks says whether the commit at the head of ref has any check run or commit status.
func (g *Gateway) ghHasChecks(ctx context.Context, dir, repo, ref string) (bool, error) {
	for _, what := range []string{"check-runs", "status"} {
		var out struct {
			Total *int `json:"total_count"`
		}
		if err := g.ghJSON(ctx, dir, &out, ghAPIArgs(repo, "commits/"+url.PathEscape(ref)+"/"+what+"?per_page=1")...); err != nil {
			return false, err
		}
		if out.Total == nil {
			return false, errors.New("gh api did not say how many checks the base has")
		}
		if *out.Total > 0 {
			return true, nil
		}
	}
	return false, nil
}

// escapeRef keeps a branch name from being read as part of the path or the query of an API call.
func escapeRef(ref string) string {
	return strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(ref)
}

// errCrunchFilesIncomplete says GitHub answered and the pull request's files still cannot all be told, unlike a `gh` that failed.
var errCrunchFilesIncomplete = errors.New("the pull request's list of changed files is not complete")

// ghPRFiles are the paths the pull request touches, a renamed file under both names. It fails rather than return part of the list.
func (g *Gateway) ghPRFiles(ctx context.Context, dir, repo string, number int) ([]string, error) {
	var pull struct {
		ChangedFiles *int `json:"changed_files"`
	}
	at := "pulls/" + strconv.Itoa(number)
	if err := g.ghJSON(ctx, dir, &pull, ghAPIArgs(repo, at)...); err != nil {
		return nil, err
	}
	switch {
	case pull.ChangedFiles == nil:
		return nil, fmt.Errorf("%w: GitHub did not say how many there are", errCrunchFilesIncomplete)
	case *pull.ChangedFiles > ghMaxFiles:
		return nil, fmt.Errorf("%w: it changes %d files, and GitHub lists only %d", errCrunchFilesIncomplete, *pull.ChangedFiles, ghMaxFiles)
	}
	out, err := g.runGH(ctx, dir, ghAPIArgs(repo, at+"/files?per_page=100", "--paginate")...)
	if err != nil {
		return nil, err
	}
	// `gh api --paginate` prints one array, or one for each page, as its version has it.
	var files []string
	listed := 0
	for pages := json.NewDecoder(bytes.NewReader(out)); ; {
		var page []struct {
			Filename string `json:"filename"`
			Previous string `json:"previous_filename"`
		}
		if err := pages.Decode(&page); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("%w: it cannot be read: %w", errCrunchFilesIncomplete, err)
		}
		for _, file := range page {
			if file.Filename == "" {
				return nil, fmt.Errorf("%w: a file is listed without its name", errCrunchFilesIncomplete)
			}
			listed++
			files = append(files, file.Filename)
			if file.Previous != "" {
				files = append(files, file.Previous)
			}
		}
	}
	if listed != *pull.ChangedFiles {
		return nil, fmt.Errorf("%w: it changes %d files and %d were listed", errCrunchFilesIncomplete, *pull.ChangedFiles, listed)
	}
	return files, nil
}

// ghListedPR is a pull request as `gh pr list` names it.
type ghListedPR struct {
	URL       string `json:"url"`
	Number    int    `json:"number"`
	Base      string `json:"baseRefName"`
	Body      string `json:"body"`
	HeadOwner struct {
		Login string `json:"login"`
	} `json:"headRepositoryOwner"`
}

// ghOpenPR is the open pull request of repo whose head is branch in the repository of headOwner, found false without one. Of
// several, one into base whose body carries marker comes first, then any into base; ours says it is the former.
func (g *Gateway) ghOpenPR(ctx context.Context, dir, repo, headOwner, branch, base, marker string) (pr ghListedPR, ours, found bool, err error) {
	var list []ghListedPR
	if err := g.ghJSON(ctx, dir, &list, "pr", "list", "--repo="+repo, "--head="+branch, "--state=open", "--limit=100",
		"--json", "url,number,baseRefName,body,headRepositoryOwner"); err != nil {
		return ghListedPR{}, false, false, err
	}
	best := 0
	for _, p := range list {
		if !strings.EqualFold(p.HeadOwner.Login, headOwner) {
			continue
		}
		rank := 1
		if p.Base == base {
			rank = 2
			if strings.Contains(p.Body, marker) {
				rank = 3
			}
		}
		if rank > best {
			pr, best = p, rank
		}
	}
	return pr, best == 3, best > 0, nil
}

// ghNewPR is a pull request to open. Head is a branch, or owner:branch from a fork.
type ghNewPR struct {
	Head, Base, Title, Body string
}

// ghCreatePR opens the pull request in repo and returns where it is.
func (g *Gateway) ghCreatePR(ctx context.Context, dir, repo string, pr ghNewPR) (address string, number int, err error) {
	out, err := g.runGH(ctx, dir, "pr", "create", "--repo="+repo, "--head="+pr.Head, "--base="+pr.Base, "--title="+pr.Title, "--body="+pr.Body)
	if err != nil {
		return "", 0, err
	}
	// The URL is the last line `gh pr create` prints.
	lines := strings.Fields(string(out))
	if len(lines) > 0 {
		address = lines[len(lines)-1]
		if _, last, found := strings.Cut(address, "/pull/"); found {
			if number, err = strconv.Atoi(last); err == nil && number > 0 {
				return address, number, nil
			}
		}
	}
	return "", 0, errors.New("gh pr create did not print the address of the pull request")
}

// ghMergePR merges the pull request with method (squash, merge or rebase), and only while its head is still head.
func (g *Gateway) ghMergePR(ctx context.Context, dir, repo string, number int, method, head string) error {
	if method != "squash" && method != "merge" && method != "rebase" {
		return fmt.Errorf("%q is no way to merge a pull request", method)
	}
	_, err := g.runGH(ctx, dir, "pr", "merge", strconv.Itoa(number), "--repo="+repo, "--"+method, "--match-head-commit="+head)
	return err
}
