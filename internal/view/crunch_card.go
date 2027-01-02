package view

import (
	"strconv"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
	"github.com/stencil-hq/tern/sdk/go/tern"
	"github.com/stencil-hq/tern/sdk/go/tern/ui"
)

// CrunchListID is the list of the Crunch card: a run's Issues, or what a previewed run would do.
var CrunchListID = LayerID(model.CardCrunch) + ".list"

var crunchFieldWords = map[model.Field]struct{ label, hint string }{
	model.CrunchCardProject:  {"Project", ""},
	model.CrunchCardLabel:    {"Label", "Only Issues with this label, and what blocks them. Empty takes any."},
	model.CrunchCardPriority: {"Lowest priority", ""},
	model.CrunchCardAll:      {"Every priority", ""},
	model.CrunchCardLimit:    {"Limit", "The most Issues to start. Empty is no cap."},
	model.CrunchCardParallel: {"Parallel", "The most Issues worked at once. Empty is no cap."},
	model.CrunchCardVerify:   {"Verify", "A second agent confirms each Issue's work before it closes."},
	model.CrunchCardPR:       {"Pull requests", "Pushes each finished branch and opens a pull request for you to merge."},
	model.CrunchCardMerge:    {"Merge", "Also merges each pull request once its checks and reviews allow. Includes pull requests."},
	model.CrunchCardFull:     {"Full agents", "Each Issue's agent works in a terminal of its own. They use more memory."},
}

func crunchLayer(m model.Model) tern.Element {
	if !m.Crunch.Open {
		return nil
	}
	switch m.CrunchCardMode() {
	case model.ModeCrunchStop:
		return crunchStopQuestion(m)
	case model.ModeCrunchRun:
		run, _ := m.CrunchRunShown()
		return crunchRunCard(m, run)
	}
	return crunchForm(m)
}

// crunchLabelsShown is how many labels the line under the Label field names at most.
const crunchLabelsShown = 6

// crunchLabels is the line under the Label field: the Project's labels that start with what is typed, the picked one strong while the
// field has the focus. It is always drawn and always one line, so the fields below keep their place when the labels arrive.
func crunchLabels(m model.Model) tern.Element {
	form := m.Crunch
	// A text held to one line gives up its height to a card taller than the Pane, hence the minimum.
	line := func(tone ui.Tone, spans ...ui.Span) tern.Element {
		return ui.Text{Common: ui.Common{Key: "completion", Tone: tone, Min: &ui.Bounds{H: ui.Lines(1)}}, Spans: spans, Lines: 1}
	}
	said := func(tone ui.Tone, text string) tern.Element { return line(tone, toneText("", tone, text).Spans...) }
	labels, picked := m.CrunchLabels()
	switch {
	case form.LabelsErr != nil:
		return said(ui.ToneMuted, "The Project's labels could not be read: "+model.Reason(form.LabelsErr))
	case form.ProjectID == 0:
		return said(ui.ToneMuted, "Choose a Project to see its labels.")
	case form.Labels == nil:
		return said(ui.TonePending, model.Progress("Reading", "the Project's labels"))
	case len(form.Labels) == 0:
		return said(ui.ToneMuted, "This Project has no labels.")
	case len(labels) == 0:
		return said(ui.ToneWarning, "No label of this Project starts with that.")
	}
	// The picked label comes second at the latest, so a line cut short by a narrow Pane mostly still shows it.
	first := max(0, picked-1)
	last := min(first+crunchLabelsShown, len(labels))
	var spans []ui.Span
	for i := first; i < last; i++ {
		if i > first {
			spans = append(spans, ui.Span{T: ", "})
		}
		style := ""
		if i == picked && form.Field == model.CrunchCardLabel {
			style = "accent strong"
		}
		spans = append(spans, ui.Span{T: labels[i], S: style})
	}
	if more := len(labels) - (last - first); more > 0 {
		spans = append(spans, ui.Span{T: " and " + strconv.Itoa(more) + " more"})
	}
	return line(ui.ToneMuted, spans...)
}

func crunchOverlay(m model.Model) ui.Overlay {
	return ui.Overlay{Common: ui.Common{Key: layerKey(model.CardCrunch)}, Head: ui.T(model.CrunchCardTitle), Meta: ui.T(m.Crunch.Project), Icon: ui.IconPlay, Modal: true, Size: ui.SizeLG}
}

func crunchForm(m model.Model) tern.Element {
	form := m.Crunch
	var children []tern.Element
	for _, spec := range model.CrunchCardFields {
		name := spec.Name
		words := crunchFieldWords[name]
		focused := form.Field == name
		switch {
		case name == model.CrunchCardPriority && form.Values.All:
			children = append(children, toneText("priority-off", ui.ToneMuted, "Lowest priority: off, every priority is taken."))
			continue
		case !spec.Text:
			children = append(children, choiceControl(m, model.CardCrunch, name, words.label, focused, words.hint, ""))
		default:
			text := form.Values.Label
			switch name {
			case model.CrunchCardLimit:
				text = form.Values.Limit
			case model.CrunchCardParallel:
				text = form.Values.Parallel
			}
			tone := ui.ToneNeutral
			if focused {
				tone = ui.ToneAccent
			}
			children = append(children, labelledInput(string(name), words.label, words.hint, focused, ui.Input{
				Common: ui.Common{Key: string(name), Tone: tone, Aria: words.label},
				Field:  ui.Field{Text: text, Cursor: caretAt(form.Caret, name, text), Mode: "insert"},
			})...)
		}
		if name == model.CrunchCardLabel {
			children = append(children, crunchLabels(m))
		}
		if form.BadField == name && form.Err != nil {
			children = append(children, toneText(string(name)+"-error", ui.ToneError, form.Err.Error()))
		}
	}
	switch {
	case form.Previewing:
		children = append(children, toneText("pending", ui.TonePending, model.Progress("Reading", "what a run would do")))
	case form.Preview != nil:
		children = append(children, crunchPreview(m)...)
	}
	if form.BadField == "" && form.Err != nil {
		children = append(children, toneText("error", ui.ToneError, form.Err.Error()))
	}
	button := func(key string, action model.Action, words string, primary bool) ui.Button {
		return unavailable(cardButton(key, model.ModeCrunch, action, words, primary), m.CrunchUnavailable(action))
	}
	children = append(children, formFoot(
		button("split", model.CrunchCardSplit, "Split", true),
		exitButton("cancel", model.ModeCrunch, model.CrunchCardCancel, "Cancel"),
		button("tab", model.CrunchCardTab, "Tab", false),
		button("background", model.CrunchCardBackground, "Background", false),
		button("preview", model.CrunchCardPreview, "Preview", false),
	))
	return ui.Nodes(popup(crunchOverlay(m), children))
}

// crunchPreview is what a run would do, drawn below the options.
func crunchPreview(m model.Model) []tern.Element {
	var lines []tern.Element
	if merging := m.Crunch.PreviewMerging; merging != "" {
		lines = append(lines, toneText("merging", ui.ToneMuted, merging))
	}
	nothing := m.CrunchNothing()
	if nothing != "" {
		lines = append(lines, toneText("nothing", ui.ToneMuted, nothing))
	}
	if len(m.CrunchRows()) > 0 {
		lines = append(lines, crunchList(m))
	}
	if below := m.CrunchBelowFloor(); below != "" && nothing == "" {
		lines = append(lines, toneText("below", ui.ToneMuted, below))
	}
	return lines
}

// CrunchPreviewID is the first line of the preview the Crunch card shows, "" for none: a run that started meanwhile has taken the
// options' place, and the preview's with them.
func CrunchPreviewID(m model.Model) string {
	if !m.Crunch.Open || m.CrunchCardMode() != model.ModeCrunch || m.Crunch.Preview == nil {
		return ""
	}
	lines := crunchPreview(m)
	if len(lines) == 0 {
		return ""
	}
	return itemID(LayerID(model.CardCrunch), childKey(lines[0]))
}

func crunchList(m model.Model) tern.Element {
	rows := m.CrunchRows()
	items := make([]tern.Element, 0, len(rows))
	selected, at := "", 0
	for i, row := range rows {
		key := "r" + strconv.Itoa(i)
		if row.Heading {
			items = append(items, ui.Text{Common: ui.Common{Key: key}, Spans: []ui.Span{{T: row.Title, S: "strong"}}})
			continue
		}
		if at == m.Crunch.Cursor {
			selected = itemID(CrunchListID, key)
		}
		at++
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
	return ui.List{CommonWithoutMax: ui.CommonWithoutMax{Key: "list"}, Selected: selected, Max: ui.MaxLines(12), Children: items}
}

func crunchRunCard(m model.Model, run model.CrunchRun) tern.Element {
	tone := ui.ToneNeutral
	if run.State != model.CrunchRunning {
		tone = ui.ToneWarning
	}
	children := []tern.Element{toneText("state", tone, model.CrunchStateText(run))}
	for i, line := range model.CrunchNeeds(run) {
		children = append(children, toneText("needs"+strconv.Itoa(i), ui.ToneWarning, line))
	}
	for i, line := range model.CrunchFlagLines(run.Flags) {
		children = append(children, toneText("flags"+strconv.Itoa(i), ui.ToneMuted, line))
	}
	for i, line := range program.CrunchNotes(run.Program()) {
		children = append(children, toneText("without"+strconv.Itoa(i), ui.ToneWarning, line))
	}
	if len(m.CrunchRows()) == 0 {
		children = append(children, toneText("nothing", ui.ToneMuted, "Nothing taken yet: the lead is preparing."))
	} else {
		children = append(children, crunchList(m))
	}
	for _, q := range run.Questions {
		if q.State == model.CrunchWaiting {
			children = append(children, toneText("ask", ui.ToneNeutral, "The lead asks the open questions in its terminal."))
			break
		}
	}
	button := func(key string, action model.Action, words string, primary bool) ui.Button {
		return unavailable(cardButton(key, model.ModeCrunchRun, action, words, primary), m.CrunchUnavailable(action))
	}
	var actions []ui.Button
	switch {
	case run.State == model.CrunchPaused && m.CrunchLeadGone(run):
		actions = append(actions,
			button("continue-split", model.CrunchCardContinueSplit, "Continue in a split", true),
			button("continue-tab", model.CrunchCardContinueTab, "Continue in a tab", false),
			button("continue-background", model.CrunchCardContinueBackground, "Continue in the background", false))
	case run.State == model.CrunchPaused:
		actions = append(actions, button("pause", model.CrunchCardPause, "Continue", true))
	default:
		actions = append(actions, button("pause", model.CrunchCardPause, "Pause", false))
	}
	actions = append(actions, button("stop", model.CrunchCardStop, "Stop…", false), button("go", model.CrunchCardGo, "Go to the lead", false))
	children = append(children, formFoot(actions[0], exitButton("close", model.ModeCrunchRun, model.CrunchCardCancel, "Close"), actions[1:]...))
	return ui.Nodes(popup(crunchOverlay(m), children))
}

func crunchStopQuestion(m model.Model) tern.Element {
	return ui.Nodes(popup(crunchOverlay(m), []tern.Element{
		confirmQuestion("confirm", "Stop the Crunch run?", "Nothing new starts. The Issues being worked finish, then the run ends."),
		confirmFoot(unavailable(cardButton("stop-yes", model.ModeCrunchStop, model.CrunchCardStopConfirm, "Stop the run", false), m.CrunchUnavailable(model.CrunchCardStopConfirm)),
			exitButton("stop-keep", model.ModeCrunchStop, model.CrunchCardStopKeep, "Keep running"), true),
	}))
}
