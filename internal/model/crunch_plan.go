package model

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/program"
)

// crunchNoPriority sorts an Issue without a priority after every one that has one.
const crunchNoPriority = 5

// crunchMaxAsks is how often a question is put in front of the person before the run gives up on it.
const crunchMaxAsks = 2

// crunchUnmergedWhy marks an Issue an earlier run finished, whose dependents wait for the merge and not for the run.
const crunchUnmergedWhy = "finished, waiting to be merged"

// PlanCrunch says what a run can do now with the open Issues of its Project. The Issues come in Kata's ready order, the blocked ones
// after them. It reads nothing but its arguments, so the lead, the drive, the preview and the Pane all agree on order and scope.
func PlanCrunch(run CrunchRun, issues []CrunchCandidate) CrunchPlan {
	p := newCrunchPlanner(&run, issues)
	p.scope()
	p.sortRunOrder()
	p.holdQuestions()

	var plan CrunchPlan
	for i := range run.Issues {
		if t := &run.Issues[i]; t.Stage == CrunchWorking || t.Stage == CrunchClaiming {
			plan.Working = append(plan.Working, t.Ref)
		}
	}
	planMerging(&run, &plan)
	p.listLeft(&plan)
	p.prepare(&plan)
	p.check(&plan)
	startable := p.start(&plan)
	p.ask(&plan, startable)
	plan.Stuck = run.stuckIssues()
	for _, t := range run.Unaccepted() {
		plan.Unaccepted = append(plan.Unaccepted, t.Ref)
	}
	plan.Done = plan.NoWork() && len(plan.Unaccepted) == 0
	return plan
}

// NoWork says that nothing is being worked or waiting to be merged, and nothing is left to prepare, ask, start or close.
func (p CrunchPlan) NoWork() bool {
	return len(p.Working) == 0 && len(p.Merging) == 0 && len(p.Prepare) == 0 && len(p.Check) == 0 && len(p.Start) == 0 && len(p.Ask) == 0 && len(p.Close) == 0
}

// Refused says that a start with this plan is refused: it would find no work, or only what an earlier run left to close while the
// label it asks for is on no Issue.
func (p CrunchPlan) Refused() bool { return p.Unlabelled || p.NoWork() }

// Nothing says why a run with flags finds nothing to work on, as a clause; it is for a plan that is Refused.
func (p CrunchPlan) Nothing(flags CrunchFlags) string {
	if p.Unlabelled {
		return fmt.Sprintf("no open Issue has the label %q", oneLine(flags.Label))
	}
	why := "no Issue"
	if flags.Label != "" {
		why += fmt.Sprintf(" with the label %q", oneLine(flags.Label))
	}
	if !flags.All {
		floor := CrunchDefaultFloor
		if flags.Priority != nil {
			floor = *flags.Priority
		}
		why += fmt.Sprintf(" at P%d or above", floor)
	}
	why += " is ready"
	// What waits names its own reason; what is left out may be a blocker that was not asked for.
	if held := slices.Concat(p.Waiting, p.LeftOut); len(held) > 0 {
		why += " (" + oneLine(held[0].Ref+": "+held[0].Why)
		if more := len(held) - 1; more > 0 {
			why += fmt.Sprintf(", and %d more", more)
		}
		why += ")"
	}
	if p.BelowFloor > 0 {
		why += fmt.Sprintf("; left out for a lower priority or none: %d", p.BelowFloor)
	}
	return why
}

// CrunchNoWorkError refuses a start that would end at once. Unlabelled says that the label is why.
type CrunchNoWorkError struct {
	Why        string
	Unlabelled bool
}

func (e *CrunchNoWorkError) Error() string { return e.Why }

// Key changes only when what the lead can do changes, so that it is nudged once per change.
func (p CrunchPlan) Key() string {
	var b strings.Builder
	list := func(name string, issues []CrunchCandidate) {
		b.WriteString(name)
		for _, c := range issues {
			b.WriteByte(' ')
			b.WriteString(c.UID)
		}
		b.WriteByte(';')
	}
	list("prepare", p.Prepare)
	list("check", p.Check)
	list("start", p.Start)
	b.WriteString("ask " + strings.Join(p.Ask, " ") + ";")
	list("close", p.Close)
	for _, s := range p.Stuck {
		b.WriteString("stuck " + s.UID + " " + s.Why + ";")
	}
	for _, m := range p.Mend {
		b.WriteString("mend " + m.UID + " " + m.Why + ";")
	}
	b.WriteString("accept " + strings.Join(p.Unaccepted, " ") + ";")
	b.WriteString("done " + strconv.FormatBool(p.Done))
	return b.String()
}

// crunchStanding is what an Issue is to the run before its blockers are looked at.
type crunchStanding int

const (
	// crunchWorkable: the run can take it, once nothing blocks it.
	crunchWorkable crunchStanding = iota
	// crunchEnded: the run is through with it.
	crunchEnded
	// crunchExcluded: the run does not take it at all.
	crunchExcluded
	// crunchScheduled: Kata holds it back by itself, not through a blocker.
	crunchScheduled
	// crunchMerged: an earlier run finished it and the work is merged, so it only needs closing.
	crunchMerged
)

type crunchPlanner struct {
	run    *CrunchRun
	issues []CrunchCandidate
	// index finds an Issue of the list by uid; entries are the run's own, standing and why are per Issue of the list.
	index    map[string]int
	entries  map[string]*CrunchIssue
	standing []crunchStanding
	why      []string
	// wanted marks what the flags ask for and the blockers of that; inScope the ones among them the run can work on.
	wanted   []bool
	inScope  []bool
	priority []int
	order    []int
	stuck    map[int]string
	// children are the open Issues of the list under each parent of it.
	children map[int][]int
	// held maps an Issue to the first open question that keeps it from starting.
	held  map[int]*CrunchQuestion
	holds map[string][]int
}

func newCrunchPlanner(run *CrunchRun, issues []CrunchCandidate) *crunchPlanner {
	p := &crunchPlanner{
		run: run, issues: issues,
		index:    make(map[string]int, len(issues)),
		entries:  make(map[string]*CrunchIssue, len(run.Issues)),
		standing: make([]crunchStanding, len(issues)),
		why:      make([]string, len(issues)),
		wanted:   make([]bool, len(issues)),
		inScope:  make([]bool, len(issues)),
		priority: make([]int, len(issues)),
		stuck:    map[int]string{},
		held:     map[int]*CrunchQuestion{},
		holds:    map[string][]int{},
		children: map[int][]int{},
	}
	for i := range run.Issues {
		p.entries[run.Issues[i].UID] = &run.Issues[i]
	}
	for i, c := range issues {
		p.index[c.UID] = i
		p.priority[i] = crunchNoPriority
		if c.Priority != nil {
			p.priority[i] = *c.Priority
		}
	}
	for i, c := range issues {
		if parent, ok := p.index[c.ParentUID]; ok {
			p.children[parent] = append(p.children[parent], i)
		}
	}
	for i := range issues {
		p.standing[i], p.why[i] = p.stand(i)
	}
	return p
}

func (p *crunchPlanner) stand(i int) (crunchStanding, string) {
	c := &p.issues[i]
	entry := p.entries[c.UID]
	if entry != nil {
		if entry.Stage.Ended() {
			return crunchEnded, ""
		}
		// The claim of a held Issue is the run's own, so its owner and Kata's readiness say nothing against it.
		if entry.Stage.Held() {
			return crunchWorkable, ""
		}
	}
	switch {
	case c.RunIssue:
		return crunchExcluded, "the issue of a crunch run"
	case c.Plan:
		return crunchExcluded, "a plan issue"
	case c.InTeam:
		parent := "an issue"
		if j, ok := p.index[c.ParentUID]; ok {
			parent = p.issues[j].Ref
		}
		return crunchExcluded, "child of " + parent + ", which has a team"
	case c.Owner != "":
		return crunchExcluded, "owned by " + c.Owner
	case c.Finished && c.Merged && !c.ChangesAsked:
		return crunchMerged, ""
	case c.Unreadable != "":
		return crunchExcluded, c.Unreadable
	case c.PRURL != "" && !c.ChangesAsked:
		return crunchExcluded, "has an open pull request"
	case c.Finished && !c.ChangesAsked:
		return crunchExcluded, crunchUnmergedWhy
	// Kata's "not ready" without an open blocker is its own schedule.
	case !c.Ready && !slices.ContainsFunc(c.BlockedBy, func(uid string) bool { return !slices.Contains(c.ClosedBlockers, uid) }):
		return crunchScheduled, "scheduled for later or for someday"
	}
	return crunchWorkable, ""
}

// asked reports whether the run's flags name the Issue itself. One the run already has an entry for stays in, whatever changed since.
func (p *crunchPlanner) asked(i int) bool {
	c := &p.issues[i]
	if p.entries[c.UID] != nil {
		return true
	}
	return p.labelled(i) && p.run.Flags.Takes(c.Priority)
}

func (p *crunchPlanner) labelled(i int) bool {
	return p.run.Flags.Label == "" || slices.Contains(p.issues[i].Labels, p.run.Flags.Label)
}

// scope takes what the flags ask for and every open blocker of it, through chains, and passes each Issue's priority on to what
// holds it up. A blocker's own priority is never lowered, which also ends the walk on a cycle.
func (p *crunchPlanner) scope() {
	var queue []int
	for i := range p.issues {
		if p.standing[i] == crunchEnded || !p.asked(i) {
			continue
		}
		p.wanted[i] = true
		if p.standing[i] == crunchWorkable {
			p.inScope[i] = true
			queue = append(queue, i)
		}
	}
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		for _, uid := range p.issues[u].BlockedBy {
			b, ok := p.index[uid]
			if !ok || p.standing[b] == crunchEnded {
				continue
			}
			p.wanted[b] = true
			if p.standing[b] != crunchWorkable || p.inScope[b] && p.priority[b] <= p.priority[u] {
				continue
			}
			p.inScope[b] = true
			p.priority[b] = min(p.priority[b], p.priority[u])
			queue = append(queue, b)
		}
	}
}

// sortRunOrder orders by effective priority, then puts a blocker before what it blocks, then keeps Kata's order.
func (p *crunchPlanner) sortRunOrder() {
	var byPriority []int
	for i := range p.issues {
		if p.inScope[i] {
			byPriority = append(byPriority, i)
		}
	}
	slices.SortStableFunc(byPriority, func(a, b int) int { return cmp.Compare(p.priority[a], p.priority[b]) })

	p.order = make([]int, 0, len(byPriority))
	seen := make([]bool, len(p.issues))
	var visit func(int)
	visit = func(u int) {
		if seen[u] {
			return
		}
		seen[u] = true
		for _, uid := range p.issues[u].BlockedBy {
			if b, ok := p.index[uid]; ok && p.inScope[b] && p.priority[b] == p.priority[u] {
				visit(b)
			}
		}
		p.order = append(p.order, u)
	}
	for _, i := range byPriority {
		visit(i)
	}
}

// cycle is the blocking cycle u is part of, starting at u, or nil.
func (p *crunchPlanner) cycle(u int) []int {
	seen := map[int]bool{}
	way := []int{u}
	var back func(int) bool
	back = func(v int) bool {
		for _, uid := range p.issues[v].BlockedBy {
			b, ok := p.index[uid]
			if !ok || p.standing[b] != crunchWorkable {
				continue
			}
			if b == u {
				return true
			}
			if seen[b] {
				continue
			}
			seen[b] = true
			way = append(way, b)
			if back(b) {
				return true
			}
			way = way[:len(way)-1]
		}
		return false
	}
	if back(u) {
		return way
	}
	return nil
}

// stuckWhy says why the run cannot get to u at all as things stand: something in its chain of blockers is not the run's to work.
// It is empty when u is free, or waits only for Issues the run can finish.
func (p *crunchPlanner) stuckWhy(u int) string {
	if why, ok := p.stuck[u]; ok {
		return why
	}
	why := p.findStuck(u)
	p.stuck[u] = why
	return why
}

func (p *crunchPlanner) findStuck(u int) string {
	// Cycles are answered first, so the walk down the blockers below always ends.
	if way := p.cycle(u); way != nil {
		if len(way) == 1 {
			return "blocks itself"
		}
		refs := make([]string, 0, len(way)-1)
		for _, i := range way[1:] {
			refs = append(refs, p.issues[i].Ref)
		}
		return "in a blocking cycle with " + strings.Join(refs, ", ")
	}
	c := &p.issues[u]
	listed, unknown := false, ""
	for _, uid := range c.BlockedBy {
		entry := p.entries[uid]
		b, ok := p.index[uid]
		if !ok {
			switch {
			// Closed with a commit: the run finished it, and the run never merges.
			case entry != nil && entry.Stage == CrunchClosed && entry.Commit != "":
				return "waits for " + entry.Ref + " to be merged"
			case unknown == "" && !slices.Contains(c.ClosedBlockers, uid):
				unknown = uid
			}
			continue
		}
		listed = true
		ref := p.issues[b].Ref
		switch p.standing[b] {
		case crunchEnded:
			return endedBlockerWhy(entry)
		case crunchExcluded:
			if p.why[b] == crunchUnmergedWhy {
				return "waits for " + ref + " to be merged"
			}
			return "waits for " + ref + ": " + p.why[b]
		case crunchScheduled:
			return "waits for " + ref + ": " + p.why[b]
		case crunchWorkable:
			if p.stuckWhy(b) != "" {
				return "waits for " + ref + ", which cannot be worked on"
			}
		}
	}
	// An open blocker in the list explains Kata's "not ready" by itself; without one, the unknown blocker does.
	if unknown != "" && !listed && !c.Ready {
		return "waits for an unknown blocker " + unknown
	}
	return ""
}

func endedBlockerWhy(entry *CrunchIssue) string {
	switch {
	case entry.Stage == CrunchParked, entry.Stage == CrunchHanded && entry.Finished, entry.Stage == CrunchClosed && entry.Commit != "":
		return "waits for " + entry.Ref + " to be merged"
	case entry.Stage == CrunchHanded:
		return "waits for " + entry.Ref + ", handed to you"
	case entry.Stage == CrunchSkipped:
		return "waits for " + entry.Ref + ", which was skipped"
	case entry.Stage == CrunchPassed:
		return "waits for " + entry.Ref + ", taken by another session"
	}
	return "waits for " + entry.Ref
}

// CannotCheck records why ref, one the Issue may wait for, could not be checked.
func (c *CrunchCandidate) CannotCheck(ref, why string) {
	if c.Unchecked == nil {
		c.Unchecked = map[string]string{}
	}
	c.Unchecked[ref] = why
}

// unmergedWhy says that the Issue waits for ref to be merged, and why that could not be checked if it could not.
func (c CrunchCandidate) unmergedWhy(ref string) string {
	why := "waits for " + ref + " to be merged"
	if unchecked := c.Unchecked[ref]; unchecked != "" {
		why += " (" + unchecked + ")"
	}
	return why
}

// childWhy says why a parent is not prepared or started yet: it is worked only after all its children are closed, whether the
// run works them or not, and after the finished ones are merged.
func (p *crunchPlanner) childWhy(u int) string {
	if refs := p.issues[u].UnmergedChildren; len(refs) > 0 {
		return p.issues[u].unmergedWhy(refs[0])
	}
	if len(p.children[u]) == 0 {
		return ""
	}
	// One the run is working through names the wait best.
	i := slices.IndexFunc(p.children[u], func(b int) bool { return p.inScope[b] })
	b := p.children[u][max(i, 0)]
	c := &p.issues[b]
	wait := "waits for its child " + c.Ref
	switch {
	case (c.Finished || c.PRURL != "") && (!c.Merged || c.Unpulled):
		return "waits for " + c.Ref + " to be merged"
	case p.inScope[b]:
	case p.standing[b] == crunchEnded:
		return endedBlockerWhy(p.entries[c.UID])
	case p.standing[b] == crunchExcluded || p.standing[b] == crunchScheduled:
		return wait + ": " + p.why[b]
	case p.standing[b] == crunchWorkable && !p.run.Flags.Takes(c.Priority):
		return wait + ", below the priority floor"
	case p.standing[b] == crunchWorkable:
		return wait + ", which this run does not take"
	}
	return wait
}

// holdQuestions finds what each question without an answer keeps back: its own Issue, what that blocks through chains, and the
// Issues held for it.
func (p *crunchPlanner) holdQuestions() {
	var blocks map[int][]int
	for i := range p.run.Questions {
		q := &p.run.Questions[i]
		if q.State != CrunchWaiting && q.State != CrunchUnanswered {
			continue
		}
		if blocks == nil {
			blocks = make(map[int][]int)
			for u, c := range p.issues {
				for _, uid := range c.BlockedBy {
					if b, ok := p.index[uid]; ok {
						blocks[b] = append(blocks[b], u)
					}
				}
			}
		}
		reached := map[int]bool{}
		var reach func(int)
		reach = func(u int) {
			if reached[u] {
				return
			}
			reached[u] = true
			for _, v := range blocks[u] {
				reach(v)
			}
		}
		if u, ok := p.index[q.IssueUID]; ok {
			reach(u)
		}
		for _, t := range p.run.Issues {
			if u, ok := p.index[t.UID]; ok && slices.Contains(t.HeldFor, q.ID) {
				reached[u] = true
			}
		}
		for _, u := range p.order {
			if !reached[u] {
				continue
			}
			p.holds[q.ID] = append(p.holds[q.ID], u)
			// The Issue's own question names the wait better than one further up the chain.
			if p.held[u] == nil || q.IssueUID == p.issues[u].UID {
				p.held[u] = q
			}
		}
	}
}

// listLeft fills what the run leaves out for good and what it only has to close.
func (p *crunchPlanner) listLeft(plan *CrunchPlan) {
	plan.Unlabelled = p.run.Flags.Label != ""
	for i, c := range p.issues {
		if p.labelled(i) {
			plan.Unlabelled = false
		}
		switch {
		case p.standing[i] == crunchMerged:
			plan.Close = append(plan.Close, c)
		case p.standing[i] == crunchExcluded && p.wanted[i]:
			plan.LeftOut = append(plan.LeftOut, CrunchLeft{UID: c.UID, Ref: c.Ref, Why: p.why[i]})
		case p.standing[i] == crunchScheduled && p.wanted[i]:
			plan.Waiting = append(plan.Waiting, CrunchLeft{UID: c.UID, Ref: c.Ref, Why: p.why[i]})
		case p.standing[i] == crunchWorkable && !p.inScope[i] && p.labelled(i) && !p.run.Flags.Takes(c.Priority):
			plan.BelowFloor++
		}
	}
}

func (p *crunchPlanner) wait(plan *CrunchPlan, u int, why string) {
	c := &p.issues[u]
	plan.Waiting = append(plan.Waiting, CrunchLeft{UID: c.UID, Ref: c.Ref, Why: why})
}

func (p *crunchPlanner) questionWhy(u int) string {
	q := p.held[u]
	if q.IssueUID == p.issues[u].UID {
		return "waits for the answer to its question"
	}
	return "waits for the answer to a question on " + q.IssueRef
}

// prepare lists the Issues without a design, and among those it cannot get to, says why.
func (p *crunchPlanner) prepare(plan *CrunchPlan) {
	room := -1
	if limit := p.run.Flags.Limit; limit > 0 {
		room = limit - p.run.Started
		for _, u := range p.order {
			// One that was started before is in Started already. A parent that waits for its children leaves them its place.
			if t := p.entries[p.issues[u].UID]; t != nil && t.Stage == CrunchPrepared && !t.Refuted && t.StartedAt == nil && p.childWhy(u) == "" {
				room--
			}
		}
		room = max(room, 0)
	}
	for _, u := range p.order {
		if t := p.entries[p.issues[u].UID]; t != nil && !t.Refuted {
			continue
		}
		if why := cmp.Or(p.stuckWhy(u), p.childWhy(u)); why != "" {
			p.wait(plan, u, why)
			continue
		}
		if q := p.held[u]; q != nil && q.IssueUID == p.issues[u].UID {
			p.wait(plan, u, p.questionWhy(u))
			continue
		}
		if room < 0 || len(plan.Prepare) < room {
			plan.Prepare = append(plan.Prepare, p.issues[u])
		}
	}
}

// crunchFile is a file or, ending in a slash, a folder an Issue's design names, and the Issue that has it.
type crunchFile struct {
	path string
	ref  string
}

// crunchFiles cleans the paths of a design. Every change adds to the changelog, so it never makes two Issues wait for each other.
func crunchFiles(files []string, ref string) []crunchFile {
	out := make([]crunchFile, 0, len(files))
	for _, f := range files {
		clean := path.Clean(f)
		if path.Base(clean) == "CHANGELOG.md" {
			continue
		}
		if strings.HasSuffix(f, "/") {
			clean += "/"
		}
		out = append(out, crunchFile{path: clean, ref: ref})
	}
	return out
}

func crunchOverlap(files, busy []crunchFile) string {
	for _, f := range files {
		for _, b := range busy {
			if f.path == b.path ||
				strings.HasSuffix(b.path, "/") && strings.HasPrefix(f.path, b.path) ||
				strings.HasSuffix(f.path, "/") && strings.HasPrefix(b.path, f.path) {
				return "changes " + f.path + ", like " + b.ref
			}
		}
	}
	return ""
}

// busyFiles are those of the Issues being worked and of the run's finished work that is not in the base yet.
func (p *crunchPlanner) busyFiles() []crunchFile {
	var busy []crunchFile
	for _, t := range p.run.Issues {
		working := t.Stage == CrunchWorking || t.Stage == CrunchClaiming
		unmerged := t.Stage == CrunchMerging || t.Stage == CrunchParked ||
			t.Stage == CrunchHanded && t.Finished || t.Stage == CrunchClosed && t.Commit != ""
		if i, ok := p.index[t.UID]; ok && p.issues[i].Merged && !p.issues[i].Unpulled {
			unmerged = false
		}
		if working || unmerged {
			busy = append(busy, crunchFiles(t.Files, t.Ref)...)
		}
	}
	return busy
}

// asideFiles are those of the Issues set aside with work done on them.
func (p *crunchPlanner) asideFiles() []crunchFile {
	var files []crunchFile
	for _, t := range p.run.Issues {
		if t.Stage == CrunchAside {
			files = append(files, crunchFiles(t.Files, t.Ref)...)
		}
	}
	return files
}

// check lists the prepared Issues whose design another agent still has to confirm.
func (p *crunchPlanner) check(plan *CrunchPlan) {
	for _, u := range p.order {
		t := p.entries[p.issues[u].UID]
		if t != nil && t.Stage == CrunchPrepared && t.DesignCheck != "" && p.stuckWhy(u) == "" && p.childWhy(u) == "" {
			plan.Check = append(plan.Check, p.issues[u])
		}
	}
}

// start fills Start and reports whether any Issue could start if `--parallel` allowed it.
func (p *crunchPlanner) start(plan *CrunchPlan) (startable bool) {
	// Before the first start every design has to be there, so that the person is asked about all of them at once. What turns up
	// later holds nothing back.
	preparing := p.run.Started == 0 && len(plan.Prepare)+len(plan.Check) > 0
	limit, parallel := p.run.Flags.Limit, p.run.Flags.Parallel
	left, free := limit-p.run.Started, parallel-len(plan.Working)
	busy := p.busyFiles()
	aside := p.asideFiles()
	for _, u := range p.order {
		c := &p.issues[u]
		t := p.entries[c.UID]
		if t == nil || t.Refuted || t.Stage != CrunchPrepared && t.Stage != CrunchAside {
			continue
		}
		if why := cmp.Or(p.stuckWhy(u), p.childWhy(u)); why != "" {
			p.wait(plan, u, why)
			continue
		}
		// Listed under Check.
		if t.Stage == CrunchPrepared && t.DesignCheck != "" {
			continue
		}
		if p.held[u] != nil {
			p.wait(plan, u, p.questionWhy(u))
			continue
		}
		if b := p.openBlocker(u); b != "" {
			p.wait(plan, u, "waits for "+b)
			continue
		}
		if len(c.Unmerged) > 0 {
			p.wait(plan, u, c.unmergedWhy(c.Unmerged[0]))
			continue
		}
		files := crunchFiles(t.Files, t.Ref)
		why := crunchOverlap(files, busy)
		// Work set aside holds its files too, against new work only: two set aside would else wait for each other.
		if why == "" && t.Stage == CrunchPrepared {
			why = crunchOverlap(files, aside)
		}
		if why != "" {
			p.wait(plan, u, why)
			continue
		}
		// Work that was started before, set aside or back after a row of equal failures, was counted then.
		if t.Stage == CrunchPrepared && t.StartedAt == nil && limit > 0 {
			if left <= 0 {
				p.wait(plan, u, "over the limit of "+strconv.Itoa(limit))
				continue
			}
			left--
		}
		startable = true
		if preparing || parallel > 0 && len(plan.Start) >= free {
			continue
		}
		plan.Start = append(plan.Start, *c)
		busy = append(busy, files...)
	}
	return startable
}

// openBlocker is the ref of the first blocker of u that is still open.
func (p *crunchPlanner) openBlocker(u int) string {
	for _, uid := range p.issues[u].BlockedBy {
		if b, ok := p.index[uid]; ok {
			return p.issues[b].Ref
		}
	}
	return ""
}

// mergeToCome says whether a pull request of the run can still be merged without the person's answer: the question about an
// Issue keeps its own pull request back, so that one is not waited for.
func (p *crunchPlanner) mergeToCome() bool {
	return slices.ContainsFunc(p.run.Issues, func(t CrunchIssue) bool {
		return t.Stage == CrunchMerging && !slices.ContainsFunc(p.run.Questions, func(q CrunchQuestion) bool {
			return q.IssueUID == t.UID && (q.State == CrunchWaiting || q.State == CrunchUnanswered)
		})
	})
}

// ask picks the questions to put to the person now. The first round goes out once everything they leave untouched has started,
// while that work runs; a question that came up in the work, after an earlier round, or that was asked once waits until there is
// nothing else to do, which a merge still to come is too: it can free more work. A lead whose program closes no form by itself
// asks every question that late: it would wait at it.
func (p *crunchPlanner) ask(plan *CrunchPlan, startable bool) {
	// What a question without an answer holds up is named in the run's summary.
	for _, q := range p.run.Questions {
		if q.State != CrunchUnanswered {
			continue
		}
		for _, u := range p.holds[q.ID] {
			if plan.Holds == nil {
				plan.Holds = map[string][]string{}
			}
			plan.Holds[q.ID] = append(plan.Holds[q.ID], p.issues[u].Ref)
		}
	}
	if len(plan.Prepare)+len(plan.Check) > 0 || startable {
		return
	}
	firstRound := p.run.Program().Abilities().Has(program.TimesQuestions) &&
		!slices.ContainsFunc(p.run.Questions, func(q CrunchQuestion) bool { return q.Asked > 0 })
	busy := len(plan.Working) > 0 || p.mergeToCome()
	var picked []*CrunchQuestion
	for i := range p.run.Questions {
		q := &p.run.Questions[i]
		if q.State != CrunchWaiting || q.Asked >= crunchMaxAsks || len(p.holds[q.ID]) == 0 {
			continue
		}
		t := p.entries[q.IssueUID]
		if busy && (!firstRound || q.PutOff || t != nil && t.Stage == CrunchAside) {
			continue
		}
		picked = append(picked, q)
	}
	if len(picked) == 0 {
		return
	}
	plan.AskLast = !busy
	position := make(map[int]int, len(p.order))
	for i, u := range p.order {
		position[u] = i
	}
	place := func(q *CrunchQuestion) int {
		if u, ok := p.index[q.IssueUID]; ok && p.inScope[u] {
			return position[u]
		}
		return position[p.holds[q.ID][0]]
	}
	slices.SortStableFunc(picked, func(a, b *CrunchQuestion) int {
		return cmp.Or(cmp.Compare(len(p.holds[b.ID]), len(p.holds[a.ID])), cmp.Compare(place(a), place(b)))
	})
	if plan.Holds == nil {
		plan.Holds = make(map[string][]string, len(picked))
	}
	for _, q := range picked {
		plan.Ask = append(plan.Ask, q.ID)
		for _, u := range p.holds[q.ID] {
			plan.Holds[q.ID] = append(plan.Holds[q.ID], p.issues[u].Ref)
		}
	}
}
