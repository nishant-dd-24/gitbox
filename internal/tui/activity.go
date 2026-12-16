package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// The Activity tab (PLAN 15.3): the checkpoints on the branch you are
// on, and what Gitbox changed, newest first. It only reads.

const (
	activityCheckpoints = 20
	activityEntries     = 30
)

type activityMsg struct {
	log     *gitop.Log
	logErr  error
	entries []activity.Entry
	bad     int
	err     error
}

type activityView struct {
	loaded  bool
	stale   bool
	loading bool
	msg     activityMsg
	top     int
}

func (m *Model) loadActivity() tea.Cmd {
	if m.o.App == nil || m.act.loading || len(m.o.Blocked) > 0 {
		return nil
	}
	m.act.loading, m.act.stale = true, false
	ctx, a, read := m.ctx, m.o.App, m.o.Activity
	empty := m.status != nil && m.status.Head == ""
	return m.background(func() tea.Msg {
		var msg activityMsg
		if !empty {
			msg.log, msg.logErr = a.History(ctx, "HEAD", activityCheckpoints)
		}
		if read != nil {
			msg.entries, msg.bad, msg.err = read(activityEntries)
		}
		return msg
	})
}

// showTab moves to tab, reading the activity when it is shown and out
// of date.
func (m *Model) showTab(tab int) tea.Cmd {
	m.tab = tab
	if tab == tabActivity && (!m.act.loaded || m.act.stale) {
		return m.loadActivity()
	}
	return nil
}

func (m *Model) gotActivity(msg activityMsg) {
	m.act.loading, m.act.loaded, m.act.msg = false, true, msg
	m.act.top = min(m.act.top, max(len(m.activityLines())-1, 0))
}

func (m *Model) activityKey(key string) tea.Cmd {
	n := len(m.activityLines())
	switch key {
	case "up", "k":
		m.act.top = max(m.act.top-1, 0)
	case "down", "j":
		m.act.top = min(m.act.top+1, max(n-1, 0))
	case "space", "pgdown":
		m.act.top = min(m.act.top+m.h/2, max(n-1, 0))
	case "pgup":
		m.act.top = max(m.act.top-m.h/2, 0)
	case "r":
		return m.loadActivity()
	}
	return nil
}

func (m *Model) activityBody() []string {
	b := m.activityLines()
	if m.act.top > 0 && m.act.top < len(b) {
		b = append([]string{m.text(s(stSecond, fmt.Sprintf("… %d lines above", m.act.top)))}, b[m.act.top:]...)
	}
	return b
}

func (m *Model) activityLines() []string {
	switch {
	case m.o.App == nil:
		return []string{m.text(s(stSecond, "Nothing to show: no sandbox can start here."))}
	case !m.act.loaded:
		return []string{m.text(s(stSecond, "Reading the activity…"))}
	}
	msg := m.act.msg
	var b []string
	where := "this branch"
	if m.status != nil && m.status.Branch != "" {
		where = m.status.Branch
	}
	b = append(b, m.text(s(stStrong, "Checkpoints on "+where)))
	switch {
	case m.status != nil && m.status.Head == "":
		b = append(b, m.text(s(stSecond, "No checkpoints yet.")))
	case msg.logErr != nil:
		b = append(b, m.problem(msg.logErr)...)
	case msg.log == nil || len(msg.log.Commits) == 0:
		b = append(b, m.text(s(stSecond, "No checkpoints yet.")))
	default:
		for _, c := range msg.log.Commits {
			b = append(b, m.text(s(stAccent, short(c.ID)), s(stSecond, "  "+time.Unix(c.When, 0).Local().Format("2006-01-02 15:04")), s(stPlain, "  "+c.Subject)))
		}
		if msg.log.More {
			b = append(b, m.text(s(stSecond, fmt.Sprintf("Older checkpoints are not shown; the newest %d are.", activityCheckpoints))))
		}
	}
	b = append(b, m.pt.line(m.base()), m.text(s(stStrong, "What Gitbox changed")))
	switch {
	case msg.err != nil:
		b = append(b, m.prose(stWarn, "The history of changes could not be read: "+msg.err.Error())...)
	case len(msg.entries) == 0:
		b = append(b, m.prose(stSecond, "Nothing recorded yet. Gitbox records each change it makes from now on.")...)
	}
	for _, e := range msg.entries {
		b = append(b, m.text(s(stSecond, e.Time.Local().Format("2006-01-02 15:04")+"  "), s(stPlain, e.Summary)))
		b = append(b, m.prose(stSecond, "    "+strings.Join(app.ActivityFacts(e), " · "))...)
		if e.Undo != "" {
			label := "Undo: "
			if e.Reversible == activity.No {
				label = "Why not: "
			}
			b = append(b, m.prose(stSecond, "    "+label+e.Undo)...)
		}
	}
	switch {
	case msg.bad == 1:
		b = append(b, m.prose(stWarn, "1 entry in the history could not be read and was left out.")...)
	case msg.bad > 1:
		b = append(b, m.prose(stWarn, fmt.Sprintf("%d entries in the history could not be read and were left out.", msg.bad))...)
	}
	if m.act.loading {
		b = append(b, m.text(s(stSecond, "Reading the activity again…")))
	}
	return b
}
