package data

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// settleCrunchAnswer answers the question id of a run, for the lead's `answer` and the Crunch Page alike. The record takes it
// first, so that of two answers only the first is written on the Issue and the second is told what that one was; a comment that
// cannot be written puts the question back.
func (g *Gateway) settleCrunchAnswer(ctx context.Context, file, workspace, runUID, id, text string) (model.CrunchQuestion, model.CrunchRun, error) {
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
		return r.Answer(id, text)
	})
	if err != nil {
		return model.CrunchQuestion{}, run, err
	}
	q := *run.Question(id)
	err = g.onCrunchDaemon(ctx, workspace, func(ctx context.Context, c *Client) error {
		_, err := c.CommentCrunch(ctx, q.IssueUID, run.Actor, model.CrunchAnswerComment(q))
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
	out := model.CrunchSettled{Connection: cmd.Connection, Kind: cmd.Kind}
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
		// A request is cleared for a question that was given up.
		_ = g.crunchAttention(ctx, file, cmd.RunUID, false)
		return []string{cmd.QuestionID}, "", nil
	case model.CrunchAnswerText:
		if _, _, err := g.settleCrunchAnswer(ctx, file, workspace, cmd.RunUID, cmd.QuestionID, strings.TrimSpace(cmd.Text)); err != nil {
			if errors.Is(err, ErrNoCrunchRun) {
				err = errCrunchEnded
			}
			return nil, "", err
		}
		ids = []string{cmd.QuestionID}
	case model.CrunchAnswerRecommend:
		for _, q := range run.Questions {
			text := strings.TrimSpace(q.Recommendation)
			if q.State != model.CrunchWaiting || q.PutOff || text == "" {
				continue
			}
			_, _, err = g.settleCrunchAnswer(ctx, file, workspace, cmd.RunUID, q.ID, text)
			// One settled meanwhile is left as it was settled.
			if _, refused := errors.AsType[*model.CrunchMoveError](err); refused {
				err = nil
				continue
			}
			if err != nil {
				break
			}
			ids = append(ids, q.ID)
		}
		if errors.Is(err, ErrNoCrunchRun) {
			err = errCrunchEnded
		}
		if len(ids) == 0 {
			return nil, "", cmp.Or(err, errors.New("no question was left to take"))
		}
		if err != nil {
			note, err = fmt.Sprintf("The others could not be answered: %v.", err), nil
		}
	default:
		return nil, "", fmt.Errorf("unknown answer %q", cmd.Kind)
	}
	if told := g.tellCrunchAnswered(ctx, file, workspace, cmd.RunUID, ids); told != nil {
		note = strings.TrimSpace(note + " " + fmt.Sprintf("The lead could not be told: %v.", told))
	}
	return ids, note, nil
}

var errCrunchEnded = errors.New("the Crunch run has ended")

// tellCrunchAnswered clears the requests of what is settled and tells the lead which questions to go on with, and in a run with
// full agents the agent of each answered Issue too.
func (g *Gateway) tellCrunchAnswered(ctx context.Context, file, workspace, runUID string, ids []string) error {
	// The next drive clears what this cannot.
	_ = g.crunchAttention(ctx, file, runUID, false)
	run, found, err := findCrunchRun(file, runUID)
	if err != nil || !found || run.LeadAddress == "" {
		return err
	}
	_, err = g.tellCrunchLead(ctx, workspace, run, fmt.Sprintf("Answered on the Crunch page: %s. Run `%s next` and go on.", strings.Join(ids, ", "), crunchLeadCmd))
	if err != nil || !run.Flags.FullAgents {
		return err
	}
	state, err := g.stateDir()
	if err != nil {
		return err
	}
	entries, err := ReadAgents(filepath.Join(state, AgentsFile))
	if err != nil {
		return err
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
		if err := g.onCrunchDaemon(ctx, workspace, func(ctx context.Context, c *Client) error {
			_, err := c.SendAgentMessage(ctx, model.SendAgentMessage{ProjectID: run.ProjectID, UID: t.UID, Actor: run.Actor, Address: entries[i].Address,
				Message: fmt.Sprintf("Question %s is answered: the answer is a comment on your Issue.", id)})
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// loadCrunch reads the records without writing, and the outlook of the run of cmd.ProjectID. An outlook that cannot be read is
// left out: the Page then says what the record knows.
func (g *Gateway) loadCrunch(ctx context.Context, cmd model.LoadCrunch) model.CrunchLoaded {
	out := model.CrunchLoaded{Connection: cmd.Connection}
	file, err := g.crunchRunsPath()
	if err != nil {
		out.Err = err
		return out
	}
	runs, err := ReadCrunchRuns(file)
	out.Runs, out.Err = append([]model.CrunchRun{}, runs...), err
	if err != nil || cmd.ProjectID == 0 || len(runs) == 0 {
		return out
	}
	daemon, _ := g.CurrentDaemon(ctx, cmd.Workspace)
	run, found := crunchRunOf(runs, cmd.ProjectID, daemon)
	if !found {
		return out
	}
	if issues, err := g.crunchIssues(ctx, run); err == nil {
		out.Outlooks = map[string]model.CrunchOutlook{run.IssueUID: model.OutlookOfCrunch(run, issues)}
	}
	return out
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
	add := slices.DeleteFunc(open, func(uid string) bool {
		return slices.ContainsFunc(run.Raised, func(r model.CrunchRaise) bool { return r.IssueUID == uid })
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
		for _, r := range drop {
			if err := c.ClearAgentAttention(ctx, model.ClearAgentAttention{ProjectID: run.ProjectID, UID: r.IssueUID, Actor: run.Actor,
				Address: r.Address, From: r.From, Messages: []string{crunchAttentionMessage}}); err != nil {
				return err
			}
			if _, err := UpdateCrunchRun(file, runUID, func(next *model.CrunchRun) error {
				next.Raised = slices.DeleteFunc(next.Raised, func(have model.CrunchRaise) bool { return have == r })
				return nil
			}); err != nil {
				return err
			}
		}
		for _, uid := range add {
			sent, err := c.SendAgentMessage(ctx, model.SendAgentMessage{ProjectID: run.ProjectID, UID: uid, Actor: run.Actor, Address: address, Message: crunchAttentionMessage})
			if err != nil {
				return err
			}
			key := model.NotificationKey(address)
			raw := sent.Held
			if raw == "" {
				if raw, _, err = c.readSlot(ctx, run.ProjectID, uid, key); err != nil {
					return err
				}
			}
			slot, err := model.ReadNotificationSlot(key, raw)
			// The address holds someone else's request, which already asks for the person.
			if err != nil || slot.Message != crunchAttentionMessage {
				continue
			}
			if _, err := UpdateCrunchRun(file, runUID, func(next *model.CrunchRun) error {
				if slices.ContainsFunc(next.Raised, func(have model.CrunchRaise) bool { return have.IssueUID == uid }) {
					return errCrunchUnchanged
				}
				next.Raised = append(next.Raised, model.CrunchRaise{IssueUID: uid, Address: address, From: slot.From})
				return nil
			}); err != nil && !errors.Is(err, errCrunchUnchanged) {
				return err
			}
		}
		return nil
	})
}
