package view

import (
	"encoding/json"
	"math/big"
	"net/url"
	"strconv"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// The click-action vocabulary: what a clickable node tells Tern to send back, and how the Pane driver
// reads it. A click is `name` or `name=value`; Tern splits it at the first `=` into an Action input's
// act and value. Every action here decodes to the message its matching key produces, and a chord
// click is that key: it goes through the key path.
//
// The Luau window hook keeps its own copy of the Issue list id and the select-issue, comment-issue, close-issue, claim-issue, wrap-up-sweep, create-issue, show-held-runs, show-jobs, resume-run, abandon-run and agent-states actions;
// agent-states carries the JSON agent list as its value and is not a click.
const (
	keyAct             = "key"
	buttonAct          = "press"
	clearAct           = "clear"
	jumpAct            = "jump"
	activityTabAct     = "activity-tab"
	detailItemAct      = "detail-item"
	chooseAct          = "choose"
	cardAct            = "card"
	refAct             = "ref"
	jobAct             = "job"
	runAct             = "run"
	crunchQuestionAct  = "crunch-question"
	crunchPlaceAct     = "crunch-place"
	crunchOptionAct    = "crunch-option"
	attentionAct       = "attention"
	openJobAct         = "open-job"
	jobOpenAct         = "job-open"
	runOpenAct         = "run-open"
	attentionOpenAct   = "attention-open"
	workflowOpenAct    = "workflow-open"
	workflowAct        = "workflow"
	agentAct           = "agent"
	configAct          = "config"
	contextMenuPickAct = "pick"
	detailFactAct      = "detail-fact"
	doneMoreAct        = "done-more"
	cardMoveAct        = "card-move"
	legendAct          = "legend"
	toastAct           = "toast"
	cardMenuAct        = "card-menu"
	cardMenuCloseAct   = "card-menu-close"
	showLaneAct        = "show-lane"
	outsideAct         = "outside"
)

const (
	FocusDetailClick = string(model.FocusDetail)
	RetryClick       = string(model.RetryAction)
	MenuClick        = string(model.OpenPicker)
)

func click(act, value string) string { return act + "=" + value }

func KeyClick(chord string) string { return click(keyAct, chord) }

// OutsideClick is the press outside a popup card's topmost floating node: the model treats it as Esc where Esc loses no typed text.
const OutsideClick = outsideAct

// LegendClick is the tap on the keys chip: it unfolds the legend or folds it again.
func LegendClick() string { return legendAct }

// ButtonClick is the click of a card's button: its chord pressed with the card as it stands, so no overlay of the card (its open
// calendar or dropdown) takes the chord in place of the button.
func ButtonClick(chord string) string { return click(buttonAct, chord) }

// ToastClick is the tap on toast seq's button.
func ToastClick(seq int) string { return click(toastAct, strconv.Itoa(seq)) }

func JumpClick(uid string) string { return click(jumpAct, uid) }

func ToggleClick(uid string) string  { return click(string(model.ToggleExpansion), uid) }
func OpenRowClick(uid string) string { return click(string(model.OpenRow), uid) }

func AgentClick(block string) string { return click(agentAct, block) }

func CardClick(uid string) string { return click(cardAct, uid) }

// ContextMenuPickClick is a pick from the context menu of the Issue uid: its chord in mode. row is the detail row the menu is of
// ("" for an Issue's own row or card).
func ContextMenuPickClick(uid string, mode model.Mode, row, chord string) string {
	return click(contextMenuPickAct, string(mode)+":"+uid+":"+row+":"+chord)
}

// DetailFactClick is a click on a fact's value in the detail of the Issue uid: its chord, run in place.
func DetailFactClick(uid, chord string) string { return click(detailFactAct, uid+":"+chord) }

// DoneMoreClick is Done's "Show more" button.
const DoneMoreClick = doneMoreAct

// CardMoveClick is a card menu's Move to row: the Issue uid goes to the column.
func CardMoveClick(uid, column string) string { return click(cardMoveAct, uid+":"+column) }

// CardMenuClick is the selected Board card's … button where the client draws no menu: it opens the Pane's overlay.
// CardMenuCloseClick closes it, on a press outside it and on a second press on the … button.
func CardMenuClick(uid string) string { return click(cardMenuAct, uid) }

const CardMenuCloseClick = cardMenuCloseAct

// ShowLaneClick is a column's chip in the Column view. The value is the column id, path-escaped.
func ShowLaneClick(lane string) string { return click(showLaneAct, url.PathEscape(lane)) }

func JobClick(uid string) string { return click(jobAct, uid) }

func RunClick(uid string) string { return click(runAct, uid) }

func WorkflowClick(uid string) string { return click(workflowAct, uid) }

func AttentionClick(uid string) string { return click(attentionAct, uid) }

func OpenJobClick(uid string) string { return click(openJobAct, uid) }

func JobOpenClick(uid string) string       { return click(jobOpenAct, uid) }
func RunOpenClick(uid string) string       { return click(runOpenAct, uid) }
func AttentionOpenClick(uid string) string { return click(attentionOpenAct, uid) }
func WorkflowOpenClick(uid string) string  { return click(workflowOpenAct, uid) }

func ConfigActClick(key model.ConfigFileKey, action model.ConfigAction) string {
	return click(configAct, string(key)+":"+string(action))
}

// RefClick selects the Board card of a related Issue, revealing it in its column, or opens its detail when the Board does not draw it.
func RefClick(uid string) string { return click(refAct, uid) }

func ActivityTabClick(tab model.ActivityTab) string {
	return click(activityTabAct, strconv.Itoa(int(tab)))
}

func DetailItemClick(tab model.ActivityTab, key string) string {
	return click(detailItemAct, strconv.Itoa(int(tab))+":"+key)
}

func ChooseClick(name model.Field, index int) string {
	return click(chooseAct, string(name)+":"+strconv.Itoa(index))
}

func parseTab(text string) (model.ActivityTab, bool) {
	tab, err := strconv.Atoi(text)
	if err != nil || tab < 0 || tab >= int(model.TabCount) {
		return 0, false
	}
	return model.ActivityTab(tab), true
}

var uidActs = map[string]func(value string) model.Msg{
	jumpAct:           func(v string) model.Msg { return model.JumpIssueMsg{UID: v} },
	agentAct:          func(v string) model.Msg { return model.AgentJumpMsg{Block: v} },
	cardAct:           func(v string) model.Msg { return model.SelectMsg{UID: v} },
	refAct:            func(v string) model.Msg { return model.ShowCardMsg{UID: v} },
	runAct:            func(v string) model.Msg { return model.RunSelectMsg{UID: v} },
	attentionAct:      func(v string) model.Msg { return model.AttentionSelectMsg{UID: v} },
	openJobAct:        func(v string) model.Msg { return model.OpenJobMsg{UID: v} },
	jobAct:            func(v string) model.Msg { return model.JobSelectMsg{UID: v} },
	jobOpenAct:        func(v string) model.Msg { return model.JobOpenMsg{UID: v} },
	runOpenAct:        func(v string) model.Msg { return model.RunOpenMsg{UID: v} },
	crunchPlaceAct:    func(v string) model.Msg { return model.CrunchPlaceSelectMsg{UID: v} },
	crunchQuestionAct: func(v string) model.Msg { return model.CrunchQuestionSelectMsg{ID: v} },
	crunchOptionAct:   decodeCrunchOption,
	attentionOpenAct:  func(v string) model.Msg { return model.AttentionOpenMsg{UID: v} },
	workflowOpenAct:   func(v string) model.Msg { return model.WorkflowOpenMsg{UID: v} },
	workflowAct:       func(v string) model.Msg { return model.WorkflowSelectMsg{UID: v} },
}

func DecodeAction(id, act, value string) model.Msg {
	switch act {
	case legendAct:
		return model.ToggleLegendMsg{}
	case keyAct:
		return model.KeyMsg{Chord: value}
	case outsideAct:
		return model.OutsideMsg{}
	case clearAct:
		return model.ButtonPressMsg{Chord: "ctrl+u"}
	case buttonAct:
		return model.ButtonPressMsg{Chord: value}
	case string(model.AgentStatesAction):
		return decodeAgentStates(value)
	case string(model.SelectIssueAction), string(model.WrapUpSweepAction), string(model.ShowHeldRunsAction), string(model.CommentIssueAction), string(model.CloseIssueAction), string(model.ClaimIssueAction), string(model.CreateIssueAction), string(model.ShowJobsAction), string(model.ResumeRunAction), string(model.AbandonRunAction), string(model.ToggleExpansion), string(model.OpenRow), MenuClick:
		return model.ActionMsg{Action: model.Action(act), Value: value}
	case FocusDetailClick:
		return model.FocusColumnMsg{Column: model.ColumnDetail}
	case RetryClick:
		if id == RetryID {
			return model.Retry{}
		}
	case toastAct:
		if seq, err := strconv.Atoi(value); err == nil {
			return model.ToastPressMsg{Seq: seq}
		}
	case activityTabAct:
		if tab, ok := parseTab(value); ok {
			return model.ActivityTabMsg{Tab: tab}
		}
	case detailItemAct:
		tabText, key, found := strings.Cut(value, ":")
		if tab, ok := parseTab(tabText); found && ok {
			return model.DetailItemMsg{Tab: tab, Key: key}
		}
	case chooseAct:
		name, index, found := strings.Cut(value, ":")
		if i, err := strconv.Atoi(index); found && err == nil {
			return model.ChooseMsg{Field: model.Field(name), Index: i}
		}
	case doneMoreAct:
		return model.ShowMoreDoneMsg{}
	case cardMoveAct:
		if uid, column, found := strings.Cut(value, ":"); found {
			return model.MoveCardMsg{UID: uid, Column: column}
		}
	case showLaneAct:
		if lane, err := url.PathUnescape(value); err == nil {
			return model.ShowLaneMsg{Lane: lane}
		}
	case cardMenuAct:
		return model.CardMenuMsg{UID: value, Open: true}
	case cardMenuCloseAct:
		return model.CardMenuMsg{}
	case contextMenuPickAct:
		parts := strings.SplitN(value, ":", 4)
		if len(parts) == 4 {
			return model.ContextMenuPickMsg{UID: parts[1], Mode: model.Mode(parts[0]), Row: parts[2], Chord: parts[3]}
		}
	case detailFactAct:
		if uid, chord, found := strings.Cut(value, ":"); found {
			return model.DetailFactPressMsg{UID: uid, Chord: chord}
		}
	case configAct:
		if key, action, found := strings.Cut(value, ":"); found {
			return model.ConfigActMsg{Key: model.ConfigFileKey(key), Action: model.ConfigAction(action)}
		}
	}
	if decode, ok := uidActs[act]; ok {
		return decode(value)
	}
	return nil
}

// The items of a list are its children, named list id + "." + key.
func itemID(list, key string) string   { return list + "." + key }
func itemKey(list, item string) string { return strings.TrimPrefix(item, list+".") }

func selectedItem(list, key string) string {
	if key == "" {
		return ""
	}
	return itemID(list, key)
}

func IssueID(uid string) string { return itemID(IssueListID, uid) }

func IsIssueID(id string) bool { return strings.HasPrefix(id, itemID(IssueListID, "")) }

func IsBoardCardID(id string) bool { return strings.HasPrefix(id, BoardID+".") }

func PickerItemID(key string) string { return itemID(PickerListID, key) }

func DecodeSelect(id, item string) model.Msg {
	switch id {
	case IssueListID:
		return model.SelectMsg{UID: itemKey(IssueListID, item)}
	case WorkflowListID:
		return model.WorkflowSelectMsg{UID: itemKey(WorkflowListID, item)}
	case CollectionsID:
		return model.CollectionPointerSelected{Key: itemKey(CollectionsID, item)}
	case PickerListID:
		return model.PickerSelected{Key: itemKey(PickerListID, item)}
	case AgentListID:
		return model.AgentCardSelected{Block: itemKey(AgentListID, item)}
	case MoveListID:
		return model.MoveTargetSelected{Key: itemKey(MoveListID, item)}
	case ChildrenTableID:
		if parent, ok := strings.CutPrefix(item, foldRowPrefix); ok {
			return model.ToggleClosedChildrenMsg{UID: parent}
		}
		return model.JumpIssueMsg{UID: item}
	}
	if field, ok := controlField(id); ok {
		return decodeChoice(field, item)
	}
	return nil
}

// decodeChoice is the choice a tab or an option sent by its id: the index it names in the order the card shows its choices.
func decodeChoice(field model.Field, item string) model.Msg {
	if index, err := strconv.Atoi(item); err == nil {
		return model.ChooseMsg{Field: field, Index: index}
	}
	return nil
}

func DecodeChange(id string, value any) model.Msg {
	if day, ok := value.(string); ok {
		for _, card := range model.Cards() {
			if id == CalendarID(card) {
				return model.CalendarDayMsg{Day: day}
			}
		}
	}
	field, ok := controlField(id)
	if !ok {
		return nil
	}
	switch value := value.(type) {
	case string:
		return decodeChoice(field, value)
	case bool:
		return model.SwitchMsg{Field: field, On: value}
	}
	return nil
}

func DecodeToggle(id string, open bool) model.Msg {
	if uid, gen, ok := cardMenuUID(id); ok {
		return model.CardMenuMsg{UID: uid, Open: open, Gen: gen}
	}
	if field, ok := controlField(id); ok {
		return model.DropdownToggleMsg{Field: field, Open: open}
	}
	return nil
}

func DecodeFocus(id string) model.Msg {
	if _, field, ok := FieldFromID(id); ok && field != "" {
		return model.FocusFieldMsg{Field: field}
	}
	return nil
}

// decodeAgentStates reads the window half's JSON list of {pane, state, last_message, command, hidden}, nil when it is malformed; command and hidden are
// absent from an older window half, and a missing hidden leaves the agent's place unknown.
// pane is decimal text, or a JSON number, kept exact: block ids can exceed what a float holds.
func decodeAgentStates(value string) model.Msg {
	var list []struct {
		Pane        json.RawMessage `json:"pane"`
		State       string          `json:"state"`
		LastMessage string          `json:"last_message"`
		Command     string          `json:"command"`
		Hidden      *bool           `json:"hidden"`
	}
	if err := json.Unmarshal([]byte(value), &list); err != nil {
		return nil
	}
	states := make([]model.AgentState, 0, len(list))
	for _, item := range list {
		block, ok := blockID(item.Pane)
		if !ok {
			return nil
		}
		where := model.SeenUnknown
		switch {
		case item.Hidden == nil:
		case *item.Hidden:
			where = model.SeenHidden
		default:
			where = model.SeenShown
		}
		states = append(states, model.AgentState{Block: block, State: model.AgentStateWord(item.State), LastMessage: item.LastMessage, Command: item.Command, Hidden: where})
	}
	return model.AgentStatesMsg{States: states}
}

func blockID(raw json.RawMessage) (string, bool) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text, text != ""
	}
	number := string(raw)
	if _, err := strconv.ParseUint(number, 10, 64); err == nil {
		return number, true
	}
	f, _, err := big.ParseFloat(number, 10, 128, big.ToNearestEven)
	if err != nil || !f.IsInt() || f.Sign() < 0 {
		return "", false
	}
	i, _ := f.Int(nil)
	return i.String(), true
}
