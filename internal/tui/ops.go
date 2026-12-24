package tui

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// The operations the workbench runs (PLAN 15.3). Each reads first and
// changes nothing until the user approves what it read; the plan is the
// app's, so the screen shows what the command line shows.

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// checkpoint reviews saving the marked files, or every changed file.
func (m *Model) checkpoint() tea.Cmd {
	ctx, a := m.ctx, m.o.App
	paths := m.markedPaths()
	f := &flow{id: "save", title: "Save a checkpoint", busy: "Reading what the checkpoint would save…"}
	return m.start(f, func() flowMsg {
		p, err := a.PlanCheckpoint(ctx, paths)
		if err != nil {
			return flowMsg{err: err}
		}
		where := "not on a branch"
		if p.Branch != "" {
			where = "on branch " + p.Branch
		}
		var r []fline
		if words := p.Editor.Words(); len(words) > 0 {
			for _, w := range words {
				r = append(r, sayP(stWarn, w))
			}
			r = append(r, say(stSecond, app.EditorOnly), blank())
		}
		r = append(r, say(stStrong, fmt.Sprintf("It will save %s, %s:", plural(len(p.Files), "file"), where)))
		for _, fl := range p.Files {
			name := fl.Path
			if fl.Kind == gitop.KindRenamed {
				name = fl.Orig + " → " + fl.Path
			}
			r = append(r, item(app.FileState(fl), name))
		}
		if p.Diff != nil && len(p.Diff.Files) > 0 {
			added, deleted := 0, 0
			for _, d := range p.Diff.Files {
				added += d.Added
				deleted += d.Deleted
			}
			r = append(r, blank(), say(stSecond, fmt.Sprintf("Changes to files Git already tracks: +%d −%d lines.", added, deleted)))
		}
		if len(p.New) > 0 {
			r = append(r, say(stSecond, fmt.Sprintf("%s Git does not track yet will be added.", plural(len(p.New), "new file"))))
		}
		run := func() flowMsg {
			saved, err := a.Checkpoint(ctx, p, f.text)
			if err != nil {
				return flowMsg{err: err}
			}
			return flowMsg{done: []fline{
				say(stOk, "Saved checkpoint "+short(saved.ID)+"."),
				sayP(stPlain, strings.TrimSuffix(m.o.Backup.NotUploaded(), ".")+" (u)."),
			}}
		}
		return flowMsg{review: r, input: newField(p.Suggestion), run: run}
	})
}

// saveInEditor has the user's editor save the project's files.
func (m *Model) saveInEditor() tea.Cmd {
	ctx, e := m.ctx, m.o.Editor
	f := &flow{id: "editor", title: "Save in " + e.Name, busy: "Asking " + e.Name + " to save…"}
	return m.start(f, func() flowMsg {
		s, err := e.Save(ctx)
		if err != nil {
			return flowMsg{err: err}
		}
		if s.Clear() {
			return flowMsg{done: []fline{say(stOk, "Everything in this project is saved in "+e.Name+".")}}
		}
		var r []fline
		for _, w := range s.Words() {
			r = append(r, sayP(stWarn, w))
		}
		return flowMsg{done: r}
	})
}

// upload reviews uploading the current branch, against GitHub as last
// fetched, so the user signs in once, for the upload (as the CLI does).
func (m *Model) upload() tea.Cmd {
	ctx, a := m.ctx, m.o.App
	f := &flow{id: "upload", title: "Upload to GitHub", busy: "Reading what would be uploaded…", network: true}
	return m.start(f, func() flowMsg {
		p, err := a.PlanUpload(ctx, false)
		if err != nil {
			return flowMsg{err: err}
		}
		n := plural(len(p.Commits), "checkpoint")
		var r []fline
		if p.New {
			r = append(r, sayP(stStrong, p.Branch+" is not on GitHub yet; uploading creates it with "+n+":"))
		} else {
			r = append(r, sayP(stStrong, "Uploading sends "+n+" on "+p.Branch+" to GitHub:"))
		}
		for _, c := range p.Commits {
			r = append(r, commitLine(c))
		}
		if l := moreLine(len(p.Commits), p.More, "checkpoints"); l.text != "" {
			r = append(r, l)
		}
		if p.Unsaved > 0 {
			r = append(r, blank(), sayP(stSecond, m.o.Backup.LeftOut(plural(p.Unsaved, "changed file"))))
		}
		run := func() flowMsg {
			mv, err := a.Upload(ctx, p)
			if err != nil {
				return flowMsg{err: err}
			}
			return flowMsg{done: []fline{say(stOk, "Uploaded "+mv.Branch+"; GitHub now has it at "+short(mv.New)+".")}}
		}
		return flowMsg{review: r, yes: "upload", run: run}
	})
}

// getLatest gets the latest of the current branch in one step, as the
// command line does: it only fast-forwards, never over unsaved changes,
// and a recovery snapshot comes first.
func (m *Model) getLatest() tea.Cmd {
	ctx, a := m.ctx, m.o.App
	f := &flow{id: "get", title: "Get the latest from GitHub", busy: "Getting the latest from GitHub…", network: true, changing: true}
	return m.start(f, func() flowMsg {
		mv, l, err := a.GetLatestNow(ctx)
		if err != nil {
			return flowMsg{err: err}
		}
		if mv.Old == mv.New {
			return flowMsg{done: []fline{say(stOk, mv.Branch+" is up to date with GitHub.")}}
		}
		if l == nil {
			l = &gitop.Log{}
		}
		d := []fline{say(stOk, fmt.Sprintf("Got %s on %s:", plural(len(l.Commits), "new checkpoint"), mv.Branch))}
		for _, c := range l.Commits {
			d = append(d, commitLine(c))
		}
		if x := moreLine(len(l.Commits), l.More, "checkpoints"); x.text != "" {
			d = append(d, x)
		}
		d = append(d, blank(), sayP(stSecond, "A recovery snapshot of how things were before is kept."))
		return flowMsg{done: d}
	})
}

// switchTo switches to branch; unsaved changes come along, and when
// there are any they are listed for a yes first (addendum §5.4).
func (m *Model) switchTo(branch string) tea.Cmd {
	ctx, a := m.ctx, m.o.App
	f := &flow{id: "switch", title: "Switch to " + branch, busy: "Reading the workspace…"}
	return m.start(f, func() flowMsg {
		p, err := a.PlanSwitch(ctx, branch)
		if err != nil {
			return flowMsg{err: err}
		}
		run := func() flowMsg {
			mv, err := a.Switch(ctx, p)
			if err != nil {
				return flowMsg{err: err}
			}
			text := "Now on " + mv.Branch + " at " + short(mv.New) + "."
			if p.FromGitHub {
				text = "Now on " + mv.Branch + " at " + short(mv.New) + ", made from GitHub's copy."
			}
			return flowMsg{done: []fline{say(stOk, text)}}
		}
		if len(p.Unsaved) == 0 {
			return run()
		}
		r := []fline{sayP(stStrong, plural(len(p.Unsaved), "changed file")+" not in a checkpoint will come with you to "+branch+":")}
		for _, fl := range p.Unsaved {
			r = append(r, item(app.FileState(fl), fl.Path))
		}
		r = append(r, blank(), sayP(stSecond, "To keep them on the branch you are on, save a checkpoint first."))
		return flowMsg{review: r, yes: "switch with them", run: run}
	})
}

// newBranch creates a branch at the current checkpoint and switches to
// it; unsaved changes come along.
func (m *Model) newBranch(name string) tea.Cmd {
	ctx, a := m.ctx, m.o.App
	f := &flow{id: "new-branch", title: "New branch " + name, busy: "Creating " + name + "…", changing: true}
	return m.start(f, func() flowMsg {
		mv, err := a.NewBranch(ctx, name, "")
		if err != nil {
			return flowMsg{err: err}
		}
		upload := "The branch is on this computer until you upload it."
		if m.o.Backup != nil {
			upload = "Upload the branch when it is ready for others."
		}
		return flowMsg{done: []fline{
			say(stOk, "Now on the new branch "+mv.Branch+" at "+short(mv.New)+"."),
			sayP(stSecond, "Changes you had not saved came with you. "+upload),
		}}
	})
}

// discard reviews putting the marked files, or every file Git tracks,
// back as they were at the last checkpoint. A recovery snapshot is taken
// first, so it can be undone from the recovery screen.
func (m *Model) discard() tea.Cmd {
	ctx, a := m.ctx, m.o.App
	paths := m.markedPaths()
	f := &flow{id: "discard", title: "Discard changes", busy: "Reading what would be discarded…"}
	return m.start(f, func() flowMsg {
		p, err := a.PlanDiscard(ctx, paths)
		if err != nil {
			return flowMsg{err: err}
		}
		r := []fline{say(stWarn, plural(len(p.Files), "file")+" would go back to the last checkpoint:")}
		for _, fl := range p.Files {
			switch {
			case fl.Kind == gitop.KindRenamed:
				r = append(r, item("renamed back", fl.Path+" → "+fl.Orig))
			case fl.Kind == gitop.KindUntracked || fl.Index == "A":
				r = append(r, item("deleted (new)", fl.Path))
			default:
				r = append(r, item("put back", fl.Path))
			}
		}
		if p.Untouched > 0 {
			r = append(r, blank(), sayP(stSecond, plural(p.Untouched, "new file")+" that Git does not track yet stay as they are; mark them to delete them."))
		}
		r = append(r, blank(), sayP(stSecond, "A recovery snapshot is taken first; R brings the changes back from it."))
		run := func() flowMsg {
			if _, err := a.Discard(ctx, p); err != nil {
				return flowMsg{err: err}
			}
			return flowMsg{done: []fline{
				say(stOk, "Discarded the changes to "+plural(len(p.Files), "file")+"."),
				sayP(stSecond, "The recovery snapshot taken first still has them: R shows it."),
			}}
		}
		return flowMsg{review: r, yes: "discard these changes", run: run}
	})
}

// deleteBranch deletes a branch on this computer after a yes; when its
// checkpoints are on no other branch, the user types its name as well
// (as the command line asks). Its last checkpoint is always kept.
func (m *Model) deleteBranch(name string) tea.Cmd {
	ctx, a, repo := m.ctx, m.o.App, m.o.Repo
	f := &flow{id: "delete-branch", title: "Delete the branch " + name, busy: "Deleting " + name + "…"}
	done := func(mv *gitop.Moved) flowMsg {
		return flowMsg{done: []fline{
			say(stOk, "Deleted "+mv.Branch+". Its last checkpoint "+short(mv.Old)+" is kept."),
			blank(),
			say(stSecond, "To bring it back:"),
			say(stStrong, "  gitbox git "+repo+" new-branch "+mv.Branch+" --from "+short(mv.Old)),
		}}
	}
	forced := func() flowMsg {
		mv, err := a.DeleteBranch(ctx, name, true)
		if err != nil {
			return flowMsg{err: err}
		}
		return done(mv)
	}
	first := func() flowMsg {
		mv, err := a.DeleteBranch(ctx, name, false)
		var p *app.Problem
		if errors.As(err, &p) && p.Kind == app.ProblemUnmerged {
			r := []fline{sayP(stWarn, p.What), blank(), sayP(stSecond, "Its last checkpoint is kept, so it can be brought back, but nothing else has its work.")}
			return flowMsg{review: r, input: newField(""), must: name, yes: "delete it anyway", run: forced}
		}
		if err != nil {
			return flowMsg{err: err}
		}
		return done(mv)
	}
	return m.start(f, func() flowMsg {
		return flowMsg{review: []fline{sayP(stStrong, "Delete "+name+" on this computer? GitHub's copy is not touched.")}, yes: "delete it", run: first}
	})
}

// The branch list (b): branches here, then those only on GitHub.

type branchesMsg struct {
	b   *gitop.Branches
	err error
}

type branchRow struct {
	name   string // what switching asks for
	label  string
	detail string
	here   bool
	local  bool
}

func (m *Model) openBranches() tea.Cmd {
	m.overlay, m.branches, m.branchErr, m.branchSel, m.naming = overBranches, nil, nil, 0, nil
	ctx, a := m.ctx, m.o.App
	return m.background(func() tea.Msg {
		b, err := a.Branches(ctx)
		return branchesMsg{b, err}
	})
}

func branchRows(b *gitop.Branches) []branchRow {
	var rows []branchRow
	local := map[string]bool{}
	for _, br := range b.Branches {
		if br.Remote {
			continue
		}
		local[br.Name] = true
		d := "on this computer only"
		switch {
		case br.Gone:
			d = "was uploaded; GitHub's copy is gone"
		case br.Upstream != "":
			d = app.AheadBehind(br.Ahead, br.Behind)
		}
		label := br.Name
		if br.Current {
			label += " (you are here)"
		}
		rows = append(rows, branchRow{name: br.Name, label: label, detail: d, here: br.Current, local: true})
	}
	var remote []branchRow
	for _, br := range b.Branches {
		name, ok := cutOrigin(br.Name)
		if !br.Remote || !ok || name == "HEAD" || local[name] {
			continue
		}
		remote = append(remote, branchRow{name: name, label: name, detail: "on GitHub; switching makes a copy here"})
	}
	sort.Slice(remote, func(i, j int) bool { return remote[i].name < remote[j].name })
	return append(rows, remote...)
}

func cutOrigin(name string) (string, bool) {
	const p = "origin/"
	if len(name) > len(p) && name[:len(p)] == p {
		return name[len(p):], true
	}
	return "", false
}

func (m *Model) branchKey(k tea.KeyPressMsg, key string) tea.Cmd {
	if m.naming != nil {
		switch key {
		case "esc":
			m.naming = nil
		case "enter":
			name := m.naming.String()
			if name == "" {
				return nil
			}
			m.overlay, m.naming = overNone, nil
			return m.newBranch(name)
		default:
			m.naming.key(k)
		}
		return nil
	}
	var rows []branchRow
	if m.branches != nil {
		rows = branchRows(m.branches)
	}
	switch key {
	case "esc", "b":
		m.overlay = overNone
	case "q":
		return tea.Quit
	case "up", "k":
		m.branchSel = max(m.branchSel-1, 0)
	case "down", "j":
		m.branchSel = min(m.branchSel+1, max(len(rows)-1, 0))
	case "n":
		if m.branches != nil {
			m.naming = newField("")
		}
	case "d":
		if m.branchSel < len(rows) && !rows[m.branchSel].here && rows[m.branchSel].local {
			m.overlay = overNone
			return m.deleteBranch(rows[m.branchSel].name)
		}
	case "enter":
		if m.branchSel < len(rows) && !rows[m.branchSel].here {
			m.overlay = overNone
			return m.switchTo(rows[m.branchSel].name)
		}
	}
	return nil
}

func (m *Model) branchesBody() []string {
	b := []string{m.text(s(stStrong, "Branches")), m.pt.line(m.base())}
	id := "switch"
	if m.naming != nil {
		id = "new-branch"
	}
	if ex := m.o.Backup.Explain(id, m.o.Explain); ex != "" {
		b = append(b, m.prose(stSecond, ex)...)
		b = append(b, m.pt.line(m.base()))
	}
	switch {
	case m.branchErr != nil:
		return append(b, m.problem(m.branchErr)...)
	case m.branches == nil:
		return append(b, m.text(s(stSecond, "Reading the branches…")))
	}
	if m.naming != nil {
		b = append(b, m.text(s(stStrong, "New branch name: "), s(stPlain, m.naming.tail(m.pt.w-24)), s(stAccent, "_")))
		b = append(b, m.prose(stSecond, "It starts at the checkpoint you are on, and changes you have not saved come with you.")...)
		return b
	}
	rows := branchRows(m.branches)
	if len(rows) == 0 {
		return append(b, m.text(s(stSecond, "No branches yet: save a checkpoint first.")))
	}
	room := max(m.h-3-1-len(b)-1, 1)
	first := max(0, m.branchSel-room+1)
	for i := first; i < len(rows) && i < first+room; i++ {
		r := rows[i]
		b = append(b, m.row(i == m.branchSel, s(stPlain, fmt.Sprintf("%-28s", elide(r.label, max(28, m.pt.w-34)))), s(stSecond, "  "+r.detail)))
	}
	return b
}

// Marks choose the files of the next checkpoint; with none, it saves
// every change.

func (m *Model) toggleMark() {
	if m.status == nil || m.fileSel >= len(m.status.Files) {
		return
	}
	p := m.status.Files[m.fileSel].Path
	if m.marked == nil {
		m.marked = map[string]bool{}
	}
	if m.marked[p] {
		delete(m.marked, p)
	} else {
		m.marked[p] = true
	}
	m.fileSel = min(m.fileSel+1, len(m.status.Files)-1)
}

// keepMarks drops marks on files that no longer have changes.
func (m *Model) keepMarks(st *gitop.Status) {
	if len(m.marked) == 0 {
		return
	}
	still := map[string]bool{}
	for _, f := range st.Files {
		if m.marked[f.Path] {
			still[f.Path] = true
		}
	}
	m.marked = still
}

// markedPaths are the marked files in the order the list shows them.
func (m *Model) markedPaths() []string {
	if m.status == nil {
		return nil
	}
	var out []string
	for _, f := range m.status.Files {
		if m.marked[f.Path] {
			out = append(out, f.Path)
		}
	}
	return out
}
