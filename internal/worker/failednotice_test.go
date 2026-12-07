package worker

import (
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

func failedJournal(summary string) *Journal {
	j := &Journal{RunUID: "run1", JobName: "nightly", Issue: &JournalIssue{}, Outcome: &Outcome{Status: cronjob.RunFailed, Summary: summary}}
	j.Issue.Ref = "app#7"
	return j
}

func TestFailedNoticeLeadsWithTheReasonCodeAndItsFirstDetailLine(t *testing.T) {
	got := failedNotice(failedJournal("reason: agent_not_started\nthe agent showed no sign of work\nmore"), nil)
	want := `Run run1 of "nightly" on app#7 failed: agent_not_started: the agent showed no sign of work`
	if got != want {
		t.Fatalf("notice %q, want %q", got, want)
	}
	if got := failedNotice(failedJournal("suite broke\nsecond line"), nil); !strings.HasSuffix(got, "failed: suite broke") {
		t.Fatalf("a failure without a reason code reads %q, want its first line", got)
	}
}

func TestFailedNoticeNamesAKataPauseAndHowToTurnItBackOn(t *testing.T) {
	got := failedNotice(failedJournal("suite broke"), &PausedJob{JobUID: "job9", Failed: 3, InKata: true})
	want := "The job is now paused in kata after 3 failed runs in a row; turn it back on with p on the Jobs Page, `tern-kata worker resume job9` or `kata cron job resume job9`."
	if !strings.HasSuffix(got, want) {
		t.Fatalf("notice %q lacks %q", got, want)
	}
}

func TestFailedNoticeNamesThePauseAndHowToResume(t *testing.T) {
	got := failedNotice(failedJournal("suite broke"), &PausedJob{JobUID: "job9", Failed: 3})
	want := "The job is now paused after 3 failed runs in a row; resume it with `tern-kata worker resume job9`."
	if !strings.HasSuffix(got, want) {
		t.Fatalf("notice %q lacks %q", got, want)
	}
}
