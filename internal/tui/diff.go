package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/tui/theme"
)

// diffView is one changed file's diff, opened from the workbench.
type diffView struct {
	file    gitop.File
	loading bool
	err     error
	lines   []diffLine
	top     int
}

// diffLine is a line of the view: a heading, a note, or a line of a
// patch with its sign.
type diffLine struct {
	kind byte // 'h' heading, 'n' note, '@' hunk, '+', '-', ' ' context, 'm' Git's own line
	text string
}

type diffMsg struct {
	path             string
	staged, unstaged *gitop.Diff
	err              error
}

// openDiff opens the selected file's diff, reading the staged and the
// unstaged parts it has, each in its own sandbox.
func (m *Model) openDiff() tea.Cmd {
	if m.status == nil || len(m.status.Files) == 0 || m.o.App == nil {
		return nil
	}
	f := m.status.Files[m.fileSel]
	m.diff = &diffView{file: f, loading: true}
	if f.Kind == gitop.KindUntracked {
		m.diff.loading = false
		m.diff.lines = []diffLine{{'n', "This file is new, and Git does not track it yet, so there is no earlier version to compare it with. Saving a checkpoint with it starts tracking it."}}
		return nil
	}
	ctx, a := m.ctx, m.o.App
	staged, unstaged := f.Index != "." && f.Index != "", f.Worktree != "." && f.Worktree != "" || f.Kind == gitop.KindConflict
	return m.background(func() tea.Msg {
		msg := diffMsg{path: f.Path}
		if staged {
			if msg.staged, msg.err = a.Changes(ctx, true, []string{f.Path}); msg.err != nil {
				return msg
			}
		}
		if unstaged {
			msg.unstaged, msg.err = a.Changes(ctx, false, []string{f.Path})
		}
		return msg
	})
}

func (m *Model) gotDiff(msg diffMsg) {
	d := m.diff
	if d == nil || d.file.Path != msg.path {
		return // the user moved on
	}
	d.loading, d.err = false, msg.err
	if msg.err != nil {
		return
	}
	d.lines = nil
	part := func(title string, df *gitop.Diff) {
		if df == nil {
			return
		}
		if len(d.lines) > 0 {
			d.lines = append(d.lines, diffLine{'n', ""})
		}
		head := title
		for _, f := range df.Files {
			if f.Binary {
				head += "  (binary)"
			} else {
				head += fmt.Sprintf("  +%d −%d", f.Added, f.Deleted)
			}
		}
		d.lines = append(d.lines, diffLine{'h', head})
		if len(df.Files) == 0 {
			d.lines = append(d.lines, diffLine{'n', "No changes here."})
			return
		}
		for _, f := range df.Files {
			if f.Binary {
				d.lines = append(d.lines, diffLine{'n', "A binary file: its changes cannot be shown as lines."})
			}
		}
		for _, l := range patchLines(df.Patch) {
			d.lines = append(d.lines, l)
		}
		if df.Truncated {
			d.lines = append(d.lines, diffLine{'n', fmt.Sprintf("The changes are longer than %d MiB; the rest is not shown.", gitop.MaxPatchBytes>>20)})
		}
	}
	part("Staged for the next checkpoint", msg.staged)
	part("Not staged", msg.unstaged)
}

// patchLines turns a patch into lines of the view. Git's header lines
// are left out, since the view's heading names the file; its other
// lines (a new or deleted file, a mode change) are kept as notes.
func patchLines(patch string) []diffLine {
	var out []diffLine
	patch = strings.TrimSuffix(patch, "\n")
	if patch == "" {
		return nil
	}
	for _, l := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "), strings.HasPrefix(l, "diff --cc "), strings.HasPrefix(l, "index "),
			strings.HasPrefix(l, "--- "), strings.HasPrefix(l, "+++ "):
		case strings.HasPrefix(l, "@@"):
			out = append(out, diffLine{'@', l})
		case strings.HasPrefix(l, "+"):
			out = append(out, diffLine{'+', l})
		case strings.HasPrefix(l, "-"):
			out = append(out, diffLine{'-', l})
		case strings.HasPrefix(l, " "), l == "":
			out = append(out, diffLine{' ', l})
		default:
			out = append(out, diffLine{'m', l})
		}
	}
	return out
}

// diffRoom is how many lines of the diff fit under its heading.
func (m *Model) diffRoom() int { return max(m.h-3-1-2, 1) }

func (m *Model) diffKey(key string) tea.Cmd {
	d := m.diff
	last := max(len(d.lines)-m.diffRoom(), 0)
	switch key {
	case "esc", "left", "h", "backspace":
		m.diff = nil
	case "e":
		f := d.file
		return m.edit(&f)
	case "down", "j":
		d.top = min(d.top+1, last)
	case "up", "k":
		d.top = max(d.top-1, 0)
	case "space", "pgdown", "f":
		d.top = min(d.top+m.diffRoom(), last)
	case "pgup", "b":
		d.top = max(d.top-m.diffRoom(), 0)
	case "home", "g":
		d.top = 0
	case "end", "G":
		d.top = last
	case "n", "p":
		if m.status != nil && len(m.status.Files) > 0 {
			if key == "n" {
				m.fileSel = (m.fileSel + 1) % len(m.status.Files)
			} else {
				m.fileSel = (m.fileSel + len(m.status.Files) - 1) % len(m.status.Files)
			}
			return m.openDiff()
		}
	case "q":
		return tea.Quit
	}
	return nil
}

func (m *Model) diffBody() []string {
	d := m.diff
	name := d.file.Path
	if d.file.Kind == gitop.KindRenamed {
		name = d.file.Orig + " → " + d.file.Path
	}
	b := []string{m.text(s(stStrong, name), s(stSecond, "  "+app.FileState(d.file)))}
	switch {
	case d.loading:
		return append(b, m.text(s(stSecond, "Reading the changes…")))
	case d.err != nil:
		return append(b, m.problem(d.err)...)
	}
	b = append(b, m.pt.line(m.base()))
	end := min(d.top+m.diffRoom(), len(d.lines))
	for _, l := range d.lines[d.top:end] {
		b = append(b, m.diffLine(l)...)
	}
	return b
}

func (m *Model) diffLine(l diffLine) []string {
	switch l.kind {
	case 'h':
		return []string{m.text(s(stStrong, l.text))}
	case 'n':
		return m.prose(stSecond, l.text)
	case '@', 'm':
		return []string{m.text(s(stSecond, l.text))}
	case '+':
		st := theme.Fg(theme.DiffAddInk).On(theme.DiffAddBg)
		return []string{m.pt.line(st, s(st, "  "+l.text))}
	case '-':
		st := theme.Fg(theme.DiffDelInk).On(theme.DiffDelBg)
		return []string{m.pt.line(st, s(st, "  "+l.text))}
	}
	return []string{m.text(s(stPlain, l.text))}
}
