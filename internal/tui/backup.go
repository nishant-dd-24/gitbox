package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/nishant-dd-24/gitbox/internal/app"
)

// The backup screen (Managed Mode, D-086 r): where the backup to GitHub
// stands, signing in, which starts it, and earlier backups to bring back
// or delete. The workbench says in a line how it stands.

type backupDoneMsg struct {
	text string
	err  error
	// signIn: only the sign-in is over, not something the screen waits for.
	signIn bool
}

type backupView struct {
	sel     int
	busy    string
	sure    string // the backup whose deletion waits for a yes
	result  string
	failed  error
	signing bool
	dbs     []app.Database
}

type databasesMsg struct {
	all []app.Database
	err error
}

// loadDatabases asks for the project's databases, which this screen shows
// too: GitHub gets them only as copies.
func (m *Model) loadDatabases() tea.Cmd {
	if m.o.Databases == nil {
		return nil
	}
	ctx, list := m.ctx, m.o.Databases.List
	return func() tea.Msg {
		m.calls.Add(1)
		defer m.calls.Done()
		all, err := list(ctx)
		return databasesMsg{all, err}
	}
}

// databaseStep makes the first database of which only the copy is here, or
// else copies them all.
func (m *Model) databaseStep() tea.Cmd {
	bv, link := &m.bak, m.o.Databases
	var do []app.Database
	for _, d := range bv.dbs {
		if !d.Here {
			do = []app.Database{d}
			break
		}
		do = append(do, d)
	}
	if link == nil || len(do) == 0 {
		return nil
	}
	bv.busy, bv.result, bv.failed = "Working on "+do[0].Path+"…", "", nil
	ctx := m.ctx
	return m.background(func() tea.Msg {
		said := ""
		for _, d := range do {
			step := link.Copy
			if !d.Here {
				step = link.Make
			}
			if err := step(ctx, d.Path); err != nil {
				return backupDoneMsg{err: err}
			}
			said += d.Did() + " "
		}
		return backupDoneMsg{text: said}
	})
}

func (m *Model) openBackup() {
	m.overlay = overBackup
	m.bak.sure, m.bak.result, m.bak.failed = "", "", nil
}

// backupLines are the workbench's words on the backup.
func (m *Model) backupLines() []string {
	if m.o.Backup == nil {
		return nil
	}
	s := m.o.Backup.State()
	st := stWarn
	if s.Safe() {
		st = stSecond
	}
	words := s.Words()
	b := m.prose(st, words[0])
	switch n := len(s.Earlier); {
	case n > 0 && s.Earlier[0].Local:
		b = append(b, m.prose(stWarn, "Typing that was never saved in "+s.Editor+" is still here: s shows it.")...)
	case n > 0:
		them := "them"
		if n == 1 {
			them = "it"
		}
		b = append(b, m.prose(stWarn, plural(n, "earlier backup")+" of your work on GitHub: s shows "+them+".")...)
	case s.Account == "" && s.CanSign:
		b = append(b, m.prose(stSecond, "s signs in.")...)
	}
	return b
}

func (m *Model) backupSignIn() tea.Cmd {
	if m.bak.signing || m.signIn != nil {
		return nil
	}
	m.bak.signing, m.bak.result, m.bak.failed = true, "", nil
	ctx, sign := m.ctx, m.o.Backup.SignIn
	// Not one at a time with the rest: it waits for the user's phone.
	return func() tea.Msg {
		m.calls.Add(1)
		defer m.calls.Done()
		return backupDoneMsg{err: sign(ctx), signIn: true}
	}
}

func (m *Model) backupKey(key string) tea.Cmd {
	bv, link := &m.bak, m.o.Backup
	if key == "esc" || key == "s" && m.signIn == nil && link.State().Account != "" {
		if bv.sure != "" {
			bv.sure = ""
			return nil
		}
		m.overlay = overNone
		return nil
	}
	if key == "q" {
		return tea.Quit
	}
	if bv.busy != "" {
		return nil
	}
	if m.signIn != nil {
		if key == "n" {
			link.Later()
		}
		return nil
	}
	st := link.State()
	if bv.sel >= len(st.Earlier) {
		bv.sel = max(len(st.Earlier)-1, 0)
	}
	if bv.sure != "" {
		if key == "y" {
			id := bv.sure
			_, done := app.EarlierBackup{}.Drop()
			bv.sure, bv.busy = "", "Deleting the backup on GitHub…"
			if e := st.With(id); e != nil && e.Local {
				_, done = e.Drop()
				bv.busy = "Leaving the text out…"
			}
			ctx := m.ctx
			return m.background(func() tea.Msg {
				if err := link.Delete(ctx, id); err != nil {
					return backupDoneMsg{err: err}
				}
				return backupDoneMsg{text: done}
			})
		}
		bv.sure = ""
		return nil
	}
	switch key {
	case "s", "enter":
		if st.Account == "" && st.CanSign && (key == "s" || len(st.Earlier) == 0) {
			return m.backupSignIn()
		}
		if key == "enter" && len(st.Earlier) > 0 {
			id := st.Earlier[bv.sel].ID
			bv.busy, bv.result, bv.failed = "Bringing the backup back…", "", nil
			ctx := m.ctx
			return m.background(func() tea.Msg {
				mv, err := link.BringBack(ctx, id)
				if err != nil {
					return backupDoneMsg{err: err}
				}
				return backupDoneMsg{text: app.Brought(mv)}
			})
		}
	case "o":
		if st.Account != "" {
			bv.busy, bv.result, bv.failed = "Making a last backup and signing out of GitHub…", "", nil
			ctx := m.ctx
			return m.background(func() tea.Msg { return backupDoneMsg{err: link.SignOut(ctx)} })
		}
	case "d":
		return m.databaseStep()
	case "up", "k":
		bv.sel = max(bv.sel-1, 0)
	case "down", "j":
		bv.sel = min(bv.sel+1, max(len(st.Earlier)-1, 0))
	case "x":
		if len(st.Earlier) > 0 {
			bv.sure, bv.result, bv.failed = st.Earlier[bv.sel].ID, "", nil
		}
	}
	return nil
}

func (m *Model) gotBackupDone(msg backupDoneMsg) tea.Cmd {
	if msg.signIn {
		m.bak.signing = false
		if msg.err != nil {
			m.bak.failed = msg.err
		}
		return nil
	}
	m.bak.busy, m.bak.result, m.bak.failed = "", msg.text, msg.err
	m.act.stale = true
	return tea.Batch(m.loadStatus(), m.loadDatabases())
}

func (m *Model) backupHints() []string {
	h := m.backupKeys()
	if n := len(m.bak.dbs); n > 0 && m.bak.busy == "" && m.signIn == nil && m.bak.sure == "" {
		what := "d copy the database"
		for _, d := range m.bak.dbs {
			if !d.Here {
				what = "d make the database"
			}
		}
		h = append([]string{what}, h...)
	}
	return h
}

func (m *Model) backupKeys() []string {
	st := m.o.Backup.State()
	switch {
	case m.bak.busy != "":
		return []string{"ctrl+c stop and quit"}
	case m.signIn != nil:
		return []string{"n not now", "esc close, the code stays"}
	case m.bak.sure != "":
		if e := st.With(m.bak.sure); e != nil && e.Local {
			return []string{"y do without it", "esc go back"}
		}
		return []string{"y delete it", "esc keep it"}
	case st.Account == "" && st.CanSign && len(st.Earlier) > 0:
		return []string{"s sign in to GitHub", "↑↓ choose", "enter bring back", "x do without", "esc close"}
	case st.Account == "" && st.CanSign:
		return []string{"s sign in to GitHub", "esc close"}
	case len(st.Earlier) > 0:
		return []string{"↑↓ choose", "enter bring back", "x delete", "o sign out", "esc close"}
	case st.Account != "":
		return []string{"o sign out of GitHub", "esc close"}
	}
	return []string{"esc close"}
}

func (m *Model) backupBody() []string {
	bv := &m.bak
	st := m.o.Backup.State()
	b := []string{m.text(s(stStrong, "Backup to GitHub")), m.pt.line(m.base())}
	blank := func() { b = append(b, m.pt.line(m.base())) }
	if bv.busy != "" {
		return append(b, m.text(s(stSecond, bv.busy)))
	}
	if bv.failed != nil {
		b = append(b, m.problem(bv.failed)...)
		blank()
	}
	if bv.result != "" {
		b = append(b, m.prose(stOk, bv.result)...)
		blank()
	}
	if si := m.signIn; si != nil {
		b = append(b, m.prose(stPlain, "Sign in to GitHub on your phone, not on this computer:")...)
		blank()
		b = append(b, m.text(s(stSecond, "Open   "), s(stStrong, si.uri)))
		b = append(b, m.text(s(stSecond, "Enter  "), s(stAccent.Strong(), si.code)))
		blank()
		b = append(b, m.prose(stSecond, fmt.Sprintf("The code works until %s. You can go on working meanwhile.", si.expires.Local().Format("15:04")))...)
		blank()
		return append(b, m.prose(stPlain, app.ExplainBackup(st.Repo, st.Editor))...)
	}
	for i, w := range st.Words() {
		style := stPlain
		if i == 0 && !st.Safe() {
			style = stWarn
		}
		b = append(b, m.prose(style, w)...)
	}
	if st.Branch != "" {
		b = append(b, m.prose(stSecond, "The branch is "+st.Branch+".")...)
	}
	if m.o.Explain || st.Account == "" {
		blank()
		b = append(b, m.prose(stSecond, app.ExplainBackup(st.Repo, st.Editor))...)
	}
	if len(bv.dbs) > 0 {
		blank()
		for _, d := range bv.dbs {
			b = append(b, m.prose(stSecond, d.Words())...)
		}
	}
	if len(st.Earlier) == 0 {
		return b
	}
	blank()
	b = append(b, m.text(s(stStrong, "Earlier backups of yours")))
	sel := min(bv.sel, len(st.Earlier)-1)
	for i, e := range st.Earlier {
		what := "from another PC or folder"
		switch {
		case e.Local:
			what = "typing here that was never saved"
		case e.Here:
			what = "of a session here that was cut off"
		}
		b = append(b, m.row(i == sel, s(stPlain, e.Time.Local().Format("2006-01-02 15:04")), s(stSecond, "  "+what)))
	}
	blank()
	if bv.sure != "" {
		if st.Earlier[sel].Local {
			explain, _ := st.Earlier[sel].Drop()
			return append(b, m.prose(stWarn, explain+" Press y to do without it.")...)
		}
		return append(b, m.prose(stDanger, app.ExplainDeleteBackup+" Press y to delete it.")...)
	}
	b = append(b, m.prose(stPlain, st.Earlier[sel].Words(st.Editor))...)
	if m.o.Explain && !st.Earlier[sel].Local {
		b = append(b, m.prose(stSecond, app.ExplainBringBack)...)
	}
	return b
}
