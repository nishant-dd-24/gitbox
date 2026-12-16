package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// The recovery screen (PLAN 15.4): this workspace's recovery snapshots,
// newest first, and any interrupted session not yet reviewed. A snapshot
// can be looked at, restored into a new folder (the workspace is never
// touched) or discarded after its id is typed. The command line keeps
// the snapshots; the screen only asks it.

// Recovery is what the interface can do with this workspace's recovery
// snapshots. Its calls run off the screen, one at a time with the
// workspace's operations.
type Recovery interface {
	State() (*RecoveryState, error)
	Details(id string) ([]string, error)
	Restore(id string) (dest string, err error)
	Discard(id string) error
}

// RecoveryState is what the recovery screen lists.
type RecoveryState struct {
	Snapshots []Snapshot // newest first
	// Interrupted are sessions of this workspace that ended without
	// finishing, in words; their work is reviewed at the next session.
	Interrupted []string
}

// Snapshot is one recovery snapshot, in words.
type Snapshot struct {
	ID      string
	When    time.Time
	Why     string // why it was taken
	Summary string // its files, size and branch
	Usable  bool   // its manifest reads; Problem says why not
	Problem string
}

// outstanding is how much interrupted work the state holds: sessions
// not yet reviewed and snapshots kept from them.
func (r *RecoveryState) outstanding() int {
	if r == nil {
		return 0
	}
	n := len(r.Interrupted)
	for _, s := range r.Snapshots {
		if s.Why == WhyInterrupted {
			n++
		}
	}
	return n
}

// WhyInterrupted is the Why of a snapshot kept from an interrupted
// session.
const WhyInterrupted = "kept from an interrupted session"

type recoveryMsg struct {
	state *RecoveryState
	err   error
}

type recoveryDetailsMsg struct {
	id    string
	lines []string
	err   error
}

type recoveryDoneMsg struct {
	text string
	err  error
}

type recoveryView struct {
	seen    bool // the first reading arrived
	state   *RecoveryState
	err     error
	loading bool
	sel     int

	details   []string // the open snapshot's details; nil in the list
	detailID  string
	detailErr error
	top       int

	confirm *field // the typed id, while discarding
	busy    string
	result  string
	failed  error
}

func (m *Model) loadRecovery() tea.Cmd {
	if m.o.Recovery == nil || m.rec.loading {
		return nil
	}
	m.rec.loading = true
	r := m.o.Recovery
	return m.background(func() tea.Msg {
		st, err := r.State()
		return recoveryMsg{st, err}
	})
}

func (m *Model) openRecovery() tea.Cmd {
	m.overlay = overRecovery
	m.rec.details, m.rec.confirm, m.rec.result, m.rec.failed, m.rec.busy = nil, nil, "", nil, ""
	return m.loadRecovery()
}

func (m *Model) gotRecovery(msg recoveryMsg) {
	m.rec.loading = false
	m.rec.state, m.rec.err = msg.state, msg.err
	if msg.state != nil {
		m.rec.sel = min(m.rec.sel, max(len(msg.state.Snapshots)-1, 0))
		if n := msg.state.outstanding(); n > 0 && !m.rec.seen && m.overlay != overRecovery {
			m.say(true, "Work from an interrupted session is kept. R reviews it.")
		}
	}
	m.rec.seen = true
}

func (m *Model) selectedSnapshot() *Snapshot {
	st := m.rec.state
	if st == nil || m.rec.sel >= len(st.Snapshots) {
		return nil
	}
	return &st.Snapshots[m.rec.sel]
}

// confirmTail is what the user types to discard a snapshot: the end of
// its id, which tells it from its neighbours.
func confirmTail(id string) string {
	if i := strings.LastIndexByte(id, '-'); i >= 0 && i < len(id)-1 {
		return id[i+1:]
	}
	return id
}

func (m *Model) recoveryKey(k tea.KeyPressMsg, key string) tea.Cmd {
	rv := &m.rec
	r := m.o.Recovery
	if rv.busy != "" {
		return nil // a restore or discard is running
	}
	if rv.confirm != nil {
		sn := m.selectedSnapshot()
		switch key {
		case "esc":
			rv.confirm = nil
			m.say(false, "Not discarded; nothing was changed.")
		case "enter":
			if sn == nil || rv.confirm.String() != confirmTail(sn.ID) {
				return nil
			}
			rv.confirm, rv.busy = nil, "Discarding "+sn.ID+"…"
			id := sn.ID
			return m.background(func() tea.Msg {
				if err := r.Discard(id); err != nil {
					return recoveryDoneMsg{err: err}
				}
				return recoveryDoneMsg{text: "Discarded recovery snapshot " + id + "."}
			})
		default:
			rv.confirm.key(k)
		}
		return nil
	}
	if rv.result != "" || rv.failed != nil {
		rv.result, rv.failed = "", nil
		if key == "q" {
			return tea.Quit
		}
		return nil
	}
	if rv.details != nil || rv.detailErr != nil {
		switch key {
		case "esc", "left", "h", "backspace":
			rv.details, rv.detailErr, rv.top = nil, nil, 0
			return nil
		case "up", "k":
			rv.top = max(rv.top-1, 0)
			return nil
		case "down", "j":
			rv.top = min(rv.top+1, max(len(rv.details)-1, 0))
			return nil
		}
	} else {
		switch key {
		case "esc", "R":
			m.overlay = overNone
			return nil
		case "up", "k":
			rv.sel = max(rv.sel-1, 0)
			return nil
		case "down", "j":
			if rv.state != nil {
				rv.sel = min(rv.sel+1, max(len(rv.state.Snapshots)-1, 0))
			}
			return nil
		case "enter", "right", "l":
			sn := m.selectedSnapshot()
			if sn == nil {
				return nil
			}
			id := sn.ID
			rv.detailID, rv.details = id, []string{}
			return m.background(func() tea.Msg {
				lines, err := r.Details(id)
				return recoveryDetailsMsg{id, lines, err}
			})
		case "r":
			return m.loadRecovery()
		}
	}
	switch key {
	case "q":
		return tea.Quit
	case "s":
		sn := m.selectedSnapshot()
		if sn == nil || !sn.Usable {
			return nil
		}
		rv.busy = "Restoring " + sn.ID + " into a new folder…"
		id := sn.ID
		return m.background(func() tea.Msg {
			dest, err := r.Restore(id)
			if err != nil {
				return recoveryDoneMsg{err: err}
			}
			return recoveryDoneMsg{text: "Restored " + id + " into " + dest + ". Nothing in the workspace was changed; compare and copy what you need."}
		})
	case "x":
		if m.selectedSnapshot() != nil {
			rv.confirm = newField("")
		}
	}
	return nil
}

func (m *Model) gotRecoveryDone(msg recoveryDoneMsg) tea.Cmd {
	m.rec.busy, m.rec.details, m.rec.detailErr = "", nil, nil
	m.rec.result, m.rec.failed = msg.text, msg.err
	m.act.stale = true
	return m.loadRecovery()
}

func (m *Model) recoveryHints() []string {
	rv := &m.rec
	switch {
	case rv.busy != "":
		return []string{"ctrl+c stop and quit"}
	case rv.confirm != nil:
		return []string{"type the id's end", "enter discard", "esc cancel"}
	case rv.result != "" || rv.failed != nil:
		return []string{"any key back"}
	case rv.details != nil || rv.detailErr != nil:
		return []string{"↑↓ scroll", "s restore", "x discard", "esc back"}
	}
	return []string{"↑↓ choose", "enter look", "s restore", "x discard", "esc close"}
}

func (m *Model) recoveryBody() []string {
	rv := &m.rec
	b := []string{m.text(s(stStrong, "Recovery snapshots")), m.pt.line(m.base())}
	switch {
	case rv.busy != "":
		return append(b, m.text(s(stSecond, rv.busy)))
	case rv.failed != nil:
		return append(b, append([]string{m.text(s(stDanger, "That did not work."))}, m.prose(stPlain, rv.failed.Error())...)...)
	case rv.result != "":
		return append(b, m.prose(stOk, rv.result)...)
	case rv.err != nil:
		return append(b, append([]string{m.text(s(stDanger, "The recovery snapshots could not be read."))}, m.prose(stPlain, rv.err.Error())...)...)
	case rv.state == nil:
		return append(b, m.text(s(stSecond, "Reading the recovery snapshots…")))
	}
	sn := m.selectedSnapshot()
	if rv.confirm != nil && sn != nil {
		b = append(b, m.prose(stDanger, "Discard "+sn.ID+"? It cannot be brought back.")...)
		b = append(b, m.pt.line(m.base()))
		b = append(b, m.text(s(stPlain, "Type "), s(stStrong, confirmTail(sn.ID)), s(stPlain, " to discard it: "), s(stPlain, rv.confirm.tail(20)), s(stAccent, "_")))
		return b
	}
	if rv.details != nil || rv.detailErr != nil {
		if rv.detailErr != nil {
			return append(b, m.prose(stDanger, rv.detailErr.Error())...)
		}
		if len(rv.details) == 0 {
			return append(b, m.text(s(stSecond, "Reading "+rv.detailID+"…")))
		}
		room := max(m.h-3-1-len(b), 1)
		for i := rv.top; i < len(rv.details) && i < rv.top+room; i++ {
			b = append(b, m.text(s(stPlain, rv.details[i])))
		}
		return b
	}
	st := rv.state
	if ex := "A recovery snapshot is a copy of the workspace's files, taken before each change and when a session ends. Restoring writes into a new folder; the workspace is not changed."; m.o.Explain {
		b = append(b, m.prose(stSecond, ex)...)
		b = append(b, m.pt.line(m.base()))
	}
	for _, i := range st.Interrupted {
		b = append(b, m.prose(stWarn, i)...)
	}
	if len(st.Interrupted) > 0 {
		b = append(b, m.pt.line(m.base()))
	}
	if len(st.Snapshots) == 0 {
		return append(b, m.text(s(stSecond, "No recovery snapshots of this workspace.")))
	}
	room := max(m.h-3-1-len(b)-1, 1)
	first := max(0, rv.sel-room+1)
	for i := first; i < len(st.Snapshots) && i < first+room; i++ {
		sn := st.Snapshots[i]
		if !sn.Usable {
			b = append(b, m.row(i == rv.sel, s(stDanger, sn.ID), s(stPlain, "  "+strings.ToUpper(sn.Problem))))
			continue
		}
		why := stSecond
		if sn.Why == WhyInterrupted {
			why = stWarn
		}
		b = append(b, m.row(i == rv.sel, s(stPlain, sn.When.Local().Format("2006-01-02 15:04")), s(why, fmt.Sprintf("  %-32s", sn.Why)), s(stSecond, "  "+sn.Summary)))
	}
	if rv.loading {
		b = append(b, m.text(s(stSecond, "Reading them again…")))
	}
	return b
}
