package driver_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

// attentionRequest is a request for dana on an Issue of a Project, read through the same slot reader the gateway uses and
// carrying the reason the attention rules derive from it.
func attentionRequest(t *testing.T, projectID int64, project, short, title, value string, minutesAgo int) model.AttentionRequest {
	t.Helper()
	key := model.NotificationKey("dana")
	slot, err := model.ReadNotificationSlot(key, value)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal([]byte(value), &stored); err != nil {
		t.Fatal(err)
	}
	request := model.AttentionRequest{
		IssueUID: project + "-" + short, ProjectID: projectID, ProjectName: project, ShortID: short, Title: title,
		Updated: now.Add(-time.Duration(minutesAgo) * time.Minute), Group: model.AttentionRequestKind, Slot: slot,
		Revision: 3, Metadata: map[string]any{key: stored},
	}
	request.Reasons = model.AttentionReasons(request.Issue(), &model.AttentionViewer{Actor: "dana", Inbox: "dana"})
	if len(request.Reasons) != 1 {
		t.Fatalf("the fixture %s has reasons %+v, want one request", short, request.Reasons)
	}
	return request
}

// attentionStuck is an Issue an agent stopped on, in the Stuck group.
func attentionStuck(project, short, title, message string, minutesAgo int) model.AttentionRequest {
	request := model.AttentionRequest{
		IssueUID: project + "-" + short, ProjectID: 7, ProjectName: project, ShortID: short, Title: title,
		Updated: now.Add(-time.Duration(minutesAgo) * time.Minute), Group: model.AttentionStuck, Revision: 4,
		Metadata: map[string]any{"work.attention": "stuck", "work.attention_msg": message},
	}
	request.Reasons = model.AttentionReasons(request.Issue(), &model.AttentionViewer{Actor: "dana", Inbox: "dana"})
	return request
}

// attentionRequests are three requests newest first, the second of them in another Project than the Pane's.
func attentionRequests(t *testing.T) []model.AttentionRequest {
	return []model.AttentionRequest{
		attentionRequest(t, 7, "work", "aa11", "Deploy the fix", `{"from":"bob","message":"Please deploy today\nsecond line of the message"}`, 5),
		attentionRequest(t, 8, "other", "bb22", "Review the schema", `{"from":"pip","teammate":"scout","message":"Is this right?","re":"01JABCDEFGHJKMNPQRSTVWXYZ0"}`, 20),
		attentionRequest(t, 7, "work", "cc33", "Release notes", `{"from":"worker","message":"Run held: needs the owner","broadcast":true}`, 60),
	}
}

// attentionPane is the Pane of a user named dana on a Project Collection of "work", the catalog also listing "other".
func attentionPane(t *testing.T) driver.State {
	t.Helper()
	s := projectPane(t, 160, boardCard("work-aa11"))
	s.Model.Actor = "dana"
	s.Model.Snapshot.Catalog = append(s.Model.Snapshot.Catalog, model.CatalogProject{Project: model.Project{ID: 8, UID: "p2", Name: "other"}})
	return s
}

func askedAttention(cmds []model.Cmd) (model.LoadAttention, bool) {
	for _, cmd := range cmds {
		if load, ok := cmd.(model.LoadAttention); ok {
			return load, true
		}
	}
	return model.LoadAttention{}, false
}

func answerAttention(t *testing.T, out driver.Output, requests []model.AttentionRequest) driver.State {
	t.Helper()
	load, ok := askedAttention(out.Cmds)
	if !ok {
		t.Fatalf("no attention read asked for: %#v", out.Cmds)
	}
	return step(t, out.State, model.AttentionLoaded{Request: load.Request, Requests: requests}).State
}

// attentionPageWith is the Pane on the Attention Page with the read answered.
func attentionPageWith(t *testing.T, requests []model.AttentionRequest) driver.State {
	t.Helper()
	return answerAttention(t, step(t, attentionPane(t), key("6")), requests)
}

func attentionCardText(t *testing.T, s driver.State, uid string) string {
	t.Helper()
	id := view.AttentionListID + "." + uid
	var text string
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		if n.ID == id || strings.HasPrefix(n.ID, id+".") {
			text += wireText(n)
		}
	}
	if text == "" {
		t.Fatalf("the Attention Page draws no card for %s", uid)
	}
	return text
}

func TestAttentionPageKeyReadsTheInboxAddressAndThePageBarShowsThePage(t *testing.T) {
	s := attentionPane(t)
	out := step(t, s, key("6"))
	load, ok := askedAttention(out.Cmds)
	if !ok || load.Address != "dana" || load.Workspace != "/repo" {
		t.Fatalf("cmds %#v, want a read of dana's requests", out.Cmds)
	}
	m := out.State.Model
	if m.Page != model.PageAttention || m.CurrentMode() != model.ModeAttention || !pageBarDrawn(t, m, "6") {
		t.Fatalf("page %v mode %q, want the Attention Page with its Page bar entry", m.Page, m.CurrentMode())
	}
	if len(m.VisibleColumns()) != 1 || m.VisibleColumns()[0] != model.ColumnList {
		t.Errorf("columns %v, want the one full-width list", m.VisibleColumns())
	}
	if _, ok := askedAttention(step(t, s, click(pageBarEntry(t, m, "6"), view.KeyClick("6"))).Cmds); !ok {
		t.Error("clicking the Attention entry asks for no requests")
	}
	if back := step(t, out.State, key("1")); back.State.Model.Page != model.PageIssues {
		t.Errorf("1 leaves the Attention Page on page %v", back.State.Model.Page)
	}
}

func TestAttentionPageReadsTheInboxUserInsteadOfTheActor(t *testing.T) {
	s := attentionPane(t)
	s.Model.InboxUser = "coordinator/pip"
	load, ok := askedAttention(step(t, s, key("6")).Cmds)
	if !ok || load.Address != "coordinator/pip" {
		t.Fatalf("read %+v, want coordinator/pip's", load)
	}
}

func TestAttentionPageListsRequestsWithTheirSenderCommentHandleAndFirstLine(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))

	wantText(t, "work request", attentionCardText(t, s, "work-aa11"), "work#aa11", "Deploy the fix", "bob", "5m ago", "Please deploy today")
	if strings.Contains(attentionCardText(t, s, "other-bb22"), "second line") {
		t.Error("a row that is not selected draws more than the message's first line")
	}
	wantText(t, "other Project's request", attentionCardText(t, s, "other-bb22"), "other#bb22", "Review the schema", "pip/scout", "on a comment", "Is this right?")
	wantText(t, "broadcast request", attentionCardText(t, s, "work-cc33"), "work#cc33", "worker", "Run held: needs the owner")

	text := wireTextOf(t, s)
	first, second, third := strings.Index(text, "work#aa11"), strings.Index(text, "other#bb22"), strings.Index(text, "work#cc33")
	if !(first >= 0 && first < second && second < third) {
		t.Errorf("drawn order at %d, %d, %d; want the listed order", first, second, third)
	}
	if got := s.Model.Attention.Selected; got != "work-aa11" {
		t.Errorf("selected %q, want the first request", got)
	}
}

func TestAttentionPageSelectedRowShowsTheWholeMessageAndTheHeaderCountsTheIssues(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))
	wantText(t, "selected row", attentionCardText(t, s, "work-aa11"), "Please deploy today", "second line of the message")
	wantText(t, "page", wireTextOf(t, s), "Attention", "3", "for dana")

	one := attentionPageWith(t, attentionRequests(t)[:1])
	wantText(t, "page", wireTextOf(t, one), "Attention", "1", "for dana")
}

func TestAttentionPageMovesTheSelectionWithTheArrowKeys(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))
	s = feed(t, s, key("down"), key("down"), key("down")).State
	if got := s.Model.Attention.Selected; got != "work-cc33" {
		t.Fatalf("selected %q after moving down past the end, want the last request", got)
	}
	s = step(t, s, key("up")).State
	if got := s.Model.Attention.Selected; got != "other-bb22" {
		t.Errorf("selected %q after up", got)
	}
	if selected, total := s.Model.Position(); selected != 2 || total != 3 {
		t.Errorf("position %d of %d, want 2 of 3", selected, total)
	}
	wantText(t, "selected row", attentionCardText(t, s, "other-bb22"), "Is this right?")
}

func TestAttentionPageSaysWhenNoRequestWaits(t *testing.T) {
	s := attentionPageWith(t, nil)
	wantText(t, "empty Page", wireTextOf(t, s), "Nothing needs attention", "requests addressed to dana", "Attention", "0", "for dana")
}

func TestAttentionPageFailedReadShowsKatasErrorAndKeepsTheRows(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))
	out := step(t, s, key("ctrl+r"))
	load, ok := askedAttention(out.Cmds)
	if !ok {
		t.Fatal("ctrl+r asks for no read")
	}
	failed := step(t, out.State, model.AttentionLoaded{Request: load.Request, Err: errors.New("the daemon hiccuped")}).State
	text := wireTextOf(t, failed)
	wantText(t, "failed Page", text, "Cannot read the Issues: the daemon hiccuped.", "work#aa11", "other#bb22", "work#cc33", "for dana")

	again := step(t, failed, key("ctrl+r"))
	recovered := answerAttention(t, again, attentionRequests(t)[:1])
	if strings.Contains(wireTextOf(t, recovered), "Cannot read the Issues") {
		t.Error("the error line stays after a good read")
	}

	// With nothing read yet, the Page does not claim there is nothing for dana.
	opened := step(t, attentionPane(t), key("6"))
	read, ok := askedAttention(opened.Cmds)
	if !ok {
		t.Fatalf("no attention read asked for: %#v", opened.Cmds)
	}
	first := step(t, opened.State, model.AttentionLoaded{Request: read.Request, Err: errors.New("no daemon")}).State
	wantText(t, "first read failed", wireTextOf(t, first), "Cannot read the Issues: no daemon.")
	if strings.Contains(wireTextOf(t, first), "Nothing needs attention") {
		t.Error("a failed first read is drawn as an empty inbox")
	}
}

func TestAttentionPageRefusedAddressShowsTheReasonAndReadsNothing(t *testing.T) {
	for name, set := range map[string]func(*model.Model){
		"a blank actor":            func(m *model.Model) { m.Actor = "  " },
		"an inbox user with a tab": func(m *model.Model) { m.InboxUser = "da\tna" },
		"an inbox user over 128 B": func(m *model.Model) { m.InboxUser = strings.Repeat("a", 129) },
	} {
		s := attentionPane(t)
		set(&s.Model)
		out := step(t, s, key("6"))
		if _, asked := askedAttention(out.Cmds); asked {
			t.Errorf("%s: a read was asked for", name)
		}
		wantText(t, name, wireTextOf(t, out.State), "Cannot read your inbox:")
		if strings.Contains(wireTextOf(t, out.State), "Nothing needs attention") || strings.Contains(wireTextOf(t, out.State), "for dana") {
			t.Errorf("%s: the Page draws a header or an empty inbox", name)
		}
		if _, asked := askedAttention(step(t, out.State, key("ctrl+r")).Cmds); asked {
			t.Errorf("%s: ctrl+r asked for a read", name)
		}
	}
}

func TestAttentionPageKeepsTheSelectionByIssueAcrossReads(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))
	s = step(t, s, key("down")).State // other-bb22

	// A newer request arrives on top: the same Issue stays selected at its new row.
	newest := attentionRequest(t, 7, "work", "dd44", "Fresh", `{"from":"erin","message":"new"}`, 1)
	s = answerAttention(t, step(t, s, key("ctrl+r")), append([]model.AttentionRequest{newest}, attentionRequests(t)...))
	if got := s.Model.Attention.Selected; got != "other-bb22" {
		t.Fatalf("selected %q after a read with a new first row, want other-bb22", got)
	}
	if selected, _ := s.Model.Position(); selected != 3 {
		t.Errorf("selected row %d, want 3", selected)
	}

	// When the selected request is gone, the row now at its place is selected.
	s = answerAttention(t, step(t, s, key("ctrl+r")), []model.AttentionRequest{newest, attentionRequests(t)[0], attentionRequests(t)[2]})
	if got := s.Model.Attention.Selected; got != "work-cc33" {
		t.Errorf("selected %q after its request cleared, want the one now at its row", got)
	}
}

func TestEveryAttentionReadGoesThroughOneInFlightAndOneFollowUp(t *testing.T) {
	first := step(t, attentionPane(t), key("6"))
	if _, ok := askedAttention(first.Cmds); !ok {
		t.Fatal("entering the Page asked for no read")
	}
	out := first
	for name, press := range map[string]string{"ctrl+r": "ctrl+r", "leaving and entering the Page": "6"} {
		in := out.State
		if press == "6" {
			in = step(t, in, key("1")).State
		}
		if got := step(t, in, key(press)); len(got.Cmds) != 0 {
			t.Errorf("%s with a read out sent %#v, want it to wait", name, got.Cmds)
		}
	}
	// The answer to the read out shows, then one more read follows for what was asked meanwhile.
	queued := step(t, out.State, key("ctrl+r")).State
	fresh, _ := askedAttention(first.Cmds)
	answered := step(t, queued, model.AttentionLoaded{Request: fresh.Request, Requests: attentionRequests(t)})
	if len(answered.State.Model.Attention.Requests) != 3 {
		t.Fatalf("the read out was not applied: %d requests", len(answered.State.Model.Attention.Requests))
	}
	followUp, ok := askedAttention(answered.Cmds)
	if !ok || followUp.Request == fresh.Request {
		t.Fatalf("after the answer: %#v, want one follow-up read", answered.Cmds)
	}
	if again := step(t, answered.State, model.AttentionLoaded{Request: followUp.Request, Requests: attentionRequests(t)[:1]}); len(again.Cmds) != 0 {
		t.Errorf("the follow-up answer sent %#v", again.Cmds)
	}
}

// A read out when a clear lands may have been answered before it, so its answer would put the handled row back (and put it on the
// needs-you card again as a new event): the clear drops that answer and reads again at once.
func TestAClearAnsweredWhileAReadIsOutDropsThatReadAndReadsAgain(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))
	asked := step(t, s, key("ctrl+r"))
	read, _ := askedAttention(asked.Cmds)
	cleared := step(t, step(t, asked.State, key("c")).State, model.AttentionCleared{UID: "work-aa11"})
	fresh, ok := askedAttention(cleared.Cmds)
	if !ok || fresh.Request == read.Request {
		t.Fatalf("a clear answered with a read out sent %#v, want a fresh read", cleared.Cmds)
	}
	stale := step(t, cleared.State, model.AttentionLoaded{Request: read.Request, Requests: attentionRequests(t)})
	if slices.ContainsFunc(stale.State.Model.Attention.Requests, func(r model.AttentionRequest) bool { return r.IssueUID == "work-aa11" }) {
		t.Fatal("the answer to the read out before the clear put the handled row back")
	}
	if len(stale.Cmds) != 0 {
		t.Errorf("the dropped answer sent %#v, want nothing more", stale.Cmds)
	}
	answered := step(t, stale.State, model.AttentionLoaded{Request: fresh.Request, Requests: attentionRequests(t)[1:]})
	if len(answered.State.Model.Attention.Requests) != 2 || len(answered.Cmds) != 0 {
		t.Errorf("the fresh answer left %d requests and sent %#v", len(answered.State.Model.Attention.Requests), answered.Cmds)
	}
}

func TestEnterOnARequestOpensItsIssueOnTheIssuesPageWithTheDetailFocused(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))
	out := step(t, s, key("enter"))
	m := out.State.Model
	if m.Page != model.PageIssues || m.SelectedUID != "work-aa11" || m.Focus != model.ColumnDetail || m.DetailHidden() {
		t.Fatalf("page %v selected %q focus %v hidden %v; want the Issues Page on the request's Issue with its detail focused", m.Page, m.SelectedUID, m.Focus, m.DetailHidden())
	}
}

func TestEnterOnARequestOfAnotherProjectOpensItsIssueThere(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))
	s = step(t, s, key("down")).State
	out := step(t, s, key("enter"))
	m := out.State.Model
	if m.Page != model.PageIssues || m.SelectedUID != "other-bb22" || m.Focus != model.ColumnDetail {
		t.Fatalf("page %v selected %q focus %v; want the other Project's Issue with its detail focused", m.Page, m.SelectedUID, m.Focus)
	}
	if m.Collection != model.ProjectCollection("p2", "other") {
		t.Errorf("collection %+v, want the Project the request is in", m.Collection)
	}
	if len(out.Cmds) == 0 {
		t.Error("no read asked for the other Project's Issues")
	}
}

func TestEnterOnAnEmptyAttentionPageDoesNothing(t *testing.T) {
	s := attentionPageWith(t, nil)
	if m := step(t, s, key("enter")).State.Model; m.Page != model.PageAttention {
		t.Fatalf("enter left the Attention Page for page %v", m.Page)
	}
}

func TestSixReturnsToTheAttentionPageAsItWas(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))
	s = feed(t, s, key("down"), key("1")).State
	if s.Model.Page != model.PageIssues {
		t.Fatalf("page %v, want the Issues Page", s.Model.Page)
	}
	// Neither a change of Project Collection nor the Page's absence empties it.
	s.Model.Collection = model.ProjectCollection("p2", "other")
	back := step(t, s, key("6"))
	if got := back.State.Model.Attention; got.Selected != "other-bb22" || len(got.Requests) != 3 {
		t.Fatalf("state on return %+v, want the requests and the selection kept", got)
	}
	wantText(t, "returned Page", wireTextOf(t, back.State), "for dana", "other#bb22")
	if _, ok := askedAttention(back.Cmds); !ok {
		t.Error("returning to the Page reads no fresh requests")
	}
	done := answerAttention(t, back, attentionRequests(t))
	if done.Model.Attention.Selected != "other-bb22" {
		t.Errorf("selected %q after the read, want other-bb22", done.Model.Attention.Selected)
	}
}

func TestClickingARequestSelectsIt(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))
	out := step(t, s, click(view.AttentionListID+".work-cc33", view.AttentionClick("work-cc33")))
	if got := out.State.Model.Attention.Selected; got != "work-cc33" {
		t.Fatalf("selected %q after the click", got)
	}
}

func TestAttentionPageEscOpensTheMenuAndPAndIKeepWorking(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))
	if got := step(t, s, key("escape")).State.Model; !got.Picker.Open {
		t.Error("esc on the Attention Page left the Menu closed")
	}
	if got := step(t, s, key("shift+p")).State.Model; !got.Picker.Open || got.Picker.Level != model.MenuProjects {
		t.Errorf("P gave Menu open %v, Projects level %v", got.Picker.Open, got.Picker.Level == model.MenuProjects)
	}
	if got := step(t, s, key("shift+i")).State.Model; got.Collection != model.InboxCollection() || got.Page != model.PageIssues {
		t.Errorf("I gave Collection %+v on Page %v", got.Collection, got.Page)
	}
}

func TestAttentionPageHelpSheetListsItsKeys(t *testing.T) {
	var lines []string
	for _, group := range model.HelpSheet() {
		if group.Title == "Attention" {
			for _, line := range group.Lines {
				lines = append(lines, line.Text)
			}
		}
	}
	for _, want := range []string{"Go to the next request", "Go to the previous request", "Open the request's Issue", "Mark the Issue handled", "Read the requests again"} {
		if !slices.Contains(lines, want) {
			t.Errorf("the Attention help group lacks %q: %v", want, lines)
		}
	}
}

func askedClear(cmds []model.Cmd) []model.ClearAttention {
	var clears []model.ClearAttention
	for _, cmd := range cmds {
		if clear, ok := cmd.(model.ClearAttention); ok {
			clears = append(clears, clear)
		}
	}
	return clears
}

func TestCSendsOneGuardedMarkHandledAndKeysOnTheRowWaitUntilItIsAnswered(t *testing.T) {
	requests := attentionRequests(t)
	s := attentionPageWith(t, requests)
	out := step(t, s, key("c"))
	clears := askedClear(out.Cmds)
	want := model.ClearAttention{Workspace: "/repo", ProjectID: 7, UID: "work-aa11", Revision: 3, Actor: "dana",
		Plan: model.BoardMovePlan{Metadata: map[string]any{model.NotificationKey("dana"): nil}}}
	if len(clears) != 1 || !reflect.DeepEqual(clears[0], want) {
		t.Fatalf("cmds %#v, want exactly the guarded plan %+v", out.Cmds, want)
	}

	// A second c or an Enter on the row waits.
	again := step(t, out.State, key("c"))
	if len(askedClear(again.Cmds)) != 0 {
		t.Errorf("a second c sent another clear: %#v", again.Cmds)
	}
	waiting := step(t, again.State, key("enter"))
	if waiting.State.Model.Page != model.PageAttention {
		t.Errorf("enter on the row being cleared left the Page for %v", waiting.State.Model.Page)
	}

	other := step(t, out.State, key("down"))
	if clears := askedClear(step(t, other.State, key("c")).Cmds); len(clears) != 1 || clears[0].UID != "other-bb22" {
		t.Errorf("c on another row sent %#v", clears)
	}
}

func TestAMarkedHandledIssueLeavesTheListAndThePageReadsAgain(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))
	cleared := step(t, step(t, s, key("c")).State, model.AttentionCleared{UID: "work-aa11"})
	m := cleared.State.Model
	if len(m.Attention.Requests) != 2 || m.Attention.Selected != "other-bb22" {
		t.Fatalf("requests %d selected %q, want the row gone and the next one selected", len(m.Attention.Requests), m.Attention.Selected)
	}
	if strings.Contains(wireTextOf(t, cleared.State), "work#aa11") {
		t.Error("the cleared request is still drawn")
	}
	wantText(t, "header", wireTextOf(t, cleared.State), "Attention", "2", "for dana")
	if _, ok := askedAttention(cleared.Cmds); !ok {
		t.Error("no read asked for to confirm the clear")
	}
	// The row is free again if the same request comes back.
	back := answerAttention(t, cleared, attentionRequests(t))
	if len(askedClear(step(t, back, key("c")).Cmds)) != 1 {
		t.Error("c waits after the clear was answered")
	}
}

func TestAClearThatFindsTheRequestChangedSaysSoAndReadsAgain(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))
	out := step(t, step(t, s, key("c")).State, model.AttentionCleared{UID: "work-aa11", Changed: true})
	m := out.State.Model
	if m.Notice != model.AttentionChangedNotice {
		t.Fatalf("notice %q", m.Notice)
	}
	if len(m.Attention.Requests) != 3 {
		t.Errorf("%d requests, want the row kept until the read shows the new value", len(m.Attention.Requests))
	}
	wantText(t, "page", wireTextOf(t, out.State), model.AttentionChangedNotice)
	if _, ok := askedAttention(out.Cmds); !ok {
		t.Error("no reload asked for")
	}
	fresh := attentionRequest(t, 7, "work", "aa11", "Deploy the fix", `{"from":"bob","message":"The new ask"}`, 1)
	done := answerAttention(t, out, append([]model.AttentionRequest{fresh}, attentionRequests(t)[1:]...))
	wantText(t, "reloaded row", attentionCardText(t, done, "work-aa11"), "The new ask")
}

func TestAClearThatFailsShowsTheDaemonsErrorAndKeepsTheRow(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))
	out := step(t, step(t, s, key("c")).State, model.AttentionCleared{UID: "work-aa11", Err: errors.New("the daemon refused")})
	if out.State.Model.Notice != "Cannot mark it handled: the daemon refused." || len(out.State.Model.Attention.Requests) != 3 {
		t.Fatalf("notice %q, %d requests", out.State.Model.Notice, len(out.State.Model.Attention.Requests))
	}
	if len(askedClear(step(t, out.State, key("c")).Cmds)) != 1 {
		t.Error("c still waits after the failure was answered")
	}
}

func TestCOnAnEmptyAttentionPageSendsNothing(t *testing.T) {
	if len(askedClear(step(t, attentionPageWith(t, nil), key("c")).Cmds)) != 0 {
		t.Error("c sent a clear with no request")
	}
}

// attentionEvent is a stream event of kind on the Pane's current stream.
func attentionEvent(s driver.State, kind string) model.StreamEvent {
	return model.StreamEvent{Generation: s.Model.StreamGeneration, ID: nextEvent(), Type: kind}
}

// attentionEntryText is what the Page bar draws for the Attention entry.
func attentionEntryText(t *testing.T, s driver.State) string {
	t.Helper()
	return pageBarTexts(t, s)["attention"]
}

func countedReads(cmds []model.Cmd) int {
	n := 0
	for _, cmd := range cmds {
		if _, ok := cmd.(model.LoadAttention); ok {
			n++
		}
	}
	return n
}

func TestTheAttentionReadIsAskedWhenTheStreamOpensAndTheCountShowsOnAnyPage(t *testing.T) {
	s := attentionPane(t)
	if text := attentionEntryText(t, s); !strings.Contains(text, `"t":" Attention"`) || strings.Contains(text, `"text":`) {
		t.Fatalf("Page bar entry %s before any read, want plain Attention and no badge", text)
	}
	out := step(t, s, model.StreamOpened{Generation: s.Model.StreamGeneration})
	if countedReads(out.Cmds) != 1 {
		t.Fatalf("cmds %#v, want one Attention read when the stream opens", out.Cmds)
	}
	if out.State.Model.Page != model.PageIssues {
		t.Fatalf("page %v, want the Issues Page", out.State.Model.Page)
	}
	done := answerAttention(t, out, attentionRequests(t))
	if text := attentionEntryText(t, done); !strings.Contains(text, `"t":" Attention"`) || !strings.Contains(text, `"text":"3"`) {
		t.Errorf("Page bar entry %s, want Attention with a 3 badge from the Issues Page", text)
	}
	if text := attentionEntryText(t, done); strings.Contains(text, "request") {
		t.Errorf("Page bar entry %s", text)
	}

	// Another stream's opening is not this Pane's.
	if _, asked := askedAttention(step(t, s, model.StreamOpened{Generation: s.Model.StreamGeneration + 5}).Cmds); asked {
		t.Error("an old stream's opening asked for a read")
	}
}

func TestThePageBarEntryIsPlainAtZeroAndFollowsEachGoodRead(t *testing.T) {
	s := answerAttention(t, step(t, attentionPane(t), model.StreamOpened{Generation: attentionPane(t).Model.StreamGeneration}), attentionRequests(t))
	out := step(t, s, attentionEvent(s, "issue.metadata_updated"))
	s = answerAttention(t, out, attentionRequests(t)[:1])
	if text := attentionEntryText(t, s); !strings.Contains(text, `"t":" Attention"`) || !strings.Contains(text, `"text":"1"`) {
		t.Fatalf("Page bar entry %s, want Attention with a 1 badge", text)
	}
	s = step(t, s, model.AttentionTick{Seq: 1}).State // the pause after the hidden count read has ended
	s = answerAttention(t, step(t, s, attentionEvent(s, "issue.updated")), nil)
	if text := attentionEntryText(t, s); !strings.Contains(text, `"t":" Attention"`) || strings.Contains(text, `"text":`) {
		t.Fatalf("Page bar entry %s, want plain Attention and no badge at zero", text)
	}
}

func TestAFailedReadKeepsThePageBarCount(t *testing.T) {
	s := answerAttention(t, step(t, attentionPane(t), model.StreamOpened{Generation: attentionPane(t).Model.StreamGeneration}), attentionRequests(t))
	out := step(t, s, attentionEvent(s, "project.updated"))
	load, ok := askedAttention(out.Cmds)
	if !ok {
		t.Fatal("a project event asked for no read")
	}
	failed := step(t, out.State, model.AttentionLoaded{Request: load.Request, Err: errors.New("the daemon hiccuped")}).State
	if text := attentionEntryText(t, failed); !strings.Contains(text, `"text":"3"`) {
		t.Errorf("Page bar entry %s after a failed read, want the 3 badge", text)
	}
}

func TestABurstOfEventsCostsOneReadInFlightAndOneAfterIt(t *testing.T) {
	s := attentionPane(t)
	first := step(t, s, attentionEvent(s, "issue.created"))
	if countedReads(first.Cmds) != 1 {
		t.Fatalf("the first event asked for %d reads, want 1", countedReads(first.Cmds))
	}
	load, _ := askedAttention(first.Cmds)

	state := first.State
	for _, kind := range []string{"issue.updated", "issue.commented", "project.updated", "sync.reset_required"} {
		out := step(t, state, attentionEvent(state, kind))
		if countedReads(out.Cmds) != 0 {
			t.Fatalf("%s asked for another read while one is out: %#v", kind, out.Cmds)
		}
		state = out.State
		if kind == "sync.reset_required" {
			state.Model.StreamGeneration = s.Model.StreamGeneration // the reset ends the stream; the test goes on with the same one
		}
	}

	// While the Page is hidden the count reads at most once per pause: the events meanwhile cost one trailing read after it.
	answered := step(t, state, model.AttentionLoaded{Request: load.Request, Requests: attentionRequests(t)})
	if countedReads(answered.Cmds) != 0 {
		t.Fatalf("answer asked for %d reads, want none before the pause ends", countedReads(answered.Cmds))
	}
	tick := step(t, answered.State, model.AttentionTick{Seq: 1})
	followUp, ok := askedAttention(tick.Cmds)
	if !ok || followUp.Request == load.Request || countedReads(tick.Cmds) != 1 {
		t.Fatalf("the pause's end asked %#v, want one trailing read", tick.Cmds)
	}
	if again := step(t, tick.State, model.AttentionTick{Seq: 1}); countedReads(again.Cmds) != 0 {
		t.Errorf("a repeated tick asked for %#v", again.Cmds)
	}
	last := step(t, tick.State, model.AttentionLoaded{Request: followUp.Request, Requests: attentionRequests(t)[:2]})
	if countedReads(last.Cmds) != 0 {
		t.Fatalf("the trailing read's answer asked for more: %#v", last.Cmds)
	}
	if len(last.State.Model.Attention.Requests) != 2 {
		t.Errorf("requests %d, want the trailing read's two", len(last.State.Model.Attention.Requests))
	}
}

func TestEventsOnTheShownAttentionPageReadEveryTime(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t))
	for i := range 3 {
		out := step(t, s, attentionEvent(s, "issue.updated"))
		load, ok := askedAttention(out.Cmds)
		if !ok {
			t.Fatalf("event %d on the shown Page asked for no read", i)
		}
		s = step(t, out.State, model.AttentionLoaded{Request: load.Request, Requests: attentionRequests(t)}).State
	}
}

func TestEventsThatCannotTouchARequestAskForNoRead(t *testing.T) {
	s := attentionPane(t)
	if out := step(t, s, attentionEvent(s, "cron.run.observed")); countedReads(out.Cmds) != 0 {
		t.Errorf("a run event asked for a read: %#v", out.Cmds)
	}
}

func TestAnIssueEventAsksForAReadWhileAnotherPageIsShown(t *testing.T) {
	s := step(t, attentionPane(t), key("3")).State // the Runs Page
	if out := step(t, s, attentionEvent(s, "issue.closed")); countedReads(out.Cmds) != 1 {
		t.Errorf("an event on the Runs Page asked for %d Attention reads, want 1", countedReads(out.Cmds))
	}
}

func TestThePageBarWithACountStillFitsTheWidthRules(t *testing.T) {
	long := model.Project{ID: 7, UID: "p", Name: "a-rather-long-project-name-for-the-top-bar"}
	for _, tt := range []struct {
		cols    int
		compact bool
		ownLine bool
	}{
		{200, false, false},
		{100, true, false},
		{80, true, true},
	} {
		s := loadedWith(t, tt.cols, long, model.Snapshot{Issues: []model.Issue{alpha}})
		s.Model.Attention.Requests = attentionRequests(t)
		texts := pageBarTexts(t, s)
		if got := strings.Contains(texts["attention"], `"t":" Attention"`); got == tt.compact {
			t.Errorf("%d columns: Attention entry %s, compact %v", tt.cols, texts["attention"], tt.compact)
		}
		if !strings.Contains(texts["attention"], `"text":"3"`) {
			t.Errorf("%d columns: Attention entry %s lost its count badge", tt.cols, texts["attention"])
		}
		_, own := drawnIDs(t, view.Render(s.Model, now))["main.pagebar"]
		if own != tt.ownLine {
			t.Errorf("%d columns: Page bar on its own line = %v, want %v", tt.cols, own, tt.ownLine)
		}
	}
}

const namedComment = "01JABCDEFGHJKMNPQRSTVWXYZ0"

// commentsOf are the comments of an Issue as its detail reads them.
func commentsOf(uids ...string) []model.Comment {
	comments := make([]model.Comment, len(uids))
	for i, uid := range uids {
		comments[i] = model.Comment{UID: uid, Author: "bob", CreatedAt: now.Add(time.Duration(i) * time.Minute), Body: "comment " + uid}
	}
	return comments
}

// detailRowKey is the key of the row under the Issue detail's cursor.
func detailRowKey(m model.Model) string {
	rows := m.DetailRows()
	if i := m.DetailIndex(); i >= 0 && i < len(rows) {
		return rows[i].Key
	}
	return ""
}

func attentionRequestsNaming(t *testing.T, project string, id int64, short, re string) []model.AttentionRequest {
	return []model.AttentionRequest{attentionRequest(t, id, project, short, "Needs an answer", `{"from":"pip","message":"Which one?","re":"`+re+`"}`, 1)}
}

func TestEnterOnARequestNamingACommentOpensTheCommentsTabOnThatComment(t *testing.T) {
	s := attentionPageWith(t, attentionRequestsNaming(t, "work", 7, "aa11", namedComment))
	out := step(t, s, key("enter"))
	s = step(t, out.State, model.DetailLoaded{UID: "work-aa11", Selected: &model.IssueDetailData{Issue: &model.Issue{UID: "work-aa11"}, Comments: commentsOf("x1", namedComment, "x3")}}).State
	m := s.Model
	if m.Page != model.PageIssues || m.SelectedUID != "work-aa11" || m.Focus != model.ColumnDetail {
		t.Fatalf("page %v selected %q focus %v", m.Page, m.SelectedUID, m.Focus)
	}
	if m.ActiveTab() != model.TabComments || detailRowKey(m) != namedComment {
		t.Fatalf("tab %v row %q, want the Comments tab on %s", m.ActiveTab(), detailRowKey(m), namedComment)
	}
	if draft, ok := step(t, s, key("shift+r")).State.Model.ActiveDraft(); !ok || draft.ReplyTo != namedComment {
		t.Errorf("R starts a draft replying to %q (open %v), want %q", draft.ReplyTo, ok, namedComment)
	}
	back := step(t, s, key("6")).State.Model
	if back.Page != model.PageAttention || back.Attention.Selected != "work-aa11" || len(back.Attention.Requests) != 1 {
		t.Errorf("6 gave page %v with %+v", back.Page, back.Attention)
	}
}

func TestEnterOnARequestInTheIssueAlreadyShownLandsOnItsComment(t *testing.T) {
	s := attentionPane(t)
	s = step(t, s, model.DetailLoaded{UID: "work-aa11", Selected: &model.IssueDetailData{Issue: &model.Issue{UID: "work-aa11"}, Comments: commentsOf("x1", namedComment, "x3")}}).State
	s = answerAttention(t, step(t, s, key("6")), attentionRequestsNaming(t, "work", 7, "aa11", namedComment))
	m := step(t, s, key("enter")).State.Model
	if m.ActiveTab() != model.TabComments || detailRowKey(m) != namedComment || m.Focus != model.ColumnDetail {
		t.Fatalf("tab %v row %q focus %v, want the named comment on the Comments tab", m.ActiveTab(), detailRowKey(m), m.Focus)
	}
}

func TestEnterOnARequestInAnotherProjectLandsOnItsNamedComment(t *testing.T) {
	s := attentionPageWith(t, attentionRequestsNaming(t, "other", 8, "bb22", namedComment))
	out := step(t, s, key("enter"))
	s = step(t, out.State, model.DetailLoaded{UID: "other-bb22", Selected: &model.IssueDetailData{Issue: &model.Issue{UID: "other-bb22"}, Comments: commentsOf("y1", "y2", namedComment)}}).State
	m := s.Model
	if m.SelectedUID != "other-bb22" || m.Collection != model.ProjectCollection("p2", "other") {
		t.Fatalf("selected %q in %+v", m.SelectedUID, m.Collection)
	}
	if m.ActiveTab() != model.TabComments || detailRowKey(m) != namedComment {
		t.Fatalf("tab %v row %q, want the named comment", m.ActiveTab(), detailRowKey(m))
	}
}

func TestEnterOnARequestNamingAMissingCommentLandsOnTheFirstComment(t *testing.T) {
	s := attentionPageWith(t, attentionRequestsNaming(t, "work", 7, "aa11", namedComment))
	s = step(t, step(t, s, key("enter")).State, model.DetailLoaded{UID: "work-aa11", Selected: &model.IssueDetailData{Issue: &model.Issue{UID: "work-aa11"}, Comments: commentsOf("x1", "x2")}}).State
	if m := s.Model; m.ActiveTab() != model.TabComments || detailRowKey(m) != "x1" {
		t.Fatalf("tab %v row %q, want the first comment", m.ActiveTab(), detailRowKey(m))
	}
}

func TestEnterOnARequestWithNoCommentKeepsTheTabTheDetailWasOn(t *testing.T) {
	s := attentionPageWith(t, attentionRequests(t)[:1])
	before := s.Model.ActiveTab()
	if m := step(t, s, key("enter")).State.Model; m.ActiveTab() != before {
		t.Errorf("a request without a comment moved the detail from the %v tab to %v", before, m.ActiveTab())
	}
}

func TestEnterInTheIssueAlreadyShownReadsItAgainWhenTheNamedCommentIsNotCached(t *testing.T) {
	s := attentionPane(t)
	s = step(t, s, model.DetailLoaded{UID: "work-aa11", Selected: &model.IssueDetailData{Issue: &model.Issue{UID: "work-aa11"}, Comments: commentsOf("x1", "x3")}}).State
	s = answerAttention(t, step(t, s, key("6")), attentionRequestsNaming(t, "work", 7, "aa11", namedComment))
	out := step(t, s, key("enter"))
	if !slices.ContainsFunc(out.Cmds, func(c model.Cmd) bool { load, ok := c.(model.LoadDetail); return ok && load.UID == "work-aa11" }) {
		t.Fatalf("enter sent %#v, want the Issue's detail read again", out.Cmds)
	}
	m := step(t, out.State, model.DetailLoaded{UID: "work-aa11", Selected: &model.IssueDetailData{Issue: &model.Issue{UID: "work-aa11"}, Comments: commentsOf("x1", "x3", namedComment)}}).State.Model
	if m.ActiveTab() != model.TabComments || detailRowKey(m) != namedComment {
		t.Fatalf("tab %v row %q, want the comment that arrived with the fresh read", m.ActiveTab(), detailRowKey(m))
	}
}

func TestAttentionPageDropsTheAnswerOfAReadOutWhenTheDaemonChanged(t *testing.T) {
	out := step(t, attentionPane(t), key("6"))
	old, ok := askedAttention(out.Cmds)
	if !ok {
		t.Fatalf("entering the Page asked for %#v, want a read", out.Cmds)
	}
	switched := switchedAnswer(t, out.State).State
	late := step(t, switched, model.AttentionLoaded{Request: old.Request, Requests: attentionRequests(t)})
	if a := late.State.Model.Attention; len(a.Requests) != 0 || a.Loaded {
		t.Errorf("the old daemon's answer was applied: %d requests, loaded %v", len(a.Requests), a.Loaded)
	}
	if _, ok := askedAttention(late.Cmds); ok {
		t.Errorf("a dropped answer asked for a read: %#v", late.Cmds)
	}
}

// attentionAfter is the Attention Page, read and answered, after the Pane took in msg.
func attentionAfter(t *testing.T, msg model.Msg) driver.State {
	t.Helper()
	s := feed(t, attentionPane(t), msg).State
	return answerAttention(t, step(t, s, key("6")), attentionRequests(t))
}

func TestUOnTheAttentionPageRestoresTheDeletedIssueAndReadsTheRequestsAgain(t *testing.T) {
	s := attentionAfter(t, deleted("a"))
	if !strings.Contains(footerText(t, s), "undo") {
		t.Errorf("the footer lacks u after a delete: %q", footerText(t, s))
	}
	offered := false
	for _, group := range model.HelpSheetOn(model.PageAttention, s.Model) {
		for _, line := range group.Lines {
			if line.Text == "Undo the delete" && slices.Contains(line.Keys, "u") {
				offered = true
			}
		}
	}
	if !offered {
		t.Error("the Attention help sheet lacks the undo line with key u after a delete")
	}
	out := pressU(t, s)
	cmd := undoCmd(t, out)
	if cmd.Entry.Kind != model.UndoDelete || cmd.Entry.UID != "a" || len(out.Cmds) != 1 {
		t.Fatalf("u sent %#v, want one restore of a", out.Cmds)
	}
	back := step(t, out.State, model.ChangeUndone{EntryID: cmd.Entry.ID, Result: model.UndoChanged, Ref: "a"})
	if got := back.State.Model.Notice; got != "Undid the delete on #a." {
		t.Errorf("notice %q", got)
	}
	if _, asked := askedAttention(back.Cmds); !asked {
		t.Errorf("the Attention Page did not read its requests again: %#v", back.Cmds)
	}
	if got := pressU(t, back.State); len(got.Cmds) != 0 || got.State.Model.Notice != "" {
		t.Errorf("a second u sent %#v with notice %q", got.Cmds, got.State.Model.Notice)
	}
}

func TestUOnTheAttentionPageAfterAnAlreadyRestoredDeleteSaysSo(t *testing.T) {
	out := pressU(t, attentionAfter(t, deleted("a")))
	cmd := undoCmd(t, out)
	back := step(t, out.State, model.ChangeUndone{EntryID: cmd.Entry.ID, Result: model.UndoAlready, Ref: "a"})
	if got := back.State.Model.Notice; got != "#a is already restored." {
		t.Fatalf("notice %q", got)
	}
}

func TestUOnTheAttentionPageIsNotOfferedAndDoesNothingUnlessTheNewestChangeIsADelete(t *testing.T) {
	for name, s := range map[string]driver.State{
		"empty history": attentionPageWith(t, attentionRequests(t)),
		"a close":       attentionAfter(t, done(1)),
	} {
		if strings.Contains(footerText(t, s), "undo") {
			t.Errorf("%s: the footer offers u: %q", name, footerText(t, s))
		}
		for _, group := range model.HelpSheetOn(model.PageAttention, s.Model) {
			for _, line := range group.Lines {
				if group.Title == "Attention" && strings.Contains(line.Text, "undo") {
					t.Errorf("%s: the help sheet offers %q", name, line.Text)
				}
			}
		}
		out := pressU(t, s)
		if len(out.Cmds) != 0 || out.State.Model.Notice != "" {
			t.Errorf("%s: u sent %#v with notice %q", name, out.Cmds, out.State.Model.Notice)
		}
	}
}

func TestTheAttentionPageReadsAgainWhenTheRestoreLandsUnderAnOpenCard(t *testing.T) {
	s := feed(t, messagePane(t, agentRaised(t), nil, ompAgent), deleted("a")).State
	out := pressU(t, s)
	cmd := undoCmd(t, out)
	carded := step(t, out.State, key("m"))
	if carded.State.Model.TopCard() == model.NoCard {
		t.Fatal("the Message card did not open")
	}
	back := step(t, carded.State, model.ChangeUndone{EntryID: cmd.Entry.ID, Result: model.UndoChanged, Ref: "a"})
	if _, asked := askedAttention(back.Cmds); !asked {
		t.Errorf("the Attention Page did not read again under the open card: %#v", back.Cmds)
	}
}

func TestAttentionPageGroupsTheIssuesUnderKatasHeadings(t *testing.T) {
	stuckFirst := attentionStuck("work", "ss11", "Fix the build", "CI is red", 30)
	s := attentionPageWith(t, append([]model.AttentionRequest{stuckFirst}, attentionRequests(t)[:2]...))
	text := wireTextOf(t, s)
	stuckHead, requestHead := strings.Index(text, "Stuck"), strings.Index(text, "Requests")
	if stuckHead < 0 || requestHead < stuckHead {
		t.Errorf("the Stuck heading is at %d and the Requests heading at %d; want Stuck first", stuckHead, requestHead)
	}
	wantText(t, "stuck card", attentionCardText(t, s, "work-ss11"), "work#ss11", "Fix the build", "Stuck: CI is red")
	if strings.Contains(attentionCardText(t, s, "work-ss11"), "dana") {
		t.Error("a stuck Issue shows a sender")
	}
}

func TestCOnAStuckIssueClearsItsSignalWithoutClaimingOrReleasing(t *testing.T) {
	s := attentionPageWith(t, []model.AttentionRequest{attentionStuck("work", "ss11", "Fix the build", "CI is red", 30)})
	clears := askedClear(step(t, s, key("c")).Cmds)
	want := model.BoardMovePlan{Metadata: map[string]any{"work.attention": nil, "work.attention_msg": nil}}
	if len(clears) != 1 || !reflect.DeepEqual(clears[0].Plan, want) || clears[0].Revision != 4 {
		t.Fatalf("clears %#v, want the plan %#v at revision 4", clears, want)
	}
}

func TestASteadyEventStreamWhileAReadIsOutReadsHiddenAtMostOncePerPause(t *testing.T) {
	s := attentionPane(t)
	first := step(t, s, attentionEvent(s, "issue.created"))
	load, _ := askedAttention(first.Cmds)
	state, reads := first.State, countedReads(first.Cmds)
	for i := range 5 { // events keep coming; the read is answered between some of them
		out := step(t, state, attentionEvent(state, "issue.updated"))
		reads += countedReads(out.Cmds)
		state = out.State
		if i == 2 {
			answered := step(t, state, model.AttentionLoaded{Request: load.Request, Requests: attentionRequests(t)})
			reads += countedReads(answered.Cmds)
			state = answered.State
		}
	}
	if reads != 1 {
		t.Fatalf("%d reads before the pause ended, want 1", reads)
	}
	if tick := step(t, state, model.AttentionTick{Seq: 1}); countedReads(tick.Cmds) != 1 {
		t.Errorf("the pause's end asked %#v, want the one trailing read", tick.Cmds)
	}
}
