package tui

import (
	"fmt"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
)

// The Inspector tab (PLAN 15.5): what isolates this session's Git
// operations, how the last sandbox was taken apart, and, on request, the
// host check run again. It changes nothing.

// The contract and teardowns are the command line's words (uiview).
type (
	Contract     = uiview.Contract
	ContractRow  = uiview.ContractRow
	Teardown     = uiview.Teardown
	TeardownStep = uiview.TeardownStep
)

// Ledger brings each sandbox's teardown to the screen as it happens;
// the command line hands it to the sessions it starts.
type Ledger struct {
	mu      sync.Mutex
	send    func(tea.Msg)
	pending []Teardown
}

type teardownMsg struct{ t Teardown }

// Add records a teardown; before the screen starts it waits for it.
func (l *Ledger) Add(t Teardown) {
	if l == nil {
		return
	}
	t = t.Clean()
	l.mu.Lock()
	send := l.send
	if send == nil {
		l.pending = append(l.pending, t)
	}
	l.mu.Unlock()
	if send != nil {
		send(teardownMsg{t})
	}
}

func (l *Ledger) attach(send func(tea.Msg)) []Teardown {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.send = send
	p := l.pending
	l.pending = nil
	return p
}

type diagMsg struct {
	lines []string
	err   error
}

type inspectorView struct {
	details bool // the technical details, for a beginner who asked
	top     int

	sandboxes, broken int
	last              *Teardown

	diag    []string
	diagErr error
	diagRun bool
}

func (m *Model) gotTeardown(t Teardown) {
	iv := &m.insp
	iv.sandboxes++
	iv.last = &t
	if !t.Destroyed {
		iv.broken++
		m.say(true, "The sandbox for "+t.What+" was NOT fully taken apart. 3 Inspector shows what is left; gitbox --cleanup removes it.")
	}
}

// showDetails: a beginner sees a summary unless they ask; behind the
// host check everyone sees everything, since that is all there is to do.
func (m *Model) showDetails() bool {
	return m.insp.details || m.level != config.Beginner || len(m.o.Blocked) > 0
}

func (m *Model) inspectorKey(key string) tea.Cmd {
	iv := &m.insp
	n := len(m.inspectorLines())
	switch key {
	case "up", "k":
		iv.top = max(iv.top-1, 0)
	case "down", "j":
		iv.top = min(iv.top+1, max(n-1, 0))
	case "space", "pgdown":
		iv.top = min(iv.top+m.h/2, max(n-1, 0))
	case "pgup":
		iv.top = max(iv.top-m.h/2, 0)
	case "t":
		if m.level == config.Beginner && len(m.o.Blocked) == 0 {
			iv.details, iv.top = !iv.details, 0
		}
	case "c":
		if m.o.Diagnose == nil || iv.diagRun {
			return nil
		}
		iv.diagRun, iv.diag, iv.diagErr = true, nil, nil
		d := m.o.Diagnose
		return m.background(func() tea.Msg {
			lines, err := d()
			for i, l := range lines {
				lines[i] = textsafe.Line(l, 200)
			}
			return diagMsg{lines, err}
		})
	}
	return nil
}

func (m *Model) inspectorHints() []string {
	k := []string{"↑↓ scroll"}
	if m.level == config.Beginner && len(m.o.Blocked) == 0 {
		if m.insp.details {
			k = append(k, "t fewer details")
		} else {
			k = append(k, "t technical details")
		}
	}
	if m.o.Diagnose != nil {
		k = append(k, "c check the host again")
	}
	return append(k, "1 workbench", "q quit")
}

func (m *Model) inspectorBody() []string {
	b := m.inspectorLines()
	top := min(m.insp.top, max(len(b)-1, 0))
	if top > 0 {
		b = append([]string{m.text(s(stSecond, fmt.Sprintf("… %d lines above", top)))}, b[top:]...)
	}
	return b
}

func (m *Model) inspectorLines() []string {
	c := m.o.Contract
	b := []string{m.text(s(stStrong, "This session")), m.pt.line(m.base())}
	blocked := len(m.o.Blocked) > 0
	var unenforced []string
	if c != nil {
		for _, r := range c.Rows {
			if !r.Enforced {
				unenforced = append(unenforced, r.What)
			}
		}
	}

	// The summary every level sees.
	switch {
	case blocked:
		b = append(b, m.prose(stDanger, "No sandbox can start here: the host check failed. Nothing runs until it passes.")...)
	case m.o.Trusted != nil:
		b = append(b, m.prose(stWarn, m.o.Trusted.Name()+", on "+m.o.Trusted.Path+".")...)
		for i, f := range m.o.Trusted.Facts {
			st := stPlain
			if i == len(m.o.Trusted.Facts)-1 {
				st = stWarn
			}
			b = append(b, m.prose(st, f)...)
		}
		if c != nil {
			b = append(b, m.prose(stPlain, fmt.Sprintf("Uploads and fetches run in a sandbox (%s, %s profile) that holds only a copy made for them.", c.Backend, c.Profile))...)
			if len(unenforced) > 0 {
				b = append(b, m.prose(stWarn, "Not enforced on this host for that sandbox: "+strings.Join(unenforced, ", ")+".")...)
			}
		} else if !m.managed() {
			b = append(b, m.prose(stSecond, "This repository has no GitHub repository, so nothing is uploaded or fetched.")...)
		}
	case c != nil:
		b = append(b, m.prose(stPlain, fmt.Sprintf("Each Git operation runs in its own sandbox (%s, %s profile), which is taken apart when the operation ends.", c.Backend, c.Profile))...)
		if len(unenforced) > 0 {
			b = append(b, m.prose(stWarn, "Not enforced on this host: "+strings.Join(unenforced, ", ")+".")...)
		} else {
			b = append(b, m.prose(stPlain, "Every protection of the profile is enforced on this host.")...)
		}
	}
	iv := &m.insp
	switch {
	case iv.last == nil && !blocked && !m.managed():
		b = append(b, m.prose(stSecond, "No sandbox has ended yet in this session.")...)
	case iv.last != nil && iv.last.Destroyed:
		b = append(b, m.prose(stOk, fmt.Sprintf("The last sandbox (%s, %s) was taken apart and each step checked: %s.",
			iv.last.What, iv.last.Ended.Local().Format("15:04:05"), stepCounts(iv.last.Steps)))...)
	case iv.last != nil:
		b = append(b, m.prose(stDanger, fmt.Sprintf("The last sandbox (%s, %s) was NOT fully taken apart: %s. gitbox --cleanup removes what is left.",
			iv.last.What, iv.last.Ended.Local().Format("15:04:05"), stepCounts(iv.last.Steps)))...)
	}
	if iv.broken > 0 && (iv.last == nil || iv.last.Destroyed) {
		b = append(b, m.prose(stDanger, plural(iv.broken, "earlier sandbox")+" of this session was NOT fully taken apart. gitbox --cleanup removes what is left.")...)
	}

	if m.showDetails() {
		b = append(b, m.inspectorDetails(c)...)
	}
	// What the sandbox reported holds its warnings, so every level sees it.
	if m.o.Notes != nil {
		if all := m.o.Notes.All(); len(all) > 0 {
			b = append(b, m.pt.line(m.base()), m.text(s(stStrong, "What the sandbox reported")))
			for _, n := range all {
				b = append(b, m.prose(stPlain, n)...)
			}
		}
	}
	b = append(b, m.diagLines()...)
	return b
}

func stepCounts(steps []TeardownStep) string {
	n := map[string]int{}
	for _, s := range steps {
		n[s.State]++
	}
	var parts []string
	for _, st := range []string{"done", "SKIPPED", "FAILED", "TIMED OUT"} {
		if n[st] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n[st], strings.ToLower(st)))
		}
	}
	if len(parts) == 0 {
		return "no steps"
	}
	return strings.Join(parts, ", ")
}

func (m *Model) inspectorDetails(c *Contract) []string {
	b := []string{m.pt.line(m.base())}
	expl := "on"
	if !m.o.Explain {
		expl = "off, warnings still shown"
	}
	mode := "Isolated: each operation in its own sandbox"
	if m.o.Trusted != nil {
		mode = m.o.Trusted.GitRuns()
	}
	sandbox := m.o.Sandbox
	if len(m.o.Blocked) > 0 {
		sandbox = "none: the host check failed"
	}
	for _, kv := range [][2]string{
		{"Repository", m.o.Repo},
		{"Mode", mode},
		{"Sandbox", sandbox},
		{"Experience level", m.level},
		{"Explanations", expl},
		{"Colours", m.pt.p.String()},
		{"Gitbox", m.o.Version},
	} {
		b = append(b, m.text(s(stSecond, fmt.Sprintf("%-18s", kv[0])), s(stPlain, kv[1])))
	}
	if c != nil {
		b = append(b, m.pt.line(m.base()),
			m.text(s(stStrong, "Protections"), s(stSecond, ", as the host check found them at "+c.Checked.Local().Format("15:04:05"))))
		for _, r := range c.Rows {
			if r.Enforced {
				b = append(b, m.text(s(stOk, fmt.Sprintf("%-14s", "enforced")), s(stPlain, r.What)))
			} else {
				b = append(b, m.text(s(stWarn, fmt.Sprintf("%-14s", "NOT ENFORCED")), s(stPlain, r.What)))
			}
		}
		if len(c.Limits) > 0 {
			b = append(b, m.pt.line(m.base()), m.text(s(stStrong, "Limits")))
			for _, l := range c.Limits {
				b = append(b, m.prose(stPlain, l)...)
			}
		}
		b = append(b, m.pt.line(m.base()), m.text(s(stStrong, "Network")))
		b = append(b, m.prose(stPlain, "Operations that only read or change files have no network. Upload and get latest reach GitHub only through Gitbox's broker, which holds the sign-in outside the sandbox.")...)
	}
	if t := m.insp.last; t != nil {
		b = append(b, m.pt.line(m.base()),
			m.text(s(stStrong, "How the last sandbox was taken apart"), s(stSecond, " ("+t.What+", "+t.Ended.Local().Format("15:04:05")+")")))
		for _, st := range t.Steps {
			style := stOk
			switch st.State {
			case "SKIPPED":
				style = stWarn
			case "FAILED", "TIMED OUT":
				style = stDanger
			}
			line := st.Name
			if st.Tries > 1 {
				line += fmt.Sprintf(" (%d tries)", st.Tries)
			}
			if st.Err != "" {
				line += ": " + st.Err
			}
			b = append(b, m.text(s(style, fmt.Sprintf("%-10s", st.State)), s(stPlain, line)))
		}
		b = append(b, m.text(s(stSecond, fmt.Sprintf("Sandboxes taken apart this session: %d", m.insp.sandboxes))))
	}
	return b
}

func (m *Model) diagLines() []string {
	iv := &m.insp
	if !iv.diagRun && iv.diag == nil && iv.diagErr == nil {
		return nil
	}
	b := []string{m.pt.line(m.base()), m.text(s(stStrong, "Host check"))}
	switch {
	case iv.diagErr != nil:
		return append(b, m.prose(stDanger, "The host check could not run: "+textsafe.Line(iv.diagErr.Error(), 200))...)
	case iv.diag == nil:
		return append(b, m.text(s(stSecond, "Checking the host…")))
	}
	for _, l := range iv.diag {
		b = append(b, m.text(s(stPlain, l)))
	}
	return b
}
