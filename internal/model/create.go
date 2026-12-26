package model

import (
	"errors"
	"maps"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	NewIssue       Action = "new-issue"
	NewChild       Action = "new-child"
	CreateComplete Action = "create-complete"
	ModeCreate     Mode   = "create"
	CreateDraftUID        = "create-draft"
)

type CreateState struct {
	Draft
	Open                                      bool
	Field                                     Field
	Title, Labels, Owner, Priority, ParentUID string
	Dates                                     DatesPair
	Completion                                FieldFormState
	Caret                                     Caret
	refused                                   *refusedCreate
}

// DuplicateIssue is kata's refusal of a create as a lookalike: its title matches an open Issue's, or its title and body are
// very similar to an Issue's, closed ones included. Create anyway sends it all the same.
type DuplicateIssue struct {
	Message string
	// Issues are the matches; none when the daemon names them in a shape the Pane does not read.
	Issues []MatchedIssue
}

func (e DuplicateIssue) Error() string { return e.Message }

// MatchedIssue is one Issue a DuplicateIssue names.
type MatchedIssue struct {
	ShortID string `json:"short_id"`
	Status  string `json:"status"`
	Title   string `json:"title"`
}

// refusedCreate is a DuplicateIssue with the text and daemon connection it answers: it stands only while the card still has them.
type refusedCreate struct {
	DuplicateIssue
	title, body string
	connection  int
}

// CreateDuplicate is the duplicate refusal the Create card offers to override; false once the title or body differs from what was
// refused, or the Pane switched daemons.
func (m Model) CreateDuplicate() (DuplicateIssue, bool) {
	r := m.Create.refused
	if r == nil || r.title != m.Create.Title || r.body != m.Create.Editor.Text || r.connection != m.Connection {
		return DuplicateIssue{}, false
	}
	return r.DuplicateIssue, true
}

// refuseCreate keeps kata's duplicate refusal on the card f, in place of its error line.
func (m Model) refuseCreate(f *CreateState, refusal DuplicateIssue) {
	refusal.Message = sentenceError(refusal).Error()
	f.refused = &refusedCreate{DuplicateIssue: refusal, title: f.Title, body: f.Editor.Text, connection: m.Connection}
	f.Err = nil
}

type CreateIssueCmd struct {
	// Connection is the daemon connection the write was asked on; the Gateway does not send it once another daemon is installed.
	Connection                                      int
	Workspace, Actor, Title, Body, Owner, ParentUID string
	ProjectID                                       int64
	Labels                                          []string
	Priority                                        *int64
	// ScheduledOn and DeadlineOn are YYYY-MM-DD days, "" for none; kata gets only the ones set.
	ScheduledOn, DeadlineOn string
	// Key is kata's Idempotency-Key for this create.
	Key string
	// Force creates the Issue although kata finds it a lookalike. It is no part of what Key identifies.
	Force bool
	// Quick marks a create-issue act (quickcreate.go): its answer carries the request back and never touches the Create card. Claim
	// asks for the new Issue to be claimed, without a TTL, once it exists.
	Quick, Claim bool
}

func (CreateIssueCmd) cmd() {}

type IssueCreated struct {
	UID string
	Err error
	// Connection is the connection the write was asked on; an answer from an older one is dropped. NotSent says the Gateway never
	// sent it because the Pane had switched daemons since.
	Connection int
	NotSent    bool
	// Quick is the request of a create-issue act, set on its answer whether it landed or not. ShortID names the new Issue and
	// ClaimErr is why claiming it failed, the Issue being created all the same.
	Quick    *CreateIssueCmd
	ShortID  string
	ClaimErr error
}

func (IssueCreated) msg() {}

func openCreate(m Model, child bool) (Model, []Cmd) {
	if m.Stale {
		return m, nil
	}
	projectID := m.Project.ID
	if entry, ok := CatalogEntry(m.Snapshot, m.Collection.ProjectUID); ok {
		projectID = entry.Project.ID
	} else if m.Collection.IsProject() {
		projectID = 0
	}
	issue := m.fieldIssue()
	parent := ""
	if child {
		if issue == nil {
			return m, nil
		}
		projectID = issue.ProjectID
		parent = issue.UID
	} else if !m.Collection.IsProject() && issue != nil {
		projectID = issue.ProjectID
	}
	m.Create = CreateState{Open: true, Field: CreateFields[0].Name, Draft: Draft{DraftBase: DraftBase{ProjectID: projectID}, Editor: NewTextEditor("")}, ParentUID: parent}
	if projectID == 0 {
		m.Create.Err = errors.New("Select a Project before creating an Issue.")
		return m, nil
	}
	return m, []Cmd{LoadFieldLabels{Workspace: m.Workspace, UID: CreateDraftUID, ProjectID: projectID}}
}

// CreateParentRef is the parent Issue's ref in the head of the child form, named as the Pane names it; "" for an Issue with no
// parent or one the Pane no longer lists.
func (m Model) CreateParentRef() string {
	issue := m.issueByUID(m.Create.ParentUID)
	if m.Create.ParentUID == "" || issue == nil {
		return ""
	}
	return m.RefName(m.projectName(issue.ProjectID), issue.ShortID)
}

// CreateMatchRef names an Issue of the Create card's Project, the one kata matched a title in.
func (m Model) CreateMatchRef(shortID string) string {
	return m.RefName(m.projectName(m.Create.ProjectID), shortID)
}

func (m Model) CreateSuggestions() []string {
	f := m.Create.Completion
	parts := strings.Split(m.Create.Labels, ",")
	f.Value = strings.TrimSpace(parts[len(parts)-1])
	m.FieldForm = f
	return m.FieldSuggestions()
}

const (
	CreateTitle     Field = "title"
	CreateBody      Field = "body"
	CreateLabels    Field = "labels"
	CreateOwner     Field = "owner"
	CreatePriority  Field = "priority"
	CreateScheduled Field = "scheduled"
	CreateDeadline  Field = "deadline"
)

// createTable declares the Create card's fields, in tab order, and its busy condition. The body is the multi-line editor:
// it takes text like the others and so holds the caret, but its text is the Editor's, so the table reaches none.
var createTable = fieldTable[CreateState]{
	form:  func(m *Model) *CreateState { return &m.Create },
	busy:  func(f CreateState) bool { return f.Saving || f.DiscardConfirm },
	focus: func(f *CreateState) *Field { return &f.Field },
	caret: func(f *CreateState) *Caret { return &f.Caret },
	err:   func(f *CreateState) *error { return &f.Err },
	fields: []formField[CreateState]{
		textField(CreateTitle, func(f *CreateState) *string { return &f.Title }),
		textField(CreateBody, func(*CreateState) *string { return nil }),
		textField(CreateLabels, func(f *CreateState) *string { return &f.Labels }),
		textField(CreateOwner, func(f *CreateState) *string { return &f.Owner }),
		priorityField,
		textField(CreateScheduled, func(f *CreateState) *string { return &f.Dates.Scheduled }),
		textField(CreateDeadline, func(f *CreateState) *string { return &f.Dates.Deadline }),
	},
}

// priorityField is the Create card's Priority: a choice of none and P0 to P4 that holds the number as kata takes it.
var priorityField = formField[CreateState]{name: CreatePriority,
	held: func(f *CreateState) *string { return &f.Priority },
	step: func(_ *Model, f *CreateState, back bool) {
		f.Priority = priorityValues[cycleIndex(max(priorityIndex(f.Priority), 0), len(priorityValues), back)]
	},
	choose: func(_ *Model, f *CreateState, index int) bool {
		if index < 0 || index >= len(priorityValues) {
			return false
		}
		f.Priority = priorityValues[index]
		return true
	},
}

var CreateFields = createTable.specs()

func (m Model) CreatePreview(name Field) string {
	return datePreview(m.Create.Dates.Of(name), m.Calendar.Date)
}

func submitCreate(m Model) (Model, []Cmd) { return sendCreate(m, false) }

// sendCreate sends the Create card as it now stands; force is Create anyway. The last request's key is reused only while
// nothing in the request has changed.
func sendCreate(m Model, force bool) (Model, []Cmd) {
	f := &m.Create
	if m.Stale {
		f.Err = errDraftReadOnly
		return m, nil
	}
	cmd, err := createRequest(m, *f)
	if err != nil {
		f.Err = err
		return m, nil
	}
	f.Saving = true
	f.Err = nil
	var keyed Keyed
	m, keyed = m.mintKey(f.Keyed, cmd)
	f.Keyed, cmd.Key = keyed, keyed.Key
	cmd.Force = force
	return m, []Cmd{cmd}
}

// createRequest is what the Create card f sends, without its key, or why it cannot be sent.
func createRequest(m Model, f CreateState) (CreateIssueCmd, error) {
	if strings.TrimSpace(f.Title) == "" {
		return CreateIssueCmd{}, errors.New(Refused("create", "Issue", "enter a title"))
	}
	if f.ProjectID == 0 {
		return CreateIssueCmd{}, errors.New("Select a Project before creating an Issue.")
	}
	var priority *int64
	if at := priorityIndex(f.Priority); at > 0 {
		n := int64(at - 1)
		priority = &n
	}
	scheduled, err := m.dateDay("Scheduled", f.Dates.Scheduled)
	if err != nil {
		return CreateIssueCmd{}, err
	}
	deadline, err := m.dateDay("Deadline", f.Dates.Deadline)
	if err != nil {
		return CreateIssueCmd{}, err
	}
	return CreateIssueCmd{Connection: m.Connection, Workspace: m.Workspace, Actor: m.Actor, ProjectID: f.ProjectID, Title: strings.TrimSpace(f.Title), Body: f.Editor.Text, Labels: splitLabels(f.Labels), Owner: strings.TrimSpace(f.Owner), Priority: priority, ParentUID: f.ParentUID, ScheduledOn: scheduled, DeadlineOn: deadline}, nil
}

// splitLabels are the words of a comma-separated Labels field, trimmed, with the empty ones dropped; never nil.
func splitLabels(text string) []string {
	labels := []string{}
	for _, label := range strings.Split(text, ",") {
		if label = strings.TrimSpace(label); label != "" {
			labels = append(labels, label)
		}
	}
	return labels
}
func updateCreate(m Model, msg Msg) (Model, []Cmd, bool) {
	switch msg := msg.(type) {
	case IssueCreated:
		if msg.Quick != nil {
			next, cmds := quickCreated(m, msg)
			return next, cmds, true
		}
		if !m.Create.Open || !m.Create.Saving {
			return m, nil, true
		}
		m.Create.Saving = false
		if refusal, ok := errors.AsType[DuplicateIssue](msg.Err); ok {
			m.refuseCreate(&m.Create, refusal)
			return m, nil, true
		}
		m.Create.Err = sentenceError(msg.Err)
		if msg.Err != nil {
			return m, nil, true
		}
		m = m.selectAfterCreate(msg.UID)
		m.ExpandedUIDs = maps.Clone(m.ExpandedUIDs)
		if m.ExpandedUIDs == nil {
			m.ExpandedUIDs = map[string]bool{}
		}
		if m.Create.ParentUID != "" {
			m.ExpandedUIDs[m.Create.ParentUID] = true
		}
		m.Create = CreateState{}
		m.Focus = ColumnList
		next, cmds := snapshotChanged(m.issueWritten(msg.UID))
		return next, cmds, true
	case FieldLabelsLoaded:
		if msg.UID == CreateDraftUID && m.Create.Open {
			m.Create.Completion.Labels = msg.Labels
			if m.Create.Err == nil {
				m.Create.Err = msg.Err
			}
			return m, nil, true
		}
	}
	return m, nil, false
}

var createCard = draftCardKeys{
	draft: func(m Model) Draft { return m.Create.Draft },
	set:   func(m Model, d Draft) Model { m.Create.Draft = d; return m },
	close: func(m Model) Model { m.Create = CreateState{}; return m },
	save:  submitCreate,
	empty: func(m Model) bool {
		f := m.Create
		return f.Title+f.Editor.Text+f.Labels+f.Owner+f.Priority+f.Dates.Scheduled+f.Dates.Deadline == ""
	},
	own: func(m Model, b Binding, _ KeyMsg) (Model, []Cmd, bool) {
		switch b.Action {
		case CreateAnyway:
			if _, ok := m.CreateDuplicate(); ok {
				next, cmds := sendCreate(m, true)
				return next, cmds, true
			}
		case CreateComplete:
			if m.Create.Field == CreateLabels {
				if s := m.CreateSuggestions(); len(s) > 0 {
					parts := strings.Split(m.Create.Labels, ",")
					parts[len(parts)-1] = s[m.Create.Completion.Suggestion%len(s)]
					m.Create.Labels = strings.Join(parts, ",")
					m.Create.Caret = Caret{}
				}
			}
		default:
			return m, nil, false
		}
		return m, nil, true
	},
	edit: func(m Model, _ Binding, _ bool, msg KeyMsg) Model {
		if m.Create.Field == CreateBody {
			b, ok := LookupBindingForMode(msg.Chord, ModeEditor)
			m.Create.Editor = editorKey(m.Create.Editor, b, ok, msg)
		} else if value := createTable.textAt(&m.Create, m.Create.Field); value != nil {
			b, ok := LookupBindingForMode(msg.Chord, ModeFieldForm)
			if ok && b.Action == FieldNext {
				m.Create.Completion.Suggestion++
			} else if ok && b.Action == FieldPrevious {
				m.Create.Completion.Suggestion = max(0, m.Create.Completion.Suggestion-1)
			} else {
				*value, _ = editText(*value, &m.Create.Caret, m.Create.Field, ok, msg)
			}
		} else if typedText(msg) == " " {
			// A choice has no text to type a space into: it moves on, as it does in the other cards.
			createTable.stepFocused(&m, false)
		}
		return m
	},
}

// sentenced is an error shown as a sentence; it still is the error it was made from.
type sentenced struct {
	text string
	err  error
}

func (s sentenced) Error() string { return s.text }
func (s sentenced) Unwrap() error { return s.err }

// sentenceError is err as a sentence for a card's error line: the first letter upper case and a closing period. kata's own
// message keeps every line it has, so a guard's list of open children still reads. A nil error stays nil.
func sentenceError(err error) error {
	if err == nil {
		return nil
	}
	text := strings.TrimSpace(err.Error())
	if text == "" {
		return err
	}
	if first, size := utf8.DecodeRuneInString(text); unicode.IsLower(first) {
		text = string(unicode.ToUpper(first)) + text[size:]
	}
	if last, _ := utf8.DecodeLastRuneInString(text); !strings.ContainsRune(".!?:", last) {
		text += "."
	}
	return sentenced{text, err}
}
