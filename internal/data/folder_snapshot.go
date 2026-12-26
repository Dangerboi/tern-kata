package data

import (
	"context"
	"slices"

	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

// bindFolders reads each folder's Binding. It asks no daemon.
func bindFolders(folders []string) (bindings []model.FolderBinding, projects []string) {
	for _, folder := range folders {
		binding := model.FolderBinding{Folder: folder}
		name, _, err := ResolveBinding(folder)
		switch {
		case err != nil:
			binding.Err = err.Error()
		case name == "":
			binding.Unbound = true
		default:
			binding.Project = name
			if !slices.Contains(projects, name) {
				projects = append(projects, name)
			}
		}
		bindings = append(bindings, binding)
	}
	return bindings, projects
}

// snapshotAgents is the running agents of agents.json that have a prompt file. A file that cannot be read says nothing about the
// folders, so it leaves the list empty rather than failing the snapshot.
func (g *Gateway) snapshotAgents() []model.SnapshotAgent {
	running, err := g.ReadRunningAgents()
	if err != nil {
		return nil
	}
	var agents []model.SnapshotAgent
	for _, a := range running {
		if a.PromptFile != "" {
			agents = append(agents, model.SnapshotAgent{PromptFile: a.PromptFile, IssueRef: a.IssueRef, Block: a.Block})
		}
	}
	return agents
}

// readFolderSnapshot answers model.ReadFolderSnapshot: the Bindings of cmd.Folders, then the ready Issues of the Projects they
// name from one daemon. A snapshot of folders with no readable Binding is answered without asking a daemon.
func readFolderSnapshot(g *Gateway, ctx context.Context, cmd model.ReadFolderSnapshot) model.Msg {
	snap := model.FolderSnapshot{Agents: g.snapshotAgents()}
	snap.HostID, _ = g.thisHostID() // unread: the host's state is pushed with no id, as a host before ids was
	var names []string
	snap.Folders, names = bindFolders(cmd.Folders)
	if len(names) == 0 {
		return model.FolderSnapshotRead{Snapshot: snap}
	}
	return answer(g, ctx, cmd.Workspace, func(err error) model.Msg { return model.FolderSnapshotRead{Err: err} },
		func(ctx context.Context, c *Client) (model.FolderSnapshotRead, error) {
			projects, err := c.readyOfProjects(ctx, names)
			snap.Projects = projects
			return model.FolderSnapshotRead{Snapshot: snap}, err
		})
}

// readyOfProjects reads the ready Issues of the Projects called names, in that order. A name the daemon does not list is a
// Project with OnDaemon false.
func (c *Client) readyOfProjects(ctx context.Context, names []string) ([]model.ProjectReady, error) {
	listed, err := c.ListProjectsWithResponse(ctx, &g.ListProjectsRequestOptions{})
	if err != nil {
		return nil, daemonError(err)
	}
	ids := map[string]int64{}
	for _, p := range listed.JSON200.Projects {
		ids[p.Name] = p.ID
	}
	var projects []model.ProjectReady
	for _, name := range names {
		project := model.ProjectReady{Project: name}
		id, ok := ids[name]
		if !ok {
			projects = append(projects, project)
			continue
		}
		project.OnDaemon = true
		byPriority := g.Priority
		ready, err := c.ReadyIssuesWithResponse(ctx, &g.ReadyIssuesRequestOptions{
			PathParams: &g.ReadyIssuesPath{ProjectID: id}, Query: &g.ReadyIssuesQuery{Sort: &byPriority}})
		if err != nil {
			return nil, daemonError(err)
		}
		issues := ready.JSON200.Issues
		project.ReadyTotal = len(issues)
		for _, issue := range issues[:min(len(issues), model.SnapshotReadyCap)] {
			project.Ready = append(project.Ready, model.ReadyIssue{ShortID: issue.ShortID, Title: issue.Title, Priority: issue.Priority})
		}
		projects = append(projects, project)
	}
	return projects, nil
}
