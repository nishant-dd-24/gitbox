package tui

import (
	"errors"
	"fmt"
	"os/exec"

	tea "charm.land/bubbletea/v2"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// editedMsg says the editor's session ended (D-070).
type editedMsg struct {
	path string
	err  error
}

// edit hands the terminal to the editor's own session for f, or for the
// workspace when f is nil, and takes it back when the editor ends. Not
// while a read holds the workspace: the editor's session would find it
// in use.
func (m *Model) edit(f *gitop.File) tea.Cmd {
	if m.o.Edit == nil || m.o.App == nil || len(m.o.Blocked) > 0 {
		return nil
	}
	if m.loading || (m.diff != nil && m.diff.loading) {
		m.say(false, "Gitbox is reading the workspace. Press e again when it is done.")
		return nil
	}
	path := ""
	if f != nil {
		if f.Worktree == "D" || (f.Index == "D" && (f.Worktree == "." || f.Worktree == "")) {
			m.say(false, textsafe.Line(f.Path, 200)+" was deleted, so there is nothing to open. Discarding the change brings it back.")
			return nil
		}
		path = f.Path
	}
	cmd := m.o.Edit(path)
	if cmd == nil {
		return nil
	}
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return editedMsg{path, err} })
}

// edited takes the terminal back: what the editor's session said is
// shown, and the workspace read again, since the editor changed it.
func (m *Model) edited(msg editedMsg) tea.Cmd {
	m.diff = nil
	before := m.notice
	m.takeNotes()
	said := m.notice != before
	var ee *exec.ExitError
	switch {
	case msg.err == nil:
	case errors.As(msg.err, &ee):
		// The status first, always: what the session said last may be a
		// note of its own and not why it ended, and a narrow screen cuts
		// the line's end.
		text := fmt.Sprintf("The editor's session ended with status %d.", ee.ExitCode())
		if said {
			text += " It said: " + m.notice
		}
		m.say(true, text)
	default:
		m.say(true, "The editor could not be started: "+textsafe.Line(msg.err.Error(), 300))
	}
	return m.loadStatus()
}
