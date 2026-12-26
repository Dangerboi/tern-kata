package model

import (
	"net/url"
	"strings"
	"unicode"
)

// Metadata keys of an Issue's pull request, written by an agent or a tool with forge access, and the words a closed Issue
// whose pull request is still open is flagged with.
const (
	WorkPRURLKey   = "work.pr_url"
	WorkPRStateKey = "work.pr_state"
	OpenPRWords    = "PR open"
)

// WorkPR is an Issue's pull request as last written to its metadata. State is "open", "merged", "closed" or "". Text is what
// the detail shows of the URL, "" without one. Href is set only for an http(s) URL that is safe to hand to Tern as a link.
type WorkPR struct{ State, Text, Href string }

// IssueWorkPR reads the pull request of an open or closed Issue. A missing or unknown state and a missing or blank URL are
// left empty; it reports false when both are.
func IssueWorkPR(issue Issue) (WorkPR, bool) {
	pr := WorkPR{State: workPRState(issue)}
	raw, _ := issue.Metadata[WorkPRURLKey].(string)
	raw = strings.TrimSpace(raw)
	if u := linkable(raw); u != nil {
		pr.Href = u.String()
		pr.Text = strings.TrimPrefix(pr.Href, u.Scheme+"://")
	} else {
		// shown as words, so a bad value is seen; what would reorder or hide them is taken out
		pr.Text = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			if !unicode.IsSpace(r) && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
				return -1
			}
			return r
		}, raw)), " ")
	}
	return pr, pr.State != "" || pr.Text != ""
}

// ClosedWithOpenPR reports a closed Issue whose pull request was last reported open. It reads no URL.
func ClosedWithOpenPR(issue Issue) bool {
	return IsClosed(issue) && workPRState(issue) == "open"
}

func workPRState(issue Issue) string {
	switch state, _ := issue.Metadata[WorkPRStateKey].(string); state {
	case "open", "merged", "closed":
		return state
	}
	return ""
}

// linkable is raw as a URL Tern may open: http or https with a host and no user name or password. Tern opens any scheme,
// and a value with none as a local file.
func linkable(raw string) *url.URL {
	if strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return nil
	}
	return u
}
