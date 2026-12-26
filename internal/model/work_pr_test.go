package model_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestIssueWorkPRLinksOnlyWebURLs(t *testing.T) {
	for _, c := range []struct {
		name       string
		url, state any
		want       model.WorkPR
		ok         bool
	}{
		{name: "neither key"},
		{name: "url and state", url: " https://example.com/o/r/pull/1 ", state: "open", want: model.WorkPR{State: "open", Text: "example.com/o/r/pull/1", Href: "https://example.com/o/r/pull/1"}, ok: true},
		{name: "upper-case scheme", url: "HTTPS://example.com/1", want: model.WorkPR{Text: "example.com/1", Href: "https://example.com/1"}, ok: true},
		{name: "http", url: "http://example.com/1", want: model.WorkPR{Text: "example.com/1", Href: "http://example.com/1"}, ok: true},
		{name: "state without url", state: "merged", want: model.WorkPR{State: "merged"}, ok: true},
		{name: "unknown state", state: "draft"},
		{name: "upper-case state", state: "OPEN"},
		{name: "non-string state", state: true},
		{name: "non-string url", url: 7},
		{name: "blank url", url: "  "},
		{name: "javascript", url: "javascript:alert(1)", want: model.WorkPR{Text: "javascript:alert(1)"}, ok: true},
		{name: "file", url: "file:///etc/passwd", want: model.WorkPR{Text: "file:///etc/passwd"}, ok: true},
		{name: "mailto", url: "mailto:a@b.example", want: model.WorkPR{Text: "mailto:a@b.example"}, ok: true},
		{name: "tern scheme", url: "tern-kata://issue/x", want: model.WorkPR{Text: "tern-kata://issue/x"}, ok: true},
		{name: "bare path", url: "/tmp/x", want: model.WorkPR{Text: "/tmp/x"}, ok: true},
		{name: "no scheme", url: "//example.com/1", want: model.WorkPR{Text: "//example.com/1"}, ok: true},
		{name: "no host", url: "https:example.com", want: model.WorkPR{Text: "https:example.com"}, ok: true},
		{name: "port only", url: "https://:443/1", want: model.WorkPR{Text: "https://:443/1"}, ok: true},
		{name: "userinfo", url: "https://github.com@evil.example/1", want: model.WorkPR{Text: "https://github.com@evil.example/1"}, ok: true},
		{name: "embedded space", url: "https://example.com/a  b", want: model.WorkPR{Text: "https://example.com/a b"}, ok: true},
		{name: "control character", url: "https://example.com/\x1b[1m", want: model.WorkPR{Text: "https://example.com/[1m"}, ok: true},
		{name: "format character", url: "https://example.com/\u202egpj", want: model.WorkPR{Text: "https://example.com/gpj"}, ok: true},
		{name: "only format characters", url: "\u200b"},
	} {
		issue := model.Issue{Metadata: map[string]any{}}
		if c.url != nil {
			issue.Metadata[model.WorkPRURLKey] = c.url
		}
		if c.state != nil {
			issue.Metadata[model.WorkPRStateKey] = c.state
		}
		if got, ok := model.IssueWorkPR(issue); got != c.want || ok != c.ok {
			t.Errorf("%s: %+v, %v; want %+v, %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestOnlyAClosedIssueWithAnOpenPRIsFlagged(t *testing.T) {
	for _, c := range []struct {
		status, state string
		want          bool
	}{
		{"closed", "open", true},
		{"closed", "merged", false},
		{"closed", "closed", false},
		{"closed", "", false},
		{"closed", "OPEN", false},
		{"open", "open", false},
	} {
		issue := model.Issue{Status: c.status, Metadata: map[string]any{model.WorkPRStateKey: c.state}}
		if got := model.ClosedWithOpenPR(issue); got != c.want {
			t.Errorf("%s with state %q flagged %v", c.status, c.state, got)
		}
	}
}
