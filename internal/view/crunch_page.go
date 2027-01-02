package view

import (
	"strconv"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/stencil-hq/tern/sdk/go/tern"
	"github.com/stencil-hq/tern/sdk/go/tern/ui"
)

// CrunchPageListID is the list of the Crunch Page: the waiting questions and the state of the run.
const CrunchPageListID = "main.columns.list.crunch"

// CrunchPlaceClick goes to a run of another Project, or to an earlier run's Issue.
func CrunchPlaceClick(uid string) string { return click(crunchPlaceAct, uid) }

// CrunchQuestionClick selects a question's card; CrunchOptionClick answers it with its choice number option.
func CrunchQuestionClick(id string) string { return click(crunchQuestionAct, id) }

func CrunchOptionClick(id string, option int) string {
	return click(crunchOptionAct, strconv.Itoa(option)+"/"+id)
}

func decodeCrunchOption(value string) model.Msg {
	number, id, ok := strings.Cut(value, "/")
	option, err := strconv.Atoi(number)
	if !ok || err != nil {
		return nil
	}
	return model.CrunchOptionMsg{ID: id, Option: option}
}

// crunchBlock is text of several lines with no control characters but its line breaks.
func crunchBlock(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i := range lines {
		lines[i] = model.PlainText(strings.TrimRight(lines[i], "\r"))
	}
	return strings.Join(lines, "\n")
}

func crunchPage(m model.Model) tern.Element {
	run, ok := m.CrunchPageRun()
	if !ok {
		return crunchIdlePage(m)
	}
	questions := m.CrunchQuestions()
	count := ""
	if len(questions) > 0 {
		count = model.Count(len(questions), "question", "")
	}
	tone := ui.ToneNeutral
	if run.State != model.CrunchRunning {
		tone = ui.ToneWarning
	}
	children := ui.Nodes(crunchPageHead(m, count), toneText("state", tone, model.CrunchStateText(run)))
	for i, line := range model.CrunchNeeds(run) {
		children = append(children, toneText("needs"+strconv.Itoa(i), ui.ToneWarning, line))
	}
	if reason := m.CrunchPageRefusal(model.CrunchOwnWords); reason != "" && reason != model.CrunchNoQuestionReason && reason != model.CrunchSendingReason {
		children = append(children, toneText("off", ui.ToneMuted, reason))
	}
	var items []tern.Element
	selected, _ := m.SelectedCrunchQuestion()
	if len(questions) == 0 {
		items = append(items, toneText("none", ui.ToneMuted, model.CrunchNoQuestionReason))
	}
	for _, q := range questions {
		items = append(items, crunchQuestionCard(m, q, q.ID == selected.ID))
	}
	for i, row := range m.CrunchStateRows() {
		key := "row" + strconv.Itoa(i)
		if row.Heading {
			items = append(items, ui.Text{Common: ui.Common{Key: key}, Spans: []ui.Span{{T: row.Title, S: "strong"}}})
			continue
		}
		spans := []ui.Span{monoSpan(row.Ref, "")}
		if row.Title != "" {
			spans = append(spans, ui.Span{T: " " + row.Title})
		}
		item := ui.Item{Common: ui.Common{Key: key}, Label: ui.Spans(spans...)}
		if row.Detail != "" {
			item.Detail = ui.T(row.Detail)
		}
		items = append(items, item)
	}
	items = append(items, crunchOtherRuns(m)...)
	list := ui.List{CommonWithoutMax: scrollerCommon("crunch"), Max: fillMax, Children: items}
	if selected.ID != "" {
		list.Selected = itemID(CrunchPageListID, selected.ID)
	}
	return listPanel(m, 1, append(children, list))
}

// crunchPageHead is the Page's title with the button that starts another run.
func crunchPageHead(m model.Model, count string) tern.Element {
	return ui.Row{Common: ui.Common{Key: "head"}, Gap: ui.GapMD, Align: ui.AlignCenter, Wrap: true, Children: append(
		ui.Nodes(pageHead("heading", model.CrunchPageTitle, count)), emptyButton(m, "new-run", model.CrunchNewRun, "New run…", false)...)}
}

// crunchIdlePage is the Page of a Project with no run: the runs of other Projects and the Project's earlier ones.
func crunchIdlePage(m model.Model) tern.Element {
	project := model.PlainText(m.CrunchPageProject())
	state := "No Crunch run is on in " + project + "."
	switch {
	case m.IssueScoped:
		state = "This connection reaches one Issue only, so a Project's runs cannot be read."
	case project == "":
		state = "No Project is shown."
		if len(m.CrunchOtherRuns()) == 0 {
			state += " No Crunch run is on in any."
		}
	}
	children := ui.Nodes(crunchPageHead(m, ""), toneText("state", ui.ToneMuted, state))
	selected := m.SelectedCrunchPlace()
	items := crunchOtherRuns(m)
	earlier, read, err := m.CrunchEarlierRuns()
	if project != "" {
		items = append(items, ui.Text{Common: ui.Common{Key: "earlier"}, Spans: []ui.Span{{T: "Earlier runs", S: "strong"}}})
	}
	switch {
	case project == "":
	case err != nil:
		items = append(items, toneText("earlier-state", ui.ToneMuted, "They could not be read: "+model.Reason(err)))
	case !read:
		items = append(items, toneText("earlier-state", ui.TonePending, model.Progress("Reading", "earlier runs")))
	case len(earlier) == 0:
		items = append(items, toneText("earlier-state", ui.ToneMuted, "None yet. A run works through the Project's ready Issues with a lead agent."))
	}
	for _, e := range earlier {
		label := []ui.Span{monoSpan(model.PlainText(m.RefOf(e.Ref)), ""), {T: " " + model.RelativeTime(e.Ended, m.Now)}}
		if e.Flags.Label != "" {
			label = append(label, ui.Span{T: ", label " + model.PlainText(e.Flags.Label)})
		}
		items = append(items, crunchPlace(e.UID, label, e.Outcome()))
	}
	list := ui.List{CommonWithoutMax: scrollerCommon("crunch"), Max: fillMax, Children: items}
	if selected != "" {
		list.Selected = itemID(CrunchPageListID, selected)
	}
	return listPanel(m, 1, append(children, list))
}

// crunchOtherRuns are the rows of the runs in other Projects, none without one.
func crunchOtherRuns(m model.Model) []tern.Element {
	runs := m.CrunchOtherRuns()
	if len(runs) == 0 {
		return nil
	}
	items := ui.Nodes(ui.Text{Common: ui.Common{Key: "others"}, Spans: []ui.Span{{T: "Runs in other Projects", S: "strong"}}})
	for _, run := range runs {
		waiting := 0
		for _, q := range run.Questions {
			if q.State == model.CrunchWaiting {
				waiting++
			}
		}
		detail := model.CrunchStateText(run)
		if waiting > 0 {
			detail += " " + model.Count(waiting, "question", "") + " for you."
		}
		items = append(items, crunchPlace(run.IssueUID, []ui.Span{{T: model.PlainText(run.Project)}}, detail))
	}
	return items
}

func crunchPlace(uid string, label []ui.Span, detail string) tern.Element {
	return ui.Item{Common: ui.Common{Key: uid, Actions: &ui.Actions{Click: CrunchPlaceClick(uid)}}, Label: ui.Spans(label...), Detail: ui.T(model.PlainText(detail))}
}

// crunchQuestionCard is one waiting question. The selected one shows all of it and its actions, the others its first line.
func crunchQuestionCard(m model.Model, q model.CrunchPageQuestion, selected bool) tern.Element {
	head := ui.Nodes(ui.Text{Common: ui.Common{Key: "issue"}, Spans: []ui.Span{refSpan(model.PlainText(m.RefOf(q.IssueRef)), true)}, Wrap: ui.WrapNone})
	id := q.ID
	if q.Replaces != "" {
		id += " replaces " + model.PlainText(q.Replaces)
	}
	head = append(head, ui.Text{Common: ui.Common{Key: "id", Tone: ui.ToneMuted}, Text: model.PlainText(id), Wrap: ui.WrapNone})
	if q.PutOff {
		head = append(head, ui.Badge{Common: ui.Common{Key: "put-off", Tone: ui.ToneWarning}, Text: "put off"})
	}
	body := ui.Nodes(ui.Row{Common: ui.Common{Key: "head"}, Gap: ui.GapMD, Wrap: true, Children: head})
	if selected {
		body = append(body, ui.Text{Common: ui.Common{Key: "text"}, Text: crunchBlock(q.Text)})
	} else {
		body = append(body, ui.Text{Common: ui.Common{Key: "text"}, Spans: []ui.Span{{T: model.PlainText(model.FirstLine(q.Text))}}, Wrap: ui.WrapNone})
	}
	holds := make([]string, len(q.Holds))
	for i, ref := range q.Holds {
		holds[i] = model.PlainText(m.RefOf(ref))
	}
	body = append(body, toneText("holds", ui.ToneMuted, "Holds up: "+strings.Join(holds, ", ")))
	if selected {
		if q.Findings != "" {
			body = append(body, toneText("findings", ui.ToneMuted, crunchBlock(q.Findings)))
		}
		highlighted := m.CrunchChoice(q)
		var choices []tern.Element
		for i, choice := range q.Choices() {
			words := model.PlainText(choice)
			if choice == q.Recommendation {
				words += " (recommended)"
			}
			button := ui.Button{Common: ui.Common{Key: "choice" + strconv.Itoa(i), Actions: &ui.Actions{Click: CrunchOptionClick(q.ID, i)}}, Text: words}
			if i == highlighted {
				button.Variant = ui.ButtonPrimary
			}
			choices = append(choices, unavailable(button, m.CrunchPageRefusal(model.CrunchOwnWords)))
		}
		if len(choices) > 0 {
			body = append(body, ui.Row{Common: ui.Common{Key: "choices"}, Gap: ui.GapSM, Wrap: true, Children: choices})
		}
		button := func(key string, action model.Action, words string) tern.Element {
			return unavailable(cardButton(key, model.ModeCrunchPage, action, words, false), m.CrunchPageRefusal(action))
		}
		body = append(body, ui.Row{Common: ui.Common{Key: "actions"}, Gap: ui.GapSM, Wrap: true, Children: []tern.Element{
			button("own", model.CrunchOwnWords, "Own words"),
			button("put-off", model.CrunchPutOffQuestion, "Put off"),
			button("take-all", model.CrunchTakeAll, "Take all recommendations"),
		}})
	}
	return ui.Card{Common: ui.Common{Key: q.ID, Actions: &ui.Actions{Click: CrunchQuestionClick(q.ID)}}, Selected: selected, Children: body}
}

// crunchAnswerLayer is the card that takes an answer in the person's own words.
func crunchAnswerLayer(m model.Model) tern.Element {
	own := m.CrunchPage.Own
	if !own.Open {
		return nil
	}
	input := ui.Input{Common: ui.Common{Key: inputLeaf, Tone: ui.ToneAccent, Aria: "Your answer"}, Field: ui.Field{Text: own.Text, Cursor: caretAt(own.Caret, "", own.Text), Mode: "insert"}}
	var children []tern.Element
	for _, q := range m.CrunchQuestions() {
		if q.ID == own.ID {
			children = append(children, ui.Text{Common: ui.Common{Key: "question"}, Text: crunchBlock(q.Text)})
		}
	}
	children = append(children, labelledInput(inputLeaf, "Your answer", "", true, input)...)
	if own.Err != nil {
		children = append(children, toneText("error", ui.ToneError, own.Err.Error()))
	}
	busy := ""
	if m.CrunchPage.Sending {
		busy = model.CrunchSendingReason
	}
	children = append(children, formFoot(
		unavailable(cardButton("send", model.ModeCrunchAnswer, model.CrunchOwnSend, "Send", true), busy),
		unavailable(exitButton("cancel", model.ModeCrunchAnswer, model.CrunchOwnCancel, "Cancel"), busy)))
	return ui.Nodes(popup(ui.Overlay{Common: ui.Common{Key: layerKey(model.CardCrunchAnswer)}, Head: ui.T("Answer " + own.ID), Modal: true, Size: ui.SizeMD}, children))
}
