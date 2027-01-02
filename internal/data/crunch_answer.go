package data

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/model"
	gen "go.kenn.io/kata/pkg/client/generated"
)

// settleCrunchAnswer answers the question id of a run, for the lead's `answer` and the Crunch Page alike. The record takes it
// first, so that of two answers only the first is written on the Issue and the second is told what that one was; a comment that
// cannot be written puts the question back.
func (g *Gateway) settleCrunchAnswer(ctx context.Context, file, workspace, runUID, id, text string, notPutOff bool) (model.CrunchQuestion, model.CrunchRun, error) {
	// A `question` that replaces this one must not be half saved meanwhile.
	unlock, err := lockCrunchQuestions(file)
	if err != nil {
		return model.CrunchQuestion{}, model.CrunchRun{}, err
	}
	defer unlock()
	var held []string
	run, err := UpdateCrunchRun(file, runUID, func(r *model.CrunchRun) error {
		held = held[:0]
		for _, t := range r.Issues {
			if slices.Contains(t.HeldFor, id) {
				held = append(held, t.UID)
			}
		}
		if q := r.Question(id); notPutOff && q != nil && q.State == model.CrunchWaiting && q.PutOff {
			return &model.CrunchMoveError{Reason: fmt.Sprintf("Question %s was put off, so its recommendation is not taken.", id)}
		}
		return r.Answer(id, text)
	})
	if err != nil {
		return model.CrunchQuestion{}, run, err
	}
	q := *run.Question(id)
	err = g.onCrunchDaemon(ctx, workspace, func(ctx context.Context, c *Client) error {
		_, err := c.CommentCrunch(ctx, run.IssueUID, q.IssueUID, run.Actor, model.CrunchAnswerComment(q))
		return err
	})
	if err == nil {
		return q, run, nil
	}
	_, undoErr := UpdateCrunchRun(file, runUID, func(r *model.CrunchRun) error {
		open := r.Question(id)
		if open == nil || open.State != model.CrunchAnswered || open.Answer != text {
			return errCrunchUnchanged
		}
		open.State, open.Answer = model.CrunchWaiting, ""
		for _, uid := range held {
			if t := r.Issue(uid); t != nil {
				t.HeldFor = append(t.HeldFor, id)
			}
		}
		return nil
	})
	if errors.Is(undoErr, errCrunchUnchanged) {
		undoErr = nil
	}
	return model.CrunchQuestion{}, run, errors.Join(err, undoErr)
}

// answerCrunch settles what the Crunch Page asked, then tells the lead.
func (g *Gateway) answerCrunch(ctx context.Context, cmd model.AnswerCrunch) model.CrunchSettled {
	out := model.CrunchSettled{Kind: cmd.Kind, QuestionID: cmd.QuestionID}
	if out.Err = g.checkConnection(ctx); out.Err != nil {
		return out
	}
	file, err := g.crunchRunsPath()
	if err != nil {
		out.Err = err
		return out
	}
	out.IDs, out.Note, out.Err = g.settleCrunchPage(ctx, file, cmd)
	// The records as they are now, so that a Page that was behind redraws with a refusal.
	if runs, err := ReadCrunchRuns(file); err == nil {
		out.Runs = append([]model.CrunchRun{}, runs...)
	}
	return out
}

func (g *Gateway) settleCrunchPage(ctx context.Context, file string, cmd model.AnswerCrunch) (ids []string, note string, err error) {
	run, found, err := findCrunchRun(file, cmd.RunUID)
	if err != nil {
		return nil, "", err
	}
	if !found {
		return nil, "", errCrunchEnded
	}
	if run.Actor != "" && run.Actor != cmd.Actor {
		return nil, "", fmt.Errorf("only %s, who started the run, can answer it", model.PlainText(run.Actor))
	}
	workspace := cmp.Or(cmd.Workspace, run.Checkout)
	if uid, _ := g.CurrentDaemon(ctx, workspace); uid != "" && run.DaemonUID != "" && uid != run.DaemonUID {
		return nil, "", fmt.Errorf("the run was started on the kata daemon %s", cmp.Or(run.DaemonName, run.DaemonUID))
	}
	switch cmd.Kind {
	case model.CrunchAnswerPutOff:
		_, err := UpdateCrunchRun(file, cmd.RunUID, func(r *model.CrunchRun) error { return r.PutOffQuestion(cmd.QuestionID) })
		if errors.Is(err, ErrNoCrunchRun) {
			err = errCrunchEnded
		}
		if err != nil {
			return nil, "", err
		}
		return []string{cmd.QuestionID}, "", nil
	case model.CrunchAnswerText:
		if _, _, err := g.settleCrunchAnswer(ctx, file, workspace, cmd.RunUID, cmd.QuestionID, strings.TrimSpace(cmd.Text), false); err != nil {
			if errors.Is(err, ErrNoCrunchRun) {
				err = errCrunchEnded
			}
			return nil, "", err
		}
		ids = []string{cmd.QuestionID}
	case model.CrunchAnswerRecommend:
		// Only what the person was shown; a question's recommendation never changes under its id.
		var changed []string
		for _, id := range cmd.IDs {
			var text string
			if q := run.Question(id); q != nil {
				text = strings.TrimSpace(q.Recommendation)
			}
			_, _, err = g.settleCrunchAnswer(ctx, file, workspace, cmd.RunUID, id, text, true)
			if moved, refused := errors.AsType[*model.CrunchMoveError](err); refused {
				changed, err = append(changed, moved.Error()), nil
				continue
			}
			if err != nil {
				break
			}
			ids = append(ids, id)
		}
		if errors.Is(err, ErrNoCrunchRun) {
			err = errCrunchEnded
		}
		if len(ids) == 0 {
			return nil, "", cmp.Or(err, errors.New(cmp.Or(strings.Join(changed, " "), "no question was left to take")))
		}
		if err != nil {
			changed = append(changed, fmt.Sprintf("The others could not be answered: %v.", err))
		}
		note = strings.Join(changed, " ")
	default:
		return nil, "", fmt.Errorf("unknown answer %q", cmd.Kind)
	}
	note = strings.TrimSpace(note + " " + g.tellCrunchAnswered(ctx, file, workspace, cmd.RunUID, ids))
	return ids, note, nil
}

var errCrunchEnded = errors.New("the Crunch run has ended")

// tellCrunchAnswered clears the requests of what is settled and tells the lead which questions to go on with, and in a run with
// full agents the agent of each answered Issue too. It returns who was not told, worded for a Notice, "" when all were.
func (g *Gateway) tellCrunchAnswered(ctx context.Context, file, workspace, runUID string, ids []string) string {
	// The next drive clears what this cannot.
	_ = g.crunchAttention(ctx, file, runUID, false)
	run, found, err := findCrunchRun(file, runUID)
	if err != nil {
		return fmt.Sprintf("Nobody could be told: %v.", err)
	}
	if !found {
		return ""
	}
	var notes []string
	if run.LeadAddress != "" {
		sent, err := g.tellCrunchLead(ctx, workspace, run, crunchAnswered(ids))
		switch {
		case err != nil:
			notes = append(notes, fmt.Sprintf("The lead could not be told: %v.", err))
		case sent.Held != "":
			notes = append(notes, "The lead has an unread message, so it was not told.")
		}
	}
	if run.Flags.FullAgents {
		notes = append(notes, g.tellCrunchAgents(ctx, workspace, run, ids)...)
	}
	return strings.Join(notes, " ")
}

// tellCrunchAgents tells the agent of each answered Issue, and returns a sentence for each it could not.
func (g *Gateway) tellCrunchAgents(ctx context.Context, workspace string, run model.CrunchRun, ids []string) (notes []string) {
	var entries []model.AgentEntry
	state, err := g.stateDir()
	if err == nil {
		entries, err = ReadAgents(filepath.Join(state, AgentsFile))
	}
	if err != nil {
		return []string{fmt.Sprintf("The agents could not be told: %v.", err)}
	}
	for _, id := range ids {
		q := run.Question(id)
		if q == nil {
			continue
		}
		t := run.Issue(q.IssueUID)
		if t == nil || t.Block == "" || !t.Stage.Held() {
			continue
		}
		i := slices.IndexFunc(entries, func(e model.AgentEntry) bool { return e.Block == t.Block && e.IssueUID == t.UID })
		if i < 0 {
			continue
		}
		var sent model.AgentMessageSent
		err := g.onCrunchDaemon(ctx, workspace, func(ctx context.Context, c *Client) (err error) {
			sent, err = c.SendAgentMessage(ctx, model.SendAgentMessage{ProjectID: run.ProjectID, UID: t.UID, Actor: run.Actor, Address: entries[i].Address,
				// The lead starts the work again: the run may be paused, or another Issue may be in the same files.
				Message: fmt.Sprintf("Question %s is answered: the answer is a comment on your Issue. Do not go on until your lead tells you to.", id)})
			return err
		})
		switch {
		case err != nil:
			notes = append(notes, fmt.Sprintf("The agent on %s could not be told: %v.", t.Ref, err))
		case sent.Held != "":
			notes = append(notes, fmt.Sprintf("The agent on %s has an unread message, so it was not told.", t.Ref))
		}
	}
	return notes
}

// loadCrunch reads the records without writing, and the outlook of the run of cmd.ProjectID, or its earlier runs without one. An outlook that cannot be read is
// left out: the Page then says what the record knows.
func (g *Gateway) loadCrunch(ctx context.Context, cmd model.LoadCrunch) model.CrunchLoaded {
	var out model.CrunchLoaded
	file, err := g.crunchRunsPath()
	if err != nil {
		out.Err = err
		return out
	}
	runs, err := ReadCrunchRuns(file)
	out.Runs, out.Err = append([]model.CrunchRun{}, runs...), err
	if err != nil || cmd.ProjectID == 0 {
		return out
	}
	daemon, _ := g.CurrentDaemon(ctx, cmd.Workspace)
	run, found := crunchRunOf(runs, cmd.ProjectID, daemon)
	if !found {
		out.EarlierOf = cmd.ProjectID
		out.EarlierErr = g.onCrunchDaemon(ctx, cmd.Workspace, func(ctx context.Context, c *Client) (err error) {
			out.Earlier, err = c.earlierCrunchRuns(ctx, cmd.ProjectID)
			return err
		})
		return out
	}
	if issues, err := g.crunchIssues(ctx, run); err == nil {
		out.Outlooks = map[string]model.CrunchOutlook{run.IssueUID: model.OutlookOfCrunch(run, issues)}
	}
	return out
}

// earlierCrunchShown is how many ended runs the Page lists.
const earlierCrunchShown = 10

// earlierCrunchRuns reads the last ended runs of the Project, the last one first. One without the run's own progress on it, such as
// a start that was undone, is left out.
func (c *Client) earlierCrunchRuns(ctx context.Context, projectID int64) ([]model.CrunchEarlier, error) {
	closed, newest, limit := gen.ListIssuesQueryStatusClosed, gen.ListIssuesQuerySortCreated, int64(50)
	page, err := c.ListIssuesWithResponse(ctx, &gen.ListIssuesRequestOptions{PathParams: &gen.ListIssuesPath{ProjectID: projectID},
		Query: &gen.ListIssuesQuery{Status: &closed, Sort: &newest, Limit: &limit, Label: []string{crunchRunLabel}}})
	if err != nil {
		return nil, daemonError(err)
	}
	var earlier []model.CrunchEarlier
	for _, issue := range page.JSON200.Issues {
		raw, err := json.Marshal(issue.Metadata[crunchRunKey])
		if err != nil {
			continue
		}
		var said struct {
			State  model.CrunchState         `json:"state"`
			Flags  model.CrunchFlags         `json:"flags"`
			Issues map[model.CrunchStage]int `json:"issues"`
		}
		if json.Unmarshal(raw, &said) != nil || said.State != crunchEndedState {
			continue
		}
		run := model.CrunchEarlier{UID: issue.UID, Ref: issue.QualifiedID, Flags: said.Flags, Issues: said.Issues}
		if issue.ClosedAt != nil {
			run.Ended = *issue.ClosedAt
		}
		earlier = append(earlier, run)
	}
	slices.SortStableFunc(earlier, func(a, b model.CrunchEarlier) int { return b.Ended.Compare(a.Ended) })
	return earlier[:min(len(earlier), earlierCrunchShown)], nil
}

// crunchAttentionMessage is the request of an Issue with a waiting question. It never changes, so that the run knows its own.
const crunchAttentionMessage = "Crunch has a question for you about this Issue: answer it on the Crunch page, or in the lead's form."

// crunchAttention keeps one Attention request on each Issue of the run that has a waiting question, and none once the run is over.
// A request someone else wrote is neither replaced nor cleared.
func (g *Gateway) crunchAttention(ctx context.Context, file, runUID string, over bool) error {
	run, found, err := findCrunchRun(file, runUID)
	if err != nil || !found {
		return err
	}
	var open []string
	if !over {
		for _, q := range run.Questions {
			if q.State == model.CrunchWaiting && !slices.Contains(open, q.IssueUID) {
				open = append(open, q.IssueUID)
			}
		}
	}
	var drop []model.CrunchRaise
	for _, r := range run.Raised {
		if !slices.Contains(open, r.IssueUID) {
			drop = append(drop, r)
		}
	}
	// A request the person marked handled is raised again only for a question asked since.
	latest := map[string]string{}
	for _, q := range run.Questions {
		latest[q.IssueUID] = q.ID
	}
	add := slices.DeleteFunc(open, func(uid string) bool {
		return slices.ContainsFunc(run.Raised, func(r model.CrunchRaise) bool { return r.IssueUID == uid && r.Question == latest[uid] })
	})
	// An address kata would refuse writes nothing.
	address, addressErr := model.NormalizeRecipient(cmp.Or(run.Inbox, run.Actor))
	if addressErr != nil {
		add = nil
	}
	if len(add)+len(drop) == 0 {
		return nil
	}
	return g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		// A request kata refuses for good must not keep the others, or the rest of the drive, from going on.
		var failed []error
		for _, r := range drop {
			err := c.ClearAgentAttention(ctx, model.ClearAgentAttention{ProjectID: run.ProjectID, UID: r.IssueUID, Actor: run.Actor,
				Address: r.Address, From: r.From, Messages: []string{crunchAttentionMessage}})
			if err == nil {
				_, err = UpdateCrunchRun(file, runUID, func(next *model.CrunchRun) error {
					next.Raised = slices.DeleteFunc(next.Raised, func(have model.CrunchRaise) bool { return have == r })
					return nil
				})
			}
			if err != nil {
				failed = append(failed, err)
			}
		}
		for _, uid := range add {
			sent, err := c.SendAgentMessage(ctx, model.SendAgentMessage{ProjectID: run.ProjectID, UID: uid, Actor: run.Actor, Address: address, Message: crunchAttentionMessage})
			if err != nil {
				failed = append(failed, err)
				continue
			}
			key := model.NotificationKey(address)
			raw := sent.Held
			if raw == "" {
				if raw, _, err = c.readSlot(ctx, run.ProjectID, uid, key); err != nil {
					failed = append(failed, err)
					continue
				}
			}
			slot, err := model.ReadNotificationSlot(key, raw)
			// The address holds someone else's request, which already asks for the person.
			if err != nil || slot.Message != crunchAttentionMessage {
				continue
			}
			raise := model.CrunchRaise{IssueUID: uid, Address: address, From: slot.From, Question: latest[uid]}
			if err := saveCrunchRaise(ctx, c, file, run, raise); err != nil {
				failed = append(failed, err)
			}
		}
		return errors.Join(failed...)
	})
}

// saveCrunchRaise records a request that was just written. A run that ended meanwhile could not clear it, so it is cleared here.
func saveCrunchRaise(ctx context.Context, c *Client, file string, run model.CrunchRun, raise model.CrunchRaise) error {
	_, err := UpdateCrunchRun(file, run.IssueUID, func(next *model.CrunchRun) error {
		next.Raised = append(slices.DeleteFunc(next.Raised, func(have model.CrunchRaise) bool { return have.IssueUID == raise.IssueUID }), raise)
		return nil
	})
	if !errors.Is(err, ErrNoCrunchRun) {
		return err
	}
	return c.ClearAgentAttention(ctx, model.ClearAgentAttention{ProjectID: run.ProjectID, UID: raise.IssueUID, Actor: run.Actor,
		Address: raise.Address, From: raise.From, Messages: []string{crunchAttentionMessage}})
}
