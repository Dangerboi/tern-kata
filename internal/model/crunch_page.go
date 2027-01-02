package model

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The Crunch Page is where the person answers the questions of the shown Project's run and reads how far the run is. Without a run
// it lists the Project's earlier ones and offers a start; the runs of other Projects are listed either way. The questions come from the run record the Pane last drove or read; what each holds up, and what waits and is left out, come with
// LoadCrunch, as the Pane does not read the Project's Issues for that itself.

const (
	ModeCrunchPage   Mode = "crunch-page"
	ModeCrunchAnswer Mode = "crunch-answer"
)

const (
	ShowCrunchPage Action = "show-crunch"

	// CrunchChoose answers the selected question with the highlighted choice.
	CrunchChoose         Action = "crunch-choose"
	CrunchNextChoice     Action = "crunch-next-choice"
	CrunchPreviousChoice Action = "crunch-previous-choice"
	CrunchOwnWords       Action = "crunch-own-words"
	CrunchPutOffQuestion Action = "crunch-put-off"
	CrunchTakeAll        Action = "crunch-take-all"
	CrunchNewRun         Action = "crunch-new-run"
	CrunchNextRun        Action = "crunch-next-run"
	CrunchOwnSend        Action = "crunch-own-send"
	CrunchOwnCancel      Action = "crunch-own-cancel"
)

// CrunchPageTitle names the Page in the Page bar and the Menu.
const CrunchPageTitle = "Crunch"

// Why an action of the Page is off.
const (
	CrunchNoQuestionReason       = "No question is waiting."
	CrunchNoChoiceReason         = "The question has no choices: answer in your own words."
	CrunchNoRecommendationReason = "No question that is left has a recommendation."
	CrunchEmptyAnswerReason      = "Write an answer first."
	CrunchPutOffAlreadyReason    = "It is put off already."
	CrunchQuestionGoneReason     = "The question is not waiting for an answer any more."
	CrunchNoSelectionReason      = "No question is selected: move to one first."
	CrunchRunEndedReason         = "The Crunch run has ended: your answer was not sent."
)

// CrunchOutlook is what Kata adds to a run's record: what each waiting question holds up, and the Issues that wait or are left out.
type CrunchOutlook struct {
	Holds   map[string][]string
	Waiting []CrunchLeft
	LeftOut []CrunchLeft
}

// OutlookOfCrunch reads the outlook from the run and the open Issues of its Project (see PlanCrunch).
func OutlookOfCrunch(run CrunchRun, issues []CrunchCandidate) CrunchOutlook {
	plan := PlanCrunch(run, issues)
	p := newCrunchPlanner(&run, issues)
	p.scope()
	p.sortRunOrder()
	p.holdQuestions()
	out := CrunchOutlook{Holds: map[string][]string{}, Waiting: plan.Waiting, LeftOut: plan.LeftOut}
	for _, q := range run.Questions {
		for _, u := range p.holds[q.ID] {
			out.Holds[q.ID] = append(out.Holds[q.ID], p.issues[u].Ref)
		}
	}
	return out
}

// CrunchPageState is what the Page keeps: the selected question and highlighted choice, the outlook of each run read, and the one
// read and the one answer that are out.
type CrunchPageState struct {
	// Selected is the question the cursor is pinned to, of the run Run. When it goes away nothing is selected until the person
	// moves, so that a key never answers a question they were not looking at.
	Selected, Run string
	// Choice is the highlighted choice of Selected counted from 1; 0 is the recommended one.
	Choice   int
	Sending  bool
	Outlooks map[string]CrunchOutlook
	// Place is the uid of the run the cursor is on while the shown Project has no run of its own.
	Place string
	// Earlier are the ended runs of the Project EarlierOf, the last one first, or EarlierErr why they could not be read.
	Earlier    []CrunchEarlier
	EarlierOf  int64
	EarlierErr error
	Own        CrunchOwnAnswer
	loading    bool
	again      bool
	// overtaken says newer records arrived while the read that is out was running, so its records are dropped.
	overtaken bool
}

// CrunchEarlier is a run that ended, as its own Issue tells of it. Issues are how many stood in each stage at its end.
type CrunchEarlier struct {
	UID, Ref string
	Ended    time.Time
	Flags    CrunchFlags
	Issues   map[CrunchStage]int
}

// Outcome says in a few words what became of the run's Issues.
func (e CrunchEarlier) Outcome() string {
	var said []string
	for _, part := range []struct {
		stage CrunchStage
		words string
	}{{CrunchClosed, "closed"}, {CrunchHanded, "handed over"}, {CrunchSkipped, "skipped"}, {CrunchPassed, "left to others"}} {
		if n := e.Issues[part.stage]; n > 0 {
			said = append(said, fmt.Sprintf("%d %s", n, part.words))
		}
	}
	if len(said) == 0 {
		return "nothing was worked"
	}
	return strings.Join(said, ", ")
}

// CrunchPlaceSelectMsg is a click on a run of another Project or an earlier run: it goes there.
type CrunchPlaceSelectMsg struct{ UID string }

func (CrunchPlaceSelectMsg) msg()        {}
func (CrunchPlaceSelectMsg) userAction() {}

// CrunchOwnAnswer is the card that takes an answer in the person's own words.
type CrunchOwnAnswer struct {
	Open bool
	// Run is the run that asked the question ID.
	Run   string
	ID    string
	Text  string
	Caret Caret
	Err   error
}

// CrunchQuestionSelectMsg is a click on a question's card; CrunchOptionMsg one on its choice number Option, counted from 0.
type CrunchQuestionSelectMsg struct{ ID string }

func (CrunchQuestionSelectMsg) msg() {}

type CrunchOptionMsg struct {
	ID     string
	Option int
}

func (CrunchOptionMsg) msg()        {}
func (CrunchOptionMsg) userAction() {}

type CrunchAnswerKind string

const (
	CrunchAnswerText      CrunchAnswerKind = "answer"
	CrunchAnswerPutOff    CrunchAnswerKind = "put-off"
	CrunchAnswerRecommend CrunchAnswerKind = "recommended"
)

// AnswerCrunch asks the gateway to settle questions of the run RunUID: the question QuestionID answered with Text or put off, or
// each of IDs, the questions the person was shown, answered with its recommendation. One that changed meanwhile is refused with
// what changed. Actor must be who started the run.
type AnswerCrunch struct {
	Connection              int
	Workspace, RunUID       string
	Actor                   string
	Kind                    CrunchAnswerKind
	QuestionID, Text, Label string
	IDs                     []string
}

func (AnswerCrunch) cmd() {}

// CrunchSettled answers AnswerCrunch. IDs are the questions it settled, Runs the records as they stand afterwards, so that a
// refused action redraws what is true. Note is worded for a Notice: something that went wrong after and stopped nothing.
type CrunchSettled struct {
	NotSent    bool
	Connection int
	Kind       CrunchAnswerKind
	// QuestionID is the one question that was to be settled, "" for all recommendations.
	QuestionID string
	IDs        []string
	Runs       []CrunchRun
	Note       string
	Err        error
}

func (CrunchSettled) msg() {}

// LoadCrunch reads the run records, writing nothing, and for ProjectID (0: none) the outlook of its run, or its earlier runs when it
// has none. A read-only Pane uses it in
// place of DriveCrunch.
type LoadCrunch struct {
	Connection int
	Workspace  string
	ProjectID  int64
}

func (LoadCrunch) cmd() {}

type CrunchLoaded struct {
	Connection int
	Runs       []CrunchRun
	Outlooks   map[string]CrunchOutlook
	// Earlier are the ended runs of the Project EarlierOf, 0 when they were not read.
	Earlier    []CrunchEarlier
	EarlierOf  int64
	EarlierErr error
	Err        error
}

func (CrunchLoaded) msg() {}

// CrunchPageRun is the run of the shown Project on the connected daemon.
func (m Model) CrunchPageRun() (CrunchRun, bool) {
	if len(m.CrunchRuns) == 0 {
		return CrunchRun{}, false
	}
	project, _ := m.crunchProject()
	return m.crunchRunOf(project.ID)
}

// CrunchPageProject is the name of the Project the Page is about.
func (m Model) CrunchPageProject() string {
	project, _ := m.crunchProject()
	return project.Name
}

// CrunchOtherRuns are the runs of the connected daemon's other Projects, by Project name.
func (m Model) CrunchOtherRuns() []CrunchRun {
	shown, _ := m.crunchProject()
	var runs []CrunchRun
	for _, run := range m.CrunchRuns {
		if run.ProjectID != shown.ID && !OtherDaemon(run.DaemonUID, m.Daemon.UID) {
			runs = append(runs, run)
		}
	}
	slices.SortFunc(runs, func(a, b CrunchRun) int {
		return strings.Compare(strings.ToLower(a.Project), strings.ToLower(b.Project))
	})
	return runs
}

// CrunchEarlierRuns are the ended runs the Page lists: the shown Project's, while it has no run and they are read.
func (m Model) CrunchEarlierRuns() (runs []CrunchEarlier, read bool, err error) {
	shown, ok := m.crunchProject()
	if _, on := m.CrunchPageRun(); on || !ok || m.CrunchPage.EarlierOf != shown.ID {
		return nil, false, nil
	}
	return m.CrunchPage.Earlier, true, m.CrunchPage.EarlierErr
}

// crunchPlaces are the uids of the rows the cursor moves over while the shown Project has no run.
func (m Model) crunchPlaces() []string {
	var uids []string
	for _, run := range m.CrunchOtherRuns() {
		uids = append(uids, run.IssueUID)
	}
	earlier, _, _ := m.CrunchEarlierRuns()
	for _, e := range earlier {
		uids = append(uids, e.UID)
	}
	return uids
}

// SelectedCrunchPlace is the row the cursor is on while the shown Project has no run, "" for none.
func (m Model) SelectedCrunchPlace() string {
	if _, on := m.CrunchPageRun(); on {
		return ""
	}
	places := m.crunchPlaces()
	if slices.Contains(places, m.CrunchPage.Place) {
		return m.CrunchPage.Place
	}
	if len(places) > 0 {
		return places[0]
	}
	return ""
}

// openCrunchPlace shows the Project of another run on the Page, or an earlier run's own Issue.
func (m Model) openCrunchPlace(uid string) (Model, []Cmd) {
	for _, run := range m.CrunchOtherRuns() {
		if run.IssueUID == uid {
			return m.showCrunchProject(run)
		}
	}
	earlier, _, _ := m.CrunchEarlierRuns()
	if i := slices.IndexFunc(earlier, func(e CrunchEarlier) bool { return e.UID == uid }); i >= 0 {
		m.CrunchPage.Place = uid
		// By its ref, as the Issue is closed and the list mostly holds open ones.
		return openIssue(m.leavePage(), strings.Replace(earlier[i].Ref, "#", "/", 1))
	}
	return m, nil
}

func (m Model) showCrunchProject(run CrunchRun) (Model, []Cmd) {
	target, listed := m.catalogProject(run.ProjectID)
	if !listed {
		return m.fail(Refused("show", "the Crunch run on "+run.Project, "its Project is not in the list")), nil
	}
	m.Collection = ProjectCollection(target.Project.UID, target.Project.Name)
	return m.collectionChosen()
}

// nextCrunchRun goes to the next Project that has a run, by name, and from the last to the first.
func nextCrunchRun(m Model) (Model, []Cmd) {
	runs := m.CrunchOtherRuns()
	if len(runs) == 0 {
		return m.fail(Refused("show", "the next run", "no other Project has one")), nil
	}
	shown := strings.ToLower(m.CrunchPageProject())
	i := slices.IndexFunc(runs, func(r CrunchRun) bool { return strings.ToLower(r.Project) > shown })
	return m.showCrunchProject(runs[max(i, 0)])
}

func (m Model) OnCrunch() bool { return m.Page == PageCrunch }

// CrunchPageQuestion is a waiting question as the Page lists it.
type CrunchPageQuestion struct {
	CrunchQuestion
	// Holds are the refs of the Issues it holds up.
	Holds []string
}

// Choices are the options, and the recommendation when it is none of them.
func (q CrunchPageQuestion) Choices() []string {
	if q.Recommendation == "" || slices.Contains(q.Options, q.Recommendation) {
		return q.Options
	}
	return append(slices.Clone(q.Options), q.Recommendation)
}

// CrunchQuestions are the waiting questions of the run, the one that holds up most first, then in the order they were asked.
func (m Model) CrunchQuestions() []CrunchPageQuestion {
	run, ok := m.CrunchPageRun()
	if !ok {
		return nil
	}
	outlook := m.CrunchPage.Outlooks[run.IssueUID]
	var out []CrunchPageQuestion
	for _, q := range run.Questions {
		if q.State != CrunchWaiting {
			continue
		}
		holds := outlook.Holds[q.ID]
		if holds == nil {
			holds = crunchRecordHolds(run, q)
		}
		out = append(out, CrunchPageQuestion{CrunchQuestion: q, Holds: holds})
	}
	slices.SortStableFunc(out, func(a, b CrunchPageQuestion) int { return cmp.Compare(len(b.Holds), len(a.Holds)) })
	return out
}

// crunchRecordHolds is what the record alone knows a question holds up, until the outlook is read.
func crunchRecordHolds(run CrunchRun, q CrunchQuestion) []string {
	holds := []string{q.IssueRef}
	for _, t := range run.Issues {
		if t.UID != q.IssueUID && slices.Contains(t.HeldFor, q.ID) {
			holds = append(holds, t.Ref)
		}
	}
	return holds
}

// SelectedCrunchQuestion is the question the cursor is pinned to, while it still waits.
func (m Model) SelectedCrunchQuestion() (CrunchPageQuestion, bool) {
	questions := m.CrunchQuestions()
	i := m.selectedCrunchIndex(questions)
	if i < 0 {
		return CrunchPageQuestion{}, false
	}
	return questions[i], true
}

func (m Model) selectedCrunchIndex(questions []CrunchPageQuestion) int {
	if run, ok := m.CrunchPageRun(); !ok || run.IssueUID != m.CrunchPage.Run {
		return -1
	}
	return slices.IndexFunc(questions, func(q CrunchPageQuestion) bool { return q.ID == m.CrunchPage.Selected })
}

// CrunchChoice is the highlighted choice of q, counted from 0, and -1 when q has none.
func (m Model) CrunchChoice(q CrunchPageQuestion) int {
	choices := q.Choices()
	if len(choices) == 0 {
		return -1
	}
	if q.ID == m.CrunchPage.Selected && m.CrunchPage.Choice > 0 && m.CrunchPage.Choice <= len(choices) {
		return m.CrunchPage.Choice - 1
	}
	return max(slices.Index(choices, q.Recommendation), 0)
}

// CrunchStateRows are the Page's rows for the state of the run, those of the card with what Kata adds.
func (m Model) CrunchStateRows() []CrunchRow {
	run, ok := m.CrunchPageRun()
	if !ok {
		return nil
	}
	return crunchSectionRows(m.crunchStateSections(run, m.CrunchPage.Outlooks[run.IssueUID])...)
}

// crunchStateSections are the run's Issues by where they stand, for the card and the Page. outlook adds why an Issue waits and
// what is left out; the card, which reads none, passes its zero value.
func (m Model) crunchStateSections(run CrunchRun, outlook CrunchOutlook) []crunchSection {
	worked, pulls, waits, closed, handed, skipped, left := crunchSection{title: "Being worked"}, crunchSection{title: "Waiting on pull requests"},
		crunchSection{title: "Waiting"}, crunchSection{title: "Closed"}, crunchSection{title: "Handed over"}, crunchSection{title: "Skipped"},
		crunchSection{title: "Left out"}
	accept := crunchSection{title: "To be accepted"}
	why := make(map[string]string, len(outlook.Waiting))
	for _, w := range outlook.Waiting {
		why[w.UID] = w.Why
	}
	for _, t := range run.Issues {
		row := CrunchRow{Ref: m.RefOf(t.Ref), Title: crunchPlain(t.Title), Detail: crunchPlain(t.Reason)}
		into := &skipped
		switch t.Stage {
		case CrunchWorking, CrunchClaiming:
			into, row.Detail = &worked, crunchPlain(t.Agent)
		case CrunchMerging, CrunchParked:
			into = &pulls
			if t.PR != nil {
				row.Detail = crunchPlain(strings.TrimSpace(t.PR.URL + " " + t.PR.Note))
			}
		case CrunchAside:
			into, row.Detail = &waits, "set aside until its question is answered"
		case CrunchPrepared:
			into, row.Detail = &waits, cmp.Or(crunchPlain(why[t.UID]), "prepared, not started")
			switch {
			case t.DesignCheck != "":
				row.Detail = "its design waits to be checked"
			case len(t.HeldFor) > 0:
				row.Detail = "waits for the answer to a question"
			}
		case CrunchClosed:
			into = &closed
			if t.Owed == CrunchOwesAccept {
				into, row.Detail = &accept, "closed, waits for the lead's `finish`"
			}
		case CrunchHanded:
			into = &handed
			if t.Finished {
				row.Detail = "finished, waits for a merge"
				if t.Branch != "" {
					row.Detail += " of " + crunchPlain(t.Branch)
				}
			}
		case CrunchPassed:
			if row.Detail == "" {
				row.Detail = "another session claimed it"
			}
		}
		into.rows = append(into.rows, row)
	}
	outside := func(into *crunchSection, list []CrunchLeft) {
		for _, l := range list {
			if run.Issue(l.UID) != nil {
				continue
			}
			row := CrunchRow{Ref: m.RefOf(l.Ref), Detail: crunchPlain(l.Why)}
			if issue := m.issueByUID(l.UID); issue != nil {
				row.Title = crunchPlain(issue.Title)
			}
			into.rows = append(into.rows, row)
		}
	}
	outside(&waits, outlook.Waiting)
	outside(&left, outlook.LeftOut)
	return []crunchSection{accept, worked, pulls, waits, closed, handed, skipped, left}
}

// CrunchPageRefusal is why action cannot run on the Page now, "" when it can. The buttons are drawn disabled with it.
func (m Model) CrunchPageRefusal(action Action) string {
	if reason := m.crunchRunRefusal(); reason != "" {
		return reason
	}
	if m.CrunchPage.Selected == crunchNoneSelected && len(m.CrunchQuestions()) > 0 {
		return CrunchNoSelectionReason
	}
	if action == CrunchTakeAll {
		if len(m.crunchRecommended()) == 0 {
			return CrunchNoRecommendationReason
		}
		return ""
	}
	q, ok := m.SelectedCrunchQuestion()
	switch {
	case !ok && len(m.CrunchQuestions()) == 0:
		return CrunchNoQuestionReason
	case !ok:
		return CrunchNoSelectionReason
	case action == CrunchChoose && len(q.Choices()) == 0:
		return CrunchNoChoiceReason
	case action == CrunchPutOffQuestion && q.PutOff:
		return CrunchPutOffAlreadyReason
	}
	return ""
}

// crunchRunRefusal is why nothing of the shown run can be answered now, "" when it can.
func (m Model) crunchRunRefusal() string {
	if m.ReadOnly {
		return ReadOnlyRefusal
	}
	run, ok := m.CrunchPageRun()
	switch {
	case !ok:
		return CrunchNoRunReason
	case run.Actor != "" && run.Actor != m.MessageActor():
		return fmt.Sprintf("Only %s, who started the run, can answer it.", crunchPlain(ActorName(run.Actor)))
	case m.CrunchPage.Sending:
		return CrunchSendingReason
	}
	return ""
}

// crunchRecommended are the ids of the listed questions that taking all recommendations answers.
func (m Model) crunchRecommended() []string {
	var ids []string
	for _, q := range m.CrunchQuestions() {
		if !q.PutOff && q.Recommendation != "" {
			ids = append(ids, q.ID)
		}
	}
	return ids
}

func (m Model) refuseCrunchPage(verb, thing, reason string) Model {
	if reason == ReadOnlyRefusal {
		return m.fail(reason)
	}
	return m.fail(Refused(verb, thing, Clause(reason)))
}

func crunchPageMode(Model) Mode { return ModeCrunchPage }

// enterCrunchPage opens the Page on the Pane's Project, and without one on the runs of every Project.
func enterCrunchPage(m Model) (Model, []Cmd) {
	var cmds []Cmd
	if m.Collection.IsProject() || m.Bound {
		m, cmds, _ = enterProjectPage(m, CrunchPageTitle)
	}
	m.CrunchPage.Choice = 0
	if m.CrunchPage.Selected == crunchNoneSelected {
		m.CrunchPage.Selected = ""
	}
	if questions := m.CrunchQuestions(); len(questions) > 0 && m.selectedCrunchIndex(questions) < 0 {
		m = m.selectCrunchQuestion(questions[0].ID)
	}
	m, drive := driveCrunch(m, true)
	m, load := loadCrunch(m)
	return m, slices.Concat(cmds, drive, load)
}

func clearCrunchPage(m Model) Model {
	m.CrunchPage.Own = CrunchOwnAnswer{}
	return m
}

// settleCrunchPage closes the answer card of a run that ended, or is not the one shown any more. One with a written answer stays
// until it is closed, so that the text can still be read.
func (m Model) settleCrunchPage() Model {
	if m.Page != PageCrunch {
		return m
	}
	if run, on := m.CrunchPageRun(); on && run.IssueUID == m.CrunchPage.Own.Run || !m.CrunchPage.Own.Open {
		return m
	}
	if own := m.CrunchPage.Own; own.Open && strings.TrimSpace(own.Text) != "" {
		if own.Err == nil && !m.CrunchPage.Sending {
			m.CrunchPage.Own.Err = errors.New(CrunchRunEndedReason)
		}
		return m
	}
	m.CrunchPage.Own = CrunchOwnAnswer{}
	return m
}

// followCrunchPage reads the open Page again when it came to be about something else: another Project, or its run started or ended.
// Earlier runs that could not be read are asked for again when the Pane's own list is read anew.
func (m Model) followCrunchPage(before Model, cmds []Cmd) (Model, []Cmd) {
	if m.Page != PageCrunch {
		return m, cmds
	}
	// The cursor of a Page without a run stays on the row it was drawn on when others are listed above it.
	_, read, _ := m.CrunchEarlierRuns()
	if _, shown := m.crunchProject(); m.CrunchPage.Place == "" || (read || !shown) && !slices.Contains(m.crunchPlaces(), m.CrunchPage.Place) {
		m.CrunchPage.Place = m.SelectedCrunchPlace()
	}
	if before.Page != PageCrunch {
		return m, cmds
	}
	was, _ := before.CrunchPageRun()
	now, _ := m.CrunchPageRun()
	back := m.CrunchPage.EarlierErr != nil && (before.Stale && !m.Stale || before.Loading && !m.Loading)
	if was.IssueUID == now.IssueUID && before.Collection.ProjectUID == m.Collection.ProjectUID && !back {
		return m, cmds
	}
	m.CrunchPage.EarlierOf, m.CrunchPage.EarlierErr = 0, nil
	// Whatever brought another run onto the open Page, a key on its way was not meant for it: nothing is selected, and nothing can
	// be answered, until the person moves. A Page opened before any run was read shows its first one.
	if was.IssueUID != now.IssueUID && (before.CrunchRuns != nil || before.CrunchPage.EarlierOf != 0) {
		m.CrunchPage.Selected, m.CrunchPage.Choice = crunchNoneSelected, 0
	}
	m, load := loadCrunch(m)
	return m, append(cmds, load...)
}

// loadCrunch asks for the records and the shown run's outlook, one read at a time.
func loadCrunch(m Model) (Model, []Cmd) {
	if m.CrunchPage.loading {
		m.CrunchPage.again = true
		return m, nil
	}
	m.CrunchPage.loading = true
	cmd := LoadCrunch{Connection: m.Connection, Workspace: m.Workspace}
	if m.Page == PageCrunch {
		if project, ok := m.crunchProject(); ok {
			cmd.ProjectID = project.ID
		}
	}
	return m, []Cmd{cmd}
}

func crunchLoaded(m Model, msg CrunchLoaded) (Model, []Cmd) {
	if !m.CrunchPage.loading {
		return m, nil
	}
	overtaken := m.CrunchPage.overtaken
	m.CrunchPage.loading, m.CrunchPage.overtaken = false, false
	if msg.Err != nil {
		m = m.fail(Cannot("read", "the Crunch runs", msg.Err))
		if project, ok := m.crunchProject(); ok {
			m.CrunchPage.EarlierOf, m.CrunchPage.EarlierErr = project.ID, msg.Err
		}
	} else {
		if !overtaken {
			// A run can end or pause before the drive's answer, which then finds nothing changed: it is said here.
			if lines := m.crunchChanges(msg.Runs); len(lines) > 0 {
				m = m.say(crunchPlain(strings.Join(lines, " ")))
			}
			m.CrunchRuns = msg.Runs
		}
		m.CrunchPage.Outlooks = msg.Outlooks
		if msg.EarlierOf != 0 {
			m.CrunchPage.Earlier, m.CrunchPage.EarlierOf, m.CrunchPage.EarlierErr = msg.Earlier, msg.EarlierOf, msg.EarlierErr
		}
		m = m.selectFirstCrunchQuestion()
	}
	if !m.CrunchPage.again {
		return m, nil
	}
	m.CrunchPage.again = false
	return loadCrunch(m)
}

// setCrunchRuns takes records that are newer than any a read still out can bring.
func (m Model) setCrunchRuns(runs []CrunchRun) Model {
	m.CrunchRuns = runs
	if m.CrunchPage.loading {
		m.CrunchPage.overtaken, m.CrunchPage.again = true, true
	}
	return m.selectFirstCrunchQuestion()
}

// crunchNoneSelected is the selection of a Page whose run changed while it was open. No question has this id.
const crunchNoneSelected = "-"

// selectFirstCrunchQuestion selects a question on a Page that was opened before any was read. A selection that was made stays,
// also once its question is gone, so that the cursor never moves to another one by itself.
func (m Model) selectFirstCrunchQuestion() Model {
	if m.OnCrunch() && m.CrunchPage.Selected == "" {
		if questions := m.CrunchQuestions(); len(questions) > 0 {
			return m.selectCrunchQuestion(questions[0].ID)
		}
	}
	return m
}

func moveCrunchQuestion(m Model, action Action) Model {
	if at := m.SelectedCrunchPlace(); at != "" {
		places := m.crunchPlaces()
		i := slices.Index(places, at)
		moveCursor(&i, len(places), action)
		m.CrunchPage.Place = places[i]
		return m
	}
	questions := m.CrunchQuestions()
	if len(questions) == 0 {
		return m
	}
	i := m.selectedCrunchIndex(questions)
	if i < 0 {
		return m.selectCrunchQuestion(questions[0].ID)
	}
	moveCursor(&i, len(questions), action)
	return m.selectCrunchQuestion(questions[i].ID)
}

func (m Model) selectCrunchQuestion(id string) Model {
	run, ok := m.CrunchPageRun()
	if !ok {
		return m
	}
	if m.CrunchPage.Selected != id || m.CrunchPage.Run != run.IssueUID {
		m.CrunchPage.Choice = 0
	}
	m.CrunchPage.Selected, m.CrunchPage.Run = id, run.IssueUID
	return m
}

func stepCrunchChoice(back bool) func(Model) Model {
	return func(m Model) Model {
		q, ok := m.SelectedCrunchQuestion()
		if n := len(q.Choices()); ok && n > 0 {
			m.CrunchPage.Choice = cycleIndex(m.CrunchChoice(q), n, back) + 1
		}
		return m
	}
}

// answerCrunch sends one AnswerCrunch for the run shown; the caller has checked CrunchPageRefusal.
func answerCrunch(m Model, kind CrunchAnswerKind, id, text string, ids ...string) (Model, []Cmd) {
	run, ok := m.CrunchPageRun()
	if !ok {
		return m, nil
	}
	label := "all recommendations"
	if id != "" {
		label = id
	}
	m.CrunchPage.Sending = true
	return m.say(Progress("Sending", label)), []Cmd{AnswerCrunch{Connection: m.Connection, Workspace: m.crunchWorkspace(run.ProjectID), RunUID: run.IssueUID,
		Actor: m.MessageActor(), Kind: kind, QuestionID: id, Text: text, Label: label, IDs: ids}}
}

func chooseCrunch(m Model) (Model, []Cmd) {
	if at := m.SelectedCrunchPlace(); at != "" {
		return m.openCrunchPlace(at)
	}
	if q, ok := m.SelectedCrunchQuestion(); ok && len(q.Choices()) == 0 && m.CrunchPageRefusal(CrunchOwnWords) == "" {
		return ownCrunch(m)
	}
	if reason := m.CrunchPageRefusal(CrunchChoose); reason != "" {
		return m.refuseCrunchPage("answer", "the question", reason), nil
	}
	q, _ := m.SelectedCrunchQuestion()
	return answerCrunch(m, CrunchAnswerText, q.ID, q.Choices()[m.CrunchChoice(q)])
}

func ownCrunch(m Model) (Model, []Cmd) {
	if reason := m.CrunchPageRefusal(CrunchOwnWords); reason != "" {
		return m.refuseCrunchPage("answer", "the question", reason), nil
	}
	q, _ := m.SelectedCrunchQuestion()
	m.CrunchPage.Own = CrunchOwnAnswer{Open: true, Run: m.CrunchPage.Run, ID: q.ID}
	return m, nil
}

func putOffCrunch(m Model) (Model, []Cmd) {
	if reason := m.CrunchPageRefusal(CrunchPutOffQuestion); reason != "" {
		return m.refuseCrunchPage("put off", "the question", reason), nil
	}
	q, _ := m.SelectedCrunchQuestion()
	return answerCrunch(m, CrunchAnswerPutOff, q.ID, "")
}

func takeAllCrunch(m Model) (Model, []Cmd) {
	if reason := m.CrunchPageRefusal(CrunchTakeAll); reason != "" {
		return m.refuseCrunchPage("take", "the recommendations", reason), nil
	}
	return answerCrunch(m, CrunchAnswerRecommend, "", "", m.crunchRecommended()...)
}

func crunchOwnKey(m Model, msg KeyMsg) (Model, []Cmd) {
	// The card stays as it is until the send is answered.
	if m.CrunchPage.Sending {
		return m, nil
	}
	own := &m.CrunchPage.Own
	binding, bound := LookupBindingForMode(msg.Chord, ModeCrunchAnswer)
	switch {
	case bound && binding.Action == CrunchOwnCancel:
		m.CrunchPage.Own = CrunchOwnAnswer{}
	case bound && binding.Action == CrunchOwnSend:
		text := strings.TrimSpace(own.Text)
		if text == "" {
			own.Err = errors.New(CrunchEmptyAnswerReason)
			return m, nil
		}
		// The run or the question may be gone, or settled or replaced, while the answer was typed: the card stays, with what was
		// written.
		reason := m.crunchRunRefusal()
		if run, _ := m.CrunchPageRun(); reason == "" && run.IssueUID != own.Run {
			reason = CrunchRunEndedReason
		}
		if reason == "" && !slices.ContainsFunc(m.CrunchQuestions(), func(q CrunchPageQuestion) bool { return q.ID == own.ID }) {
			reason = CrunchQuestionGoneReason
		}
		if reason != "" {
			own.Err = errors.New(reason)
			return m, nil
		}
		return answerCrunch(m, CrunchAnswerText, own.ID, text)
	default:
		var edited bool
		if own.Text, edited = editText(own.Text, &own.Caret, "", bound, msg); edited {
			own.Err = nil
		}
	}
	return m, nil
}

func crunchSettled(m Model, msg CrunchSettled) (Model, []Cmd) {
	if !m.CrunchPage.Sending {
		return m, nil
	}
	m.CrunchPage.Sending = false
	m = m.learnReadOnly(msg.Err)
	if msg.Runs != nil {
		m = m.setCrunchRuns(msg.Runs)
	}
	// Only the card's own send can be out while it is open. A refused or failed one keeps what was written.
	if m.CrunchPage.Own.Open {
		if msg.Err != nil {
			m.CrunchPage.Own.Err = msg.Err
		} else {
			m.CrunchPage.Own = CrunchOwnAnswer{}
		}
	}
	switch {
	case msg.Err != nil:
		m = m.fail(Cannot("settle", "the question", msg.Err))
	default:
		text := "Answered " + strings.Join(msg.IDs, ", ") + "."
		if msg.Kind == CrunchAnswerPutOff {
			text = "Put off " + strings.Join(msg.IDs, ", ") + "."
		}
		if msg.Note != "" {
			text += " " + msg.Note
		}
		m = m.say(crunchPlain(text))
	}
	m, drive := driveCrunch(m, true)
	m, load := loadCrunch(m)
	return m, append(drive, load...)
}

func updateCrunchPage(m Model, msg Msg) (Model, []Cmd, bool) {
	switch msg := msg.(type) {
	case CrunchSettled:
		m, cmds := crunchSettled(m, msg)
		return m, cmds, true
	case CrunchLoaded:
		m, cmds := crunchLoaded(m, msg)
		return m, cmds, true
	case CrunchQuestionSelectMsg:
		return m.selectCrunchQuestion(msg.ID), nil, true
	case CrunchPlaceSelectMsg:
		if !m.OnCrunch() || m.covered() {
			return m, nil, true
		}
		m, cmds := m.openCrunchPlace(msg.UID)
		return m, cmds, true
	case CrunchOptionMsg:
		if !m.OnCrunch() || m.covered() {
			return m, nil, true
		}
		m = m.selectCrunchQuestion(msg.ID)
		if q, ok := m.SelectedCrunchQuestion(); ok && q.ID == msg.ID && msg.Option >= 0 && msg.Option < len(q.Choices()) {
			m.CrunchPage.Choice = msg.Option + 1
			m, cmds := chooseCrunch(m)
			return m, cmds, true
		}
		return m.refuseCrunchPage("answer", "the question", CrunchQuestionGoneReason), nil, true
	}
	return m, nil, false
}

var crunchPageRows = func() []actionEntry {
	modes := []Mode{ModeCrunchPage}
	row := func(action Action, bound []KeyLabel, help, line string, rank int, handle func(Model) (Model, []Cmd)) actionEntry {
		return actionEntry{action: action, modes: modes, keys: bound, help: help, footer: modes, sheet: []sheetLine{{sheetCrunch, rank, line}}, handle: handle}
	}
	return []actionEntry{
		row(CrunchChoose, keys("enter", "enter"), "answer", "Answer with the highlighted choice, or open the selected run", 3, chooseCrunch),
		row(CrunchNextChoice, keys("right", "→", "l", "l"), "choice", "Highlight the next choice", 4, pure(stepCrunchChoice(false))),
		row(CrunchPreviousChoice, keys("left", "←", "h", "h"), "previous choice", "Highlight the previous choice", 5, pure(stepCrunchChoice(true))),
		row(CrunchOwnWords, keys("o", "o"), "own words", "Answer in your own words", 6, ownCrunch),
		row(CrunchPutOffQuestion, keys("p", "p"), "put off", "Put the question off", 7, putOffCrunch),
		row(CrunchTakeAll, keys("a", "a"), "take all", "Take all recommendations", 8, takeAllCrunch),
		row(CrunchNewRun, keys("n", "n"), "new run", "Start a run, in any Project", 9, newCrunchCard),
		row(CrunchNextRun, keys("s", "s"), "next run", "Show the next Project with a run", 10, nextCrunchRun),
	}
}()

// PutOffQuestion sets the question aside until nothing else can be started or is being worked. It is not an asking, so it does not
// count towards the two after which a question is over.
func (r *CrunchRun) PutOffQuestion(id string) error {
	q := r.Question(id)
	switch {
	case q == nil || q.State != CrunchWaiting:
		return r.Answer(id, "")
	case q.PutOff:
		return refused("Question %s is put off already.", id)
	}
	q.PutOff = true
	return nil
}
