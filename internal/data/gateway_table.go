package data

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

// The Daemon gateway's command table declares, per command type, how the gateway handles it: the handler and the named
// steps that run after it. Run looks the declaration up and runs it; it never switches on a command's type. A command with
// no declaration fails with a message naming its type.

type kind int

const (
	answersOnce kind = iota
	longLived
)

type afterStep struct {
	name string
	run  func(g *Gateway, ctx context.Context, cmd model.Cmd, result model.Msg) model.Msg
}

type declaration struct {
	kind   kind
	after  []afterStep
	handle func(g *Gateway, ctx context.Context, cmd model.Cmd) model.Msg
	stream func(g *Gateway, ctx context.Context, cmd model.Cmd, messages chan<- model.Msg)
}

var (
	readDefaultFilterAfter = afterStep{"read the Default filter", func(g *Gateway, _ context.Context, _ model.Cmd, result model.Msg) model.Msg {
		if loaded, ok := result.(model.ProjectLoaded); ok && loaded.Project.UID != "" {
			loaded.Default, loaded.DefaultErr = g.loadFilters(loaded.Project.UID)
			return loaded
		}
		return result
	}}
)

var commands = map[reflect.Type]declaration{}

// local declares a command the gateway answers without the daemon, or with a handler of its own. Method expressions
// of Gateway fit it as they are.
func local[C model.Cmd, R model.Msg](handle func(g *Gateway, ctx context.Context, cmd C) R, after ...afterStep) {
	commands[reflect.TypeFor[C]()] = declaration{kind: answersOnce, after: after,
		handle: func(g *Gateway, ctx context.Context, cmd model.Cmd) model.Msg { return handle(g, ctx, cmd.(C)) }}
}

func withoutCtx[C model.Cmd, R model.Msg](handle func(*Gateway, C) R) func(*Gateway, context.Context, C) R {
	return func(g *Gateway, _ context.Context, cmd C) R { return handle(g, cmd) }
}

func longLivedCommand[C model.Cmd](stream func(g *Gateway, ctx context.Context, cmd C, messages chan<- model.Msg)) {
	commands[reflect.TypeFor[C]()] = declaration{kind: longLived,
		stream: func(g *Gateway, ctx context.Context, cmd model.Cmd, messages chan<- model.Msg) {
			stream(g, ctx, cmd.(C), messages)
		}}
}

// answer runs fn against the daemon for workspace and returns its result; the failure of the call is what fail makes of
// its error. When no daemon is found the command still gets its declared failure. A failed call has no result to show,
// so fn may return its result and its error together.
func answer[R model.Msg](g *Gateway, ctx context.Context, workspace string, fail func(error) model.Msg, fn func(context.Context, *Client) (R, error)) model.Msg {
	return answerWithin(g, ctx, workspace, g.callBudget, fail, fn)
}

// answerWithin is answer with its own budget for the call; zero leaves it to ctx alone.
func answerWithin[R model.Msg](g *Gateway, ctx context.Context, workspace string, budget time.Duration, fail func(error) model.Msg, fn func(context.Context, *Client) (R, error)) model.Msg {
	result, err := callAsWithin(g, ctx, workspace, budget, fn)
	if err != nil {
		return fail(err)
	}
	return result
}

// workspaceOf reads the Workspace field every daemon command carries: the folder its daemon is found from. A command
// type without a string Workspace field fails when it is declared, not when it first runs.
func workspaceOf[C model.Cmd]() func(C) string {
	field, ok := reflect.TypeFor[C]().FieldByName("Workspace")
	if !ok || field.Type.Kind() != reflect.String {
		panic(fmt.Sprintf("data: %T has no string Workspace field", *new(C)))
	}
	return func(cmd C) string { return reflect.ValueOf(cmd).FieldByIndex(field.Index).String() }
}

// daemonHandler is the handler of a command that calls the daemon: the call against the client, and the failure its
// error becomes. The call and the failure both read the command, so a result and its failure share a shape.
func daemonHandler[C model.Cmd, R model.Msg](
	call func(c *Client, ctx context.Context, cmd C) (R, error),
	fail func(cmd C, err error) model.Msg,
) func(*Gateway, context.Context, C) model.Msg {
	workspace := workspaceOf[C]()
	return func(g *Gateway, ctx context.Context, cmd C) model.Msg {
		return answer(g, ctx, workspace(cmd), func(err error) model.Msg { return fail(cmd, err) },
			func(ctx context.Context, c *Client) (R, error) { return call(c, ctx, cmd) })
	}
}

func daemonCall[C model.Cmd, R model.Msg](
	call func(c *Client, ctx context.Context, cmd C) (R, error),
	fail func(cmd C, err error) model.Msg,
	after ...afterStep,
) {
	local(daemonHandler(call, fail), after...)
}

// connectionOf reads the Connection field every write that asks on a daemon connection carries. A command type without an int
// Connection field fails when it is declared, not when it first runs.
func connectionOf[C model.Cmd]() func(C) int {
	field, ok := reflect.TypeFor[C]().FieldByName("Connection")
	if !ok || field.Type.Kind() != reflect.Int {
		panic(fmt.Sprintf("data: %T has no int Connection field", *new(C)))
	}
	return func(cmd C) int { return int(reflect.ValueOf(cmd).FieldByIndex(field.Index).Int()) }
}

// withConnection is ctx naming the daemon connection a write was asked on. The Gateway refuses it, where it hands out the client,
// once another daemon is installed.
func withConnection(ctx context.Context, connection int) context.Context {
	return context.WithValue(ctx, connectionKey{}, connection)
}

// notSent says err is the Gateway's refusal of a write asked on a daemon connection that is no longer the installed one.
func notSent(err error) bool { return errors.Is(err, errStaleConnection) }

// stamped is a write's answer carrying the connection it was asked on, and NotSent when its Err is the Gateway's refusal (see
// notSent). The model drops an answer from an older connection, so every answer of a write carries the number, the successful
// ones too. An answer type without a Connection field fails loudly instead of being dropped without a word.
func stamped(msg model.Msg, connection int) model.Msg {
	v := reflect.ValueOf(msg)
	if !v.IsValid() || v.Kind() != reflect.Struct || !v.FieldByName("Connection").IsValid() {
		return model.Failed{Err: fmt.Errorf("tern-kata: %T carries no Connection", msg)}
	}
	answer := reflect.New(v.Type()).Elem()
	answer.Set(v)
	answer.FieldByName("Connection").SetInt(int64(connection))
	if failure := v.FieldByName("Err"); failure.IsValid() {
		if refused, ok := failure.Interface().(error); ok && notSent(refused) {
			if flag := answer.FieldByName("NotSent"); flag.IsValid() {
				flag.SetBool(true)
			}
		}
	}
	return answer.Interface().(model.Msg)
}

// write declares a write that carries the daemon connection it was asked on (its Connection field) and answers with its own
// handler. It is not sent when that connection is no longer the Gateway's: the Issue it names is the old daemon's, not the new
// one's, and a replica shares Issue uids with its hub. The Gateway checks that where it hands out the client, and the answer, of
// whatever type, carries the connection and, for a refusal, NotSent.
func write[C model.Cmd](handle func(g *Gateway, ctx context.Context, cmd C) model.Msg, after ...afterStep) {
	connection := connectionOf[C]()
	local(func(g *Gateway, ctx context.Context, cmd C) model.Msg {
		return stamped(handle(g, withConnection(ctx, connection(cmd)), cmd), connection(cmd))
	}, after...)
}

// writeCall is daemonCall for a write that carries the daemon connection it was asked on (see write). fail turns an error into
// the answer's failure form; a refusal passes through it like any other error.
func writeCall[C model.Cmd, R model.Msg](
	call func(c *Client, ctx context.Context, cmd C) (R, error),
	fail func(cmd C, err error) model.Msg,
	after ...afterStep,
) {
	write(daemonHandler(call, fail), after...)
}

// hostCall declares a daemon call that needs this machine's Host id, read where the state folder is. A failure to read it is
// the command's failure, before any call.
func hostCall[C model.Cmd, R model.Msg](
	call func(c *Client, ctx context.Context, hostID string, cmd C) (R, error),
	fail func(cmd C, err error) model.Msg,
) {
	workspace := workspaceOf[C]()
	local(func(g *Gateway, ctx context.Context, cmd C) model.Msg {
		failed := func(err error) model.Msg { return fail(cmd, err) }
		state, err := g.stateDir()
		if err != nil {
			return failed(err)
		}
		hostID, err := ReadHostID(state)
		if err != nil {
			return failed(err)
		}
		return answer(g, ctx, workspace(cmd), failed, func(ctx context.Context, c *Client) (R, error) {
			return call(c, ctx, hostID, cmd)
		})
	})
}

// recorded is the result of a write that records itself in the Undo history. When the write failed, the failure travels
// with the result only if landed says a change reached the Issue (or may have); otherwise the error alone fails the command,
// and a retry is safe.
func recorded[R model.Msg](err error, landed bool, result R) (R, error) {
	if err != nil && !landed {
		var none R
		return none, err
	}
	return result, nil
}

func init() {
	longLivedCommand((*Gateway).stream)
	longLivedCommand((*Gateway).wake)

	local(withoutCtx((*Gateway).saveFilters))
	local(withoutCtx((*Gateway).loadSeen))
	local(withoutCtx((*Gateway).saveSeen))
	local(func(g *Gateway, _ context.Context, _ model.LoadViews) model.Msg { return g.readViews() })
	local(withoutCtx((*Gateway).writeView))
	local(withoutCtx((*Gateway).removeView))
	local(withoutCtx((*Gateway).loadWorkerPickers))
	local((*Gateway).readWorkflowText)
	local((*Gateway).loadWorker)
	local(withoutCtx((*Gateway).loadWorkerSetup))
	local(withoutCtx((*Gateway).saveWorkerSetup))
	local(withoutCtx((*Gateway).saveWorkerEdit))
	local((*Gateway).stopWorker)
	local(withoutCtx((*Gateway).saveAgentConfig))
	local((*Gateway).setWorkerSupervision)
	local((*Gateway).loadLocalRun)
	local((*Gateway).runJobNow)
	local((*Gateway).resumeJob)
	local(func(g *Gateway, ctx context.Context, cmd model.ResumeLocalRun) model.Msg {
		return g.moveRun(ctx, worker.OpResume, cmd.UID, cmd.Toast)
	})
	local(func(g *Gateway, ctx context.Context, cmd model.AbandonLocalRun) model.Msg {
		return g.moveRun(ctx, worker.OpAbandon, cmd.UID, cmd.Toast)
	})
	local((*Gateway).openRunSession)

	// An agent or team belongs to the daemon it is started on, and what a start writes (its record, its branch) goes there: a start asked
	// on a connection the Pane has left is refused, rolled back when it had started.
	write(func(g *Gateway, ctx context.Context, cmd model.StartAgent) model.Msg { return g.startAgent(ctx, cmd) })
	write(func(g *Gateway, ctx context.Context, cmd model.StartTeam) model.Msg { return g.startTeam(ctx, cmd) })
	write(func(g *Gateway, ctx context.Context, cmd model.DriveTeams) model.Msg { return g.driveTeams(ctx, cmd) })
	// The answers of a Crunch command carry no connection, so these pin theirs without stamping it: a start or a drive asked on a
	// connection the Pane has left writes nothing.
	local(func(g *Gateway, ctx context.Context, cmd model.StartCrunch) model.Msg {
		out := g.startCrunch(withConnection(ctx, cmd.Connection), cmd)
		out.Connection = cmd.Connection
		return out
	})
	local(func(g *Gateway, ctx context.Context, cmd model.DriveCrunch) model.Msg {
		return g.driveCrunch(withConnection(ctx, cmd.Connection), cmd)
	})
	local((*Gateway).setCrunchState)
	local(func(g *Gateway, ctx context.Context, cmd model.AnswerCrunch) model.Msg {
		return g.answerCrunch(withConnection(ctx, cmd.Connection), cmd)
	})
	local(func(g *Gateway, ctx context.Context, cmd model.LoadCrunch) model.Msg {
		return g.loadCrunch(withConnection(ctx, cmd.Connection), cmd)
	})
	local((*Gateway).previewCrunch)
	local((*Gateway).crunchLead)
	write((*Gateway).reconcileAgentsOnSwitch)
	write(func(g *Gateway, ctx context.Context, cmd model.ReadDaemonUID) model.Msg {
		uid, _, err := g.daemonOf(ctx, cmd.Workspace)
		if err != nil {
			return model.DaemonUIDRead{}
		}
		return model.DaemonUIDRead{UID: uid}
	})
	local((*Gateway).holdAgentClears)
	local((*Gateway).confirmExits)
	local(withoutCtx((*Gateway).setTeamPaused))
	local((*Gateway).refreshAgents)
	local((*Gateway).readAgentSessions)
	local((*Gateway).readIssueWorktree)
	local((*Gateway).removeIssueWorktree)
	local((*Gateway).waitAgentSessions)
	local((*Gateway).waitToast)
	local((*Gateway).waitAttention)
	local((*Gateway).openAgent)
	local(withoutCtx((*Gateway).setAgentOpenFlag))
	local((*Gateway).sendAgentBack)
	writeCall(
		func(c *Client, ctx context.Context, cmd model.HandOffAgent) (model.AgentHandedOff, error) {
			return model.AgentHandedOff{UID: cmd.UID}, c.HandOffAgent(ctx, cmd)
		},
		func(cmd model.HandOffAgent, err error) model.Msg { return model.AgentHandedOff{UID: cmd.UID, Err: err} })
	local((*Gateway).closeAgent)
	local((*Gateway).stopAgent)
	local((*Gateway).interruptAgent)
	local((*Gateway).focusAgent)
	local((*Gateway).pruneAgents)
	local(withoutCtx((*Gateway).saveAgentStates))

	writeCall(
		(*Client).CreateIssue,
		func(cmd model.CreateIssueCmd, err error) model.Msg {
			created := model.IssueCreated{Err: err}
			if cmd.Quick {
				created.Quick = quickRequest(cmd)
			}
			return created
		})

	daemonCall(
		(*Client).OpenIssue,
		func(cmd model.OpenIssue, err error) model.Msg { return model.IssueOpenFailed{Ref: cmd.Ref, Err: err} })

	// shortcut: any failure counts as no Issue until the query changes (retrying would loop while the daemon is down); the full-text query that follows reports it.
	daemonCall(
		func(c *Client, ctx context.Context, cmd model.LookupSearchID) (model.SearchIDLooked, error) {
			uid, err := c.ResolveIssue(ctx, cmd.ProjectID, cmd.ShortID)
			return model.SearchIDLooked{Request: cmd.Request, ShortID: cmd.ShortID, UID: uid}, err
		},
		func(cmd model.LookupSearchID, _ error) model.Msg {
			return model.SearchIDLooked{Request: cmd.Request, ShortID: cmd.ShortID}
		})

	daemonCall(
		(*Client).SearchIssues,
		func(cmd model.SearchByMeaning, err error) model.Msg {
			return model.SearchByMeaningDone{Request: cmd.Request, RankedAnswer: model.RankedAnswer{Query: cmd.Query}, Err: err}
		})

	writeCall(
		(*Client).SaveDraft,
		func(cmd model.SaveDraft, err error) model.Msg { return model.DraftFailed{UID: cmd.UID, Err: err} })

	writeCall(
		func(c *Client, ctx context.Context, cmd model.CloseIssueCmd) (model.CloseResultMsg, error) {
			rec, err := c.CloseRecorded(ctx, cmd)
			return recorded(err, rec.Unknown, model.CloseResultMsg{UID: cmd.UID, Err: err, Record: rec})
		},
		func(cmd model.CloseIssueCmd, err error) model.Msg {
			return model.CloseResultMsg{UID: cmd.UID, Err: err}
		})

	writeCall(
		(*Client).MoveBoardCard,
		func(cmd model.MoveBoardCardCmd, err error) model.Msg {
			return model.BoardCardMoved{UID: cmd.UID, Err: err}
		})

	writeCall(
		(*Client).MoveToProject,
		func(cmd model.MoveToProjectCmd, err error) model.Msg {
			return model.ProjectMoveAnswer{UID: cmd.UID, ToProjectUID: cmd.ToProjectUID, DryRun: cmd.DryRun, Err: err}
		})

	writeCall(
		func(c *Client, ctx context.Context, cmd model.CreateRecurrenceCmd) (model.RecurrenceResultMsg, error) {
			return model.RecurrenceResultMsg{UID: cmd.UID}, c.CreateRecurrence(ctx, cmd)
		},
		func(cmd model.CreateRecurrenceCmd, err error) model.Msg {
			return model.RecurrenceResultMsg{UID: cmd.UID, Err: err}
		})

	writeCall(
		func(c *Client, ctx context.Context, cmd model.ChangeRecurrenceCmd) (model.RecurrenceResultMsg, error) {
			changed, err := c.ChangeRecurrence(ctx, cmd)
			return model.RecurrenceResultMsg{UID: cmd.UID, Changed: changed}, err
		},
		func(cmd model.ChangeRecurrenceCmd, err error) model.Msg {
			return model.RecurrenceResultMsg{UID: cmd.UID, Err: err}
		})

	writeCall(
		func(c *Client, ctx context.Context, cmd model.StopRecurrenceCmd) (model.RecurrenceResultMsg, error) {
			changed, err := c.StopRecurrence(ctx, cmd)
			return model.RecurrenceResultMsg{UID: cmd.UID, Changed: changed}, err
		},
		func(cmd model.StopRecurrenceCmd, err error) model.Msg {
			return model.RecurrenceResultMsg{UID: cmd.UID, Err: err}
		})

	// The Host id tells the branches of agents on other hosts from this one's, so it is read where the state folder is.
	hostCall(
		(*Client).ReadAgentTarget,
		func(cmd model.LoadAgentTarget, err error) model.Msg {
			return model.AgentTarget{Ref: cmd.Ref, Err: err, Unreachable: DaemonUnreachable(err)}
		})

	daemonCall(
		(*Client).ReadRecurTarget,
		func(cmd model.LoadRecurTarget, err error) model.Msg { return model.RecurTarget{Ref: cmd.Ref, Err: err} })

	writeCall(
		func(c *Client, ctx context.Context, cmd model.ReopenIssueCmd) (model.CloseResultMsg, error) {
			rec, err := c.ReopenRecorded(ctx, cmd)
			return recorded(err, rec.Unknown, model.CloseResultMsg{UID: cmd.UID, Err: err, Record: rec, Reopen: true})
		},
		func(cmd model.ReopenIssueCmd, err error) model.Msg {
			return model.CloseResultMsg{UID: cmd.UID, Err: err, Reopen: true}
		})

	writeCall(
		func(c *Client, ctx context.Context, cmd model.WriteField) (model.FieldWritten, error) {
			rec, err := c.WriteFieldRecorded(ctx, cmd)
			return recorded(err, rec.Unknown, model.FieldWritten{UID: cmd.UID, Err: err, Record: rec})
		},
		func(cmd model.WriteField, err error) model.Msg { return model.FieldWritten{UID: cmd.UID, Err: err} })

	// An undo's answer carries its own failure: the Issue changed or it did not, and a retry could write twice.
	writeCall(
		func(c *Client, ctx context.Context, cmd model.UndoChange) (model.Msg, error) {
			return c.Undo(ctx, cmd), nil
		},
		func(cmd model.UndoChange, err error) model.Msg {
			return model.ChangeUndone{EntryID: cmd.Entry.ID, Result: model.UndoFailed, Err: err}
		})

	// A write has landed: the result and its error travel together, and nothing is retried.
	writeCall(
		func(c *Client, ctx context.Context, cmd model.SetDatesCmd) (model.DatesResultMsg, error) {
			rec, err := c.SetDatesRecorded(ctx, cmd)
			if err == nil || rec.Unknown {
				return model.DatesResultMsg{UID: cmd.UID, Err: err, Record: rec}, nil
			}
			return model.DatesResultMsg{UID: cmd.UID}, err
		},
		func(cmd model.SetDatesCmd, err error) model.Msg { return model.DatesResultMsg{UID: cmd.UID, Err: err} })

	writeCall(
		func(c *Client, ctx context.Context, cmd model.DeleteIssueCmd) (model.IssueDeleted, error) {
			rec, err := c.DeleteRecorded(ctx, cmd)
			return recorded(err, rec.Unknown, model.IssueDeleted{UID: cmd.UID, Err: err, Record: rec})
		},
		func(cmd model.DeleteIssueCmd, err error) model.Msg { return model.IssueDeleted{UID: cmd.UID, Err: err} })

	daemonCall(
		(*Client).LookupDeleted,
		func(cmd model.LookupDeleted, err error) model.Msg {
			return model.DeletedLooked{Ref: cmd.Typed, Err: err}
		})

	writeCall(
		(*Client).RestoreIssue,
		func(cmd model.RestoreIssueCmd, err error) model.Msg {
			return model.IssueRestored{UID: cmd.UID, Err: err}
		})

	// An upload takes as long as the file: ctx alone ends it.
	write(func(g *Gateway, ctx context.Context, cmd model.AttachFile) model.Msg {
		return answerWithin(g, ctx, cmd.Workspace, 0, func(err error) model.Msg { return model.FileAttached{UID: cmd.UID, Err: err} },
			func(ctx context.Context, c *Client) (model.FileAttached, error) { return c.AttachFile(ctx, cmd) })
	})

	writeCall(
		func(c *Client, ctx context.Context, cmd model.UnlinkAttachment) (model.AttachmentUnlinked, error) {
			return model.AttachmentUnlinked{UID: cmd.UID, Name: cmd.Name, FromQuestion: cmd.FromQuestion}, c.UnlinkAttachment(ctx, cmd)
		},
		func(cmd model.UnlinkAttachment, err error) model.Msg {
			return model.AttachmentUnlinked{UID: cmd.UID, Name: cmd.Name, FromQuestion: cmd.FromQuestion, Err: err}
		})

	local((*Gateway).openAttachment)

	local(func(g *Gateway, ctx context.Context, cmd model.MigrateAttachments) model.Msg {
		return answerWithin(g, ctx, cmd.Workspace, 0, func(err error) model.Msg { return model.AttachmentsMigrated{Err: err} },
			func(ctx context.Context, c *Client) (model.Msg, error) {
				return c.MigrateAttachments(ctx, g.host, cmd), nil
			})
	})

	daemonCall(
		(*Client).FieldLabels,
		func(cmd model.LoadFieldLabels, err error) model.Msg {
			return model.FieldLabelsLoaded{UID: cmd.UID, Err: err}
		})

	writeCall(
		func(c *Client, ctx context.Context, cmd model.CreateProject) (model.ProjectSaved, error) {
			project, err := c.CreateProject(ctx, cmd)
			return model.ProjectSaved{Project: project}, err
		},
		func(cmd model.CreateProject, err error) model.Msg { return model.ProjectSaved{Err: err} })

	writeCall(
		func(c *Client, ctx context.Context, cmd model.BindProject) (model.ProjectSaved, error) {
			project, err := c.BindProject(ctx, cmd)
			return model.ProjectSaved{Project: project}, err
		},
		func(cmd model.BindProject, err error) model.Msg { return model.ProjectSaved{Err: err} })

	daemonCall(
		func(c *Client, ctx context.Context, cmd model.LoadProject) (model.ProjectLoaded, error) {
			loaded, err := c.LoadProject(ctx, cmd.Workspace, cmd.Switched)
			loaded.Connection = cmd.Connection
			return loaded, err
		},
		func(cmd model.LoadProject, err error) model.Msg { return model.Failed{Err: err} },
		readDefaultFilterAfter)

	local((*Gateway).loadDaemons)
	local(withoutCtx((*Gateway).saveDaemon))
	local(withoutCtx((*Gateway).removeDaemon))
	local((*Gateway).switchDaemon)
	local((*Gateway).loadConfigFiles)
	local((*Gateway).loadDocbankProbe)
	local((*Gateway).switchDocbank)

	// A LoadEmbeddingsStatus waits out its poll pause first, as a LoadCredentials does.
	loadEmbeddings := daemonHandler(
		func(c *Client, ctx context.Context, cmd model.LoadEmbeddingsStatus) (model.EmbeddingsStatusLoaded, error) {
			loaded, err := c.EmbeddingsStatus(ctx, cmd)
			loaded.Request = cmd.Request
			return loaded, err
		},
		func(cmd model.LoadEmbeddingsStatus, err error) model.Msg {
			return model.EmbeddingsStatusLoaded{Request: cmd.Request, Err: err}
		})
	local(func(g *Gateway, ctx context.Context, cmd model.LoadEmbeddingsStatus) model.Msg {
		g.pause(ctx, cmd.After)
		return loadEmbeddings(g, ctx, cmd)
	})

	writeCall(
		(*Client).TurnOnEmbeddings,
		func(cmd model.TurnOnEmbeddings, err error) model.Msg { return model.EmbeddingsTurnedOn{Err: err} })

	local((*Gateway).restartKataDaemon)

	// The version check reads this machine's files and programs, then pings the daemon; each part it cannot read is left empty.
	local((*Gateway).checkVersions)

	local((*Gateway).showWhatsNew)

	daemonCall(
		func(c *Client, ctx context.Context, cmd model.LoadDetail) (model.DetailLoaded, error) {
			return c.ReadDetailWithLinkTitles(ctx, cmd.UID)
		},
		func(cmd model.LoadDetail, err error) model.Msg { return model.DetailFailed{UID: cmd.UID, Err: err} })

	daemonCall(
		(*Client).ListJobs,
		func(cmd model.LoadJobs, err error) model.Msg { return model.JobsLoaded{Request: cmd.Request, Err: err} })

	daemonCall(
		(*Client).ListRuns,
		func(cmd model.LoadRuns, err error) model.Msg {
			return model.RunsLoaded{Request: cmd.Request, Before: cmd.Before, Err: err}
		})

	daemonCall(
		(*Client).ExplainDispatch,
		func(cmd model.LoadDispatch, err error) model.Msg {
			return model.DispatchLoaded{Request: cmd.Request, JobUID: cmd.JobUID, Err: err}
		})

	daemonCall(
		(*Client).ReadRunStats,
		func(cmd model.LoadRunStats, err error) model.Msg {
			return model.RunStatsLoaded{Request: cmd.Request, Err: err}
		})

	daemonCall(
		(*Client).ReadAuthCapabilities,
		func(cmd model.LoadAuthCapabilities, err error) model.Msg {
			return model.AuthCapabilitiesLoaded{Request: cmd.Request, Account: cmd.Account, Err: err}
		})

	// A LoadCredentials waits out its refresh pause first. The wait checks the wall clock at least every wakePoll, so a
	// machine that slept through the pause refreshes soon after resuming.
	loadCredentials := daemonHandler(
		(*Client).ListCredentials,
		func(cmd model.LoadCredentials, err error) model.Msg {
			return model.CredentialsLoaded{Request: cmd.Request, Err: err}
		})
	local(func(g *Gateway, ctx context.Context, cmd model.LoadCredentials) model.Msg {
		g.pause(ctx, cmd.After)
		return loadCredentials(g, ctx, cmd)
	})

	writeCall(
		(*Client).CreateToken,
		func(cmd model.CreateTokenCmd, err error) model.Msg { return model.TokenCreated{Err: err} })

	// A revoke's answer carries its own failure: the token was revoked or it was not, and nothing is retried.
	writeCall(
		func(c *Client, ctx context.Context, cmd model.RevokeTokenCmd) (model.TokenRevoked, error) {
			_, err := c.RevokeToken(ctx, cmd.ID)
			return model.TokenRevoked{ID: cmd.ID, Err: err}, nil
		},
		func(cmd model.RevokeTokenCmd, err error) model.Msg { return model.TokenRevoked{ID: cmd.ID, Err: err} })

	daemonCall(
		(*Client).ReadFederation,
		func(cmd model.LoadFederation, err error) model.Msg {
			return model.FederationLoaded{Request: cmd.Request, Err: err}
		})

	writeCall(
		(*Client).LeaveFederation,
		func(cmd model.LeaveFederation, err error) model.Msg {
			return model.FederationLeft{Attempt: cmd.Attempt, Err: err}
		})

	daemonCall(
		(*Client).ListFederationHubs,
		func(cmd model.LoadFederationHubs, err error) model.Msg {
			return model.FederationHubsLoaded{Request: cmd.Request, Err: err}
		})

	daemonCall(
		(*Client).ReadFederationHubProjects,
		func(cmd model.LoadFederationHubProjects, err error) model.Msg {
			return model.FederationHubProjectsLoaded{Request: cmd.Request, Err: err}
		})

	daemonCall(
		(*Client).BrowseFederationHubs,
		func(cmd model.BrowseFederationHubs, err error) model.Msg {
			return model.FederationBrowsed{Request: cmd.Request, Err: err}
		})

	writeCall(
		(*Client).EnrollFederation,
		func(cmd model.EnrollFederation, err error) model.Msg {
			return model.FederationEnrolled{Attempt: cmd.Attempt, Err: err}
		})

	writeCall(
		(*Client).SetFederationSpokeName,
		func(cmd model.SetFederationSpokeName, err error) model.Msg {
			return model.FederationSpokeNamed{Attempt: cmd.Attempt, Hub: cmd.HubURL, Err: err}
		})

	daemonCall(
		(*Client).ShowRun,
		func(cmd model.ShowRun, err error) model.Msg { return model.RunShown{UID: cmd.UID, Err: err} })

	writeCall(
		(*Client).SaveJob,
		func(cmd model.SaveJobCmd, err error) model.Msg {
			op := model.JobReplaced
			if cmd.ExpectedEventUID == "" {
				op = model.JobCreated
			}
			return model.JobWritten{ProjectID: cmd.ProjectID, UID: cmd.UID, Op: op, Name: cmd.Name, Err: err}
		})

	daemonCall(
		(*Client).ValidateJob,
		func(cmd model.ValidateJob, err error) model.Msg {
			return model.JobValidated{UID: cmd.UID, Err: err}
		})

	writeCall(
		(*Client).ArchiveJob,
		func(cmd model.ArchiveJobCmd, err error) model.Msg {
			return model.JobWritten{ProjectID: cmd.ProjectID, UID: cmd.UID, Op: model.JobArchived, Err: err}
		})

	write((*Gateway).requestJobRun)
	write((*Gateway).requestRunCancel)

	writeCall(
		(*Client).ReapRun,
		func(cmd model.ReapRun, err error) model.Msg {
			return model.RunReaped{Token: cmd.Token, Err: err}
		})

	writeCall(
		(*Client).RestoreJob,
		func(cmd model.RestoreJobCmd, err error) model.Msg {
			return model.JobWritten{ProjectID: cmd.ProjectID, UID: cmd.UID, Op: model.JobRestored, Err: err}
		})

	daemonCall(
		func(c *Client, ctx context.Context, cmd model.LoadWorkflows) (model.WorkflowsLoaded, error) {
			workflows, err := c.ListWorkflows(ctx, cmd.ProjectID)
			return model.WorkflowsLoaded{ProjectUID: cmd.ProjectUID, Workflows: workflows}, err
		},
		func(cmd model.LoadWorkflows, err error) model.Msg {
			return model.WorkflowsLoaded{ProjectUID: cmd.ProjectUID, Err: err}
		},
		readWorkflowsAfter)

	daemonCall(
		func(c *Client, ctx context.Context, cmd model.LoadJobWorkflows) (model.JobWorkflowsLoaded, error) {
			workflows, err := c.ListWorkflows(ctx, cmd.ProjectID)
			return model.JobWorkflowsLoaded{ProjectID: cmd.ProjectID, Workflows: workflows}, err
		},
		func(cmd model.LoadJobWorkflows, err error) model.Msg {
			return model.JobWorkflowsLoaded{ProjectID: cmd.ProjectID, Err: err}
		})

	daemonCall(
		(*Client).ListAttention,
		func(cmd model.LoadAttention, err error) model.Msg {
			return model.AttentionLoaded{Request: cmd.Request, Err: err}
		})

	// A write has landed: the result and its error travel together, and nothing is retried.
	writeCall(
		(*Client).ClearAttention,
		func(cmd model.ClearAttention, err error) model.Msg {
			return model.AttentionCleared{UID: cmd.UID, Err: err}
		})

	write((*Gateway).raiseAgentAttention)

	// A read of an agent's Issue goes to the daemon the Pane asked it on: after a switch it is refused, not answered by another daemon.
	writeCall(
		(*Client).ReadAgentIssue,
		func(cmd model.ReadAgentIssue, err error) model.Msg {
			return model.AgentIssueRead{UID: cmd.UID, Err: err, Gone: gone(err)}
		})

	daemonCall(
		(*Client).ReadSweepComments,
		func(cmd model.ReadSweepComments, err error) model.Msg {
			return model.SweepCommentsRead{UID: cmd.UID, Address: cmd.Address, Err: err}
		})

	writeCall(
		func(c *Client, ctx context.Context, cmd model.ClearAgentAttention) (model.AgentAttentionWritten, error) {
			return model.AgentAttentionWritten{UID: cmd.UID, Clear: true}, c.ClearAgentAttention(ctx, cmd)
		},
		func(cmd model.ClearAgentAttention, err error) model.Msg {
			return model.AgentAttentionWritten{UID: cmd.UID, Clear: true, Err: err}
		})

	writeCall(
		(*Client).SendAgentMessage,
		func(cmd model.SendAgentMessage, err error) model.Msg {
			return model.AgentMessageSent{UID: cmd.UID, Address: cmd.Address, Err: err}
		})

	// An agent on another host is told by its record, so the Host id is read where the state folder is.
	hostCall(
		(*Client).ReadTeamKids,
		func(_ model.LoadTeamKids, err error) model.Msg { return model.TeamKidsLoaded{Err: err} })

	local(readFolderSnapshot)

	daemonCall(
		(*Client).ResolveComment,
		func(cmd model.ResolveComment, err error) model.Msg { return model.CommentResolved{Err: err} })

	// Records of this host's own id are left out, so the Host id is read where the state folder is.
	hostCall(
		(*Client).ReadRemoteAgents,
		func(_ model.LoadRemoteAgents, err error) model.Msg { return model.RemoteAgentsLoaded{Err: err} })

	// An exited agent run again gets back the record its exit removed.
	write(func(g *Gateway, ctx context.Context, cmd model.PublishAgentRecord) model.Msg {
		published := model.AgentRecordPublished{Entry: cmd.Entry}
		state, serr := g.stateDir()
		dirs, derr := g.workerDirs()
		file, ferr := g.agentsFile()
		if published.Err = errors.Join(serr, derr, ferr); published.Err == nil {
			var entries []model.AgentEntry
			if entries, published.Err = ReadAgents(file); published.Err != nil {
				return published
			}
			// The entry as it stands: an agent run in another shell since has another block and record.
			if i := slices.IndexFunc(entries, func(e model.AgentEntry) bool {
				return e.PromptFile == cmd.Entry.PromptFile && e.Block == cmd.Entry.Block
			}); i >= 0 {
				_, published.Err = g.publishAgent(ctx, cmd.Workspace, agentDirs{config: dirs.Config, state: state}, file, entries[i])
			}
		}
		return published
	})
	// An exited agent's record goes beside its address: nobody reads either again.
	write(func(g *Gateway, ctx context.Context, cmd model.ClearAgentAddress) model.Msg {
		cleared := model.AgentAddressCleared{UID: cmd.UID, Block: cmd.Block}
		return answer(g, ctx, cmd.Workspace, func(err error) model.Msg { cleared.Err = err; return cleared },
			func(ctx context.Context, c *Client) (model.AgentAddressCleared, error) {
				var clearErr error
				if cmd.Address != "" {
					clearErr = c.ClearAgentAddress(ctx, cmd)
				}
				return cleared, errors.Join(clearErr, g.removeAgentRecordOf(ctx, c, cmd.ProjectID, cmd.UID, cmd.Block))
			})
	})

	writeCall(
		func(c *Client, ctx context.Context, cmd model.ForgetAgentRecord) (model.AgentRecordForgotten, error) {
			return model.AgentRecordForgotten{Host: cmd.Host}, c.ForgetAgentRecord(ctx, cmd)
		},
		func(cmd model.ForgetAgentRecord, err error) model.Msg {
			return model.AgentRecordForgotten{Host: cmd.Host, Err: err}
		})

	writeCall(
		(*Client).SaveWorkflow,
		func(cmd model.SaveWorkflow, err error) model.Msg {
			return model.WorkflowWritten{ProjectUID: cmd.ProjectUID, Op: model.WorkflowOpSave, UID: cmd.UID, Name: cmd.Name, Err: err}
		},
		readWrittenWorkflowAfter)

	writeCall(
		(*Client).ArchiveWorkflow,
		func(cmd model.ArchiveWorkflow, err error) model.Msg {
			return model.WorkflowWritten{ProjectUID: cmd.ProjectUID, Op: model.WorkflowOpArchive, UID: cmd.UID, Name: cmd.Name, Err: err}
		},
		readWrittenWorkflowAfter)

	writeCall(
		(*Client).RestoreWorkflow,
		func(cmd model.RestoreWorkflow, err error) model.Msg {
			return model.WorkflowWritten{ProjectUID: cmd.ProjectUID, Op: model.WorkflowOpRestore, UID: cmd.UID, Name: cmd.Name, Err: err}
		},
		readWrittenWorkflowAfter)

	daemonCall(
		(*Client).ReadSnapshot,
		func(cmd model.ReadSnapshot, err error) model.Msg {
			return model.SnapshotFailed{Request: cmd.Request, Err: err}
		})
}

func declarationFor(cmd model.Cmd) declaration {
	if d, ok := commands[reflect.TypeOf(cmd)]; ok {
		return d
	}
	return declaration{kind: answersOnce, handle: func(_ *Gateway, _ context.Context, cmd model.Cmd) model.Msg {
		return model.Failed{Err: fmt.Errorf("tern-kata: unknown command %T", cmd)}
	}}
}
