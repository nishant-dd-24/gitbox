// Package tui is Gitbox's terminal interface (PLAN 15, D-066). It is a
// host program that shows and asks: every Git operation is an
// internal/app call, run in its own sandbox, and it holds no security
// logic. It draws with internal/tui/theme only.
package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/tui/theme"
)

// Tabs, in the order of their number keys.
const (
	tabWork = iota
	tabActivity
	tabInspector
	tabCount
)

var tabNames = [tabCount]string{"Workbench", "Activity", "Inspector"}

// Overlays take the body while open.
const (
	overNone = iota
	overLevel
	overHelp
	overPalette
	overAction
	overBranches
	overRecovery
	overBackup
)

// Workspace is what the TUI asks of internal/app; *app.App has it, and
// tests use a stand-in.
type Workspace interface {
	Status(ctx context.Context) (*gitop.Status, error)
	Changes(ctx context.Context, staged bool, paths []string) (*gitop.Diff, error)
	PlanCheckpoint(ctx context.Context, paths []string) (*app.CheckpointPlan, error)
	Checkpoint(ctx context.Context, p *app.CheckpointPlan, message string) (*gitop.Saved, error)
	PlanUpload(ctx context.Context, fetch bool) (*app.SyncPlan, error)
	Upload(ctx context.Context, p *app.SyncPlan) (*gitop.Moved, error)
	GetLatestNow(ctx context.Context) (*gitop.Moved, *gitop.Log, error)
	Branches(ctx context.Context) (*gitop.Branches, error)
	PlanSwitch(ctx context.Context, branch string) (*app.SwitchPlan, error)
	Switch(ctx context.Context, p *app.SwitchPlan) (*gitop.Moved, error)
	NewBranch(ctx context.Context, branch, from string) (*gitop.Moved, error)
	History(ctx context.Context, rev string, limit int) (*gitop.Log, error)
	PlanDiscard(ctx context.Context, paths []string) (*app.DiscardPlan, error)
	Discard(ctx context.Context, p *app.DiscardPlan) (*gitop.Status, error)
	DeleteBranch(ctx context.Context, branch string, force bool) (*gitop.Moved, error)
}

// Model is the TUI's state. It changes only in Update.
type Model struct {
	o   Options
	ctx context.Context
	pt  painter
	h   int

	tab     int
	overlay int
	level   string
	chosen  bool

	levelSel int
	query    string
	palSel   int
	action   app.Operation

	status    *gitop.Status
	statusErr error
	loading   bool
	// watched is the repository's state as last read (Trusted Mode).
	watched   string
	watchSeen bool
	fileSel   int
	marked    map[string]bool // files chosen for the next checkpoint
	diff      *diffView
	flow      *flow
	signIn    *signInMsg

	branches  *gitop.Branches
	branchErr error
	branchSel int
	naming    *field // a new branch's name, while it is typed

	act  activityView
	rec  recoveryView
	bak  backupView
	insp inspectorView

	notice     string
	noticeWarn bool

	// calls counts the app calls still running, so Run can wait for
	// their sandboxes to be cleaned up before Gitbox exits.
	calls      sync.WaitGroup
	oneAtATime sync.Mutex
}

type statusMsg struct {
	s   *gitop.Status
	err error
}

// notesMsg says a session wrote a note.
type notesMsg struct{}

type levelSavedMsg struct {
	level string
	err   error
}

// New makes the model; Run starts it.
func New(ctx context.Context, o Options) *Model {
	m := &Model{o: o, ctx: ctx, pt: painter{p: o.Profile}, level: o.Level, chosen: o.LevelChosen}
	if m.level == "" {
		m.level = config.Beginner
	}
	if !m.chosen && len(o.Blocked) == 0 {
		m.overlay = overLevel
		m.levelSel = 0
	}
	return m
}

// Init reads the workspace.
func (m *Model) Init() tea.Cmd {
	if len(m.o.Blocked) > 0 {
		return m.loadStatus()
	}
	return tea.Batch(m.loadStatus(), m.loadRecovery(), m.watch(0))
}

// watchMsg is the repository's state, read in Trusted Mode, and how
// long reading it took.
type watchMsg struct {
	state string
	took  time.Duration
}

// watch reads the repository's state after wait. In Trusted Mode Git
// runs as the user and starts no sandbox, so the read does not wait for
// running calls.
func (m *Model) watch(wait time.Duration) tea.Cmd {
	read := m.o.Watch
	if read == nil || m.o.App == nil {
		return nil
	}
	got := func(time.Time) tea.Msg {
		start := time.Now()
		s, err := read()
		if err != nil {
			s = "" // unreadable: the status read says why
		}
		return watchMsg{s, time.Since(start)}
	}
	if wait == 0 {
		return func() tea.Msg { return got(time.Time{}) }
	}
	return tea.Tick(wait, got)
}

// gotWatch reads the status again when the state changed since it was
// last read, and reads the state again later.
func (m *Model) gotWatch(msg watchMsg) tea.Cmd {
	every := m.o.WatchEvery
	if every <= 0 {
		every = 2 * time.Second
	}
	// A large repository's status is slow: its looks are spaced so that
	// they take a tenth of the time at most.
	next := m.watch(max(every, 10*msg.took))
	// The first look reads the status too: the screen may have read it
	// before this look and missed a change made in between.
	if m.watchSeen && msg.state == m.watched {
		return next
	}
	load := m.loadStatus()
	if load == nil {
		return next // a read is running; the next look tries again
	}
	m.watched, m.watchSeen = msg.state, true
	return tea.Batch(next, load)
}

func (m *Model) loadStatus() tea.Cmd {
	if m.o.App == nil || m.loading || len(m.o.Blocked) > 0 {
		return nil
	}
	m.loading = true
	ctx, a := m.ctx, m.o.App
	return m.background(func() tea.Msg {
		st, err := a.Status(ctx)
		return statusMsg{st, err}
	})
}

// background runs an app call off the screen's goroutine. It is counted
// only once it starts: a command Bubbletea drops at quitting never runs,
// and one that starts after quitting finds its context ended. Calls run
// one at a time: each is a sandbox that holds the workspace, and a
// second would find it in use (D-053).
func (m *Model) background(f func() tea.Msg) tea.Cmd {
	return func() tea.Msg {
		m.calls.Add(1)
		defer m.calls.Done()
		m.oneAtATime.Lock()
		defer m.oneAtATime.Unlock()
		return f()
	}
}

// Update handles one message.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.pt.w, m.h = msg.Width, msg.Height
	case statusMsg:
		m.loading = false
		m.status, m.statusErr = msg.s, msg.err
		if msg.s != nil {
			m.fileSel = min(m.fileSel, max(len(msg.s.Files)-1, 0))
			m.keepMarks(msg.s)
		}
		m.takeNotes()
	case diffMsg:
		m.gotDiff(msg)
		m.takeNotes()
	case flowMsg:
		cmd := m.gotFlow(msg)
		m.takeNotes()
		return m, cmd
	case branchesMsg:
		m.branches, m.branchErr = msg.b, msg.err
		m.takeNotes()
	case signInMsg:
		if msg.ended {
			m.signIn = nil
			if m.overlay == overBackup && m.bak.failed == nil && len(m.o.Backup.State().Earlier) == 0 {
				m.overlay = overNone
			}
		} else {
			m.signIn = &msg
			// A code that no operation on the screen waits for.
			if m.o.Backup != nil && m.overlay == overNone && (m.flow == nil || m.flow.stage != flowWorking) {
				m.openBackup()
			}
		}
	case databasesMsg:
		if msg.err == nil {
			m.bak.dbs = msg.all
		}
	case backupDoneMsg:
		cmd := m.gotBackupDone(msg)
		m.takeNotes()
		return m, cmd
	case notesMsg:
		m.takeNotes()
	case watchMsg:
		return m, m.gotWatch(msg)
	case activityMsg:
		m.gotActivity(msg)
		m.takeNotes()
	case teardownMsg:
		m.gotTeardown(msg.t)
	case diagMsg:
		m.insp.diagRun, m.insp.diag, m.insp.diagErr = false, msg.lines, msg.err
		if msg.lines == nil && msg.err == nil {
			m.insp.diag = []string{"The host check printed nothing."}
		}
	case recoveryMsg:
		m.gotRecovery(msg)
		m.takeNotes()
	case recoveryDetailsMsg:
		if msg.id == m.rec.detailID && m.rec.details != nil {
			m.rec.details, m.rec.detailErr = msg.lines, msg.err
			if msg.err == nil && len(msg.lines) == 0 {
				m.rec.details = []string{"It holds no files."}
			}
		}
	case editedMsg:
		return m, m.edited(msg)
	case recoveryDoneMsg:
		cmd := m.gotRecoveryDone(msg)
		m.takeNotes()
		return m, cmd
	case tea.PasteMsg:
		switch {
		case m.overlay == overBranches && m.naming != nil:
			m.naming.add(msg.Content)
		case m.overlay == overRecovery && m.rec.confirm != nil:
			m.rec.confirm.add(msg.Content)
		case m.overlay == overNone && m.flow != nil && m.flow.stage == flowReview && m.flow.input != nil:
			m.flow.input.add(msg.Content)
		}
	case levelSavedMsg:
		if msg.err != nil {
			m.say(true, "The level was not saved: "+msg.err.Error())
		} else {
			m.level, m.chosen = msg.level, true
			m.say(false, "Experience level: "+msg.level+". It changes what Gitbox shows, never what it allows.")
		}
	case tea.KeyPressMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func (m *Model) say(warn bool, text string) { m.notice, m.noticeWarn = text, warn }

// takeNotes shows the newest note the sandbox wrote, if any.
func (m *Model) takeNotes() {
	if m.o.Notes == nil {
		return
	}
	if n := m.o.Notes.Unread(); n != "" {
		m.say(true, n)
	}
}

// keyName names a key press as the key handlers match it: a printable
// character by what it types, so a capital R is "R" and not "shift+r"
// (terminals send capitals as shift with the letter), anything else by
// its keystroke ("enter", "ctrl+c", "space").
func keyName(k tea.KeyPressMsg) string {
	if r := []rune(k.Text); len(r) == 1 && r[0] != ' ' && unicode.IsPrint(r[0]) && k.Mod&^tea.ModShift == 0 {
		return k.Text
	}
	return k.Keystroke()
}

func (m *Model) key(k tea.KeyPressMsg) tea.Cmd {
	key := keyName(k)
	if key == "ctrl+c" {
		return tea.Quit
	}
	switch m.overlay {
	case overLevel:
		return m.levelKey(key)
	case overHelp:
		if key == "esc" || key == "?" || key == "q" || key == "enter" {
			m.overlay = overNone
		}
		return nil
	case overPalette:
		return m.paletteKey(k, key)
	case overAction:
		switch key {
		case "enter":
			m.overlay = overNone
			if runKey[m.action.ID] != "" && m.o.App != nil && len(m.o.Blocked) == 0 {
				m.tab = tabWork
				return m.runAction(m.action.ID)
			}
		case "esc", "q":
			m.overlay = overNone
		}
		return nil
	case overBranches:
		return m.branchKey(k, key)
	case overRecovery:
		return m.recoveryKey(k, key)
	case overBackup:
		return m.backupKey(key)
	}
	if m.flow != nil && m.tab == tabWork {
		return m.flowKey(k, key)
	}
	if m.diff != nil && m.tab == tabWork {
		return m.diffKey(key)
	}
	if m.tab == tabActivity {
		switch key {
		case "up", "k", "down", "j", "space", "pgdown", "pgup", "r":
			return m.activityKey(key)
		}
	}
	if m.tab == tabInspector {
		switch key {
		case "up", "k", "down", "j", "space", "pgdown", "pgup", "t", "c":
			return m.inspectorKey(key)
		}
	}
	switch key {
	case "q":
		return tea.Quit
	case "enter", "right", "l":
		if m.tab == tabWork {
			return m.openDiff()
		}
	case "space":
		if m.tab == tabWork {
			m.toggleMark()
		}
	case "e":
		if m.tab != tabWork {
			return nil
		}
		if m.status != nil && len(m.status.Files) > 0 {
			f := m.status.Files[m.fileSel]
			return m.edit(&f)
		}
		return m.edit(nil)
	case "c", "u", "g", "b", "x":
		if m.tab != tabWork || m.o.App == nil || len(m.o.Blocked) > 0 {
			return nil
		}
		return m.runAction(map[string]string{"c": "save", "u": "upload", "g": "get", "b": "switch", "x": "discard"}[key])
	case "v":
		if m.tab != tabWork || m.o.Editor == nil {
			return nil
		}
		return m.saveInEditor()
	case "s":
		if m.o.Backup != nil && len(m.o.Blocked) == 0 {
			m.openBackup()
			if st := m.o.Backup.State(); st.Account == "" && st.CanSign {
				return tea.Batch(m.loadDatabases(), m.backupSignIn())
			}
			return m.loadDatabases()
		}
	case "1", "2", "3":
		return m.showTab(int(key[0] - '1'))
	case "tab":
		return m.showTab((m.tab + 1) % tabCount)
	case "shift+tab":
		return m.showTab((m.tab + tabCount - 1) % tabCount)
	case "?":
		m.overlay = overHelp
	case ":", "ctrl+k":
		m.overlay, m.query, m.palSel = overPalette, "", 0
	case "L":
		m.overlay = overLevel
		m.levelSel = levelIndex(m.level)
	case "R":
		if m.o.Recovery != nil && len(m.o.Blocked) == 0 {
			return m.openRecovery()
		}
	case "r":
		return m.loadStatus()
	case "up", "k":
		m.fileSel = max(m.fileSel-1, 0)
	case "down", "j":
		if m.status != nil {
			m.fileSel = min(m.fileSel+1, max(len(m.status.Files)-1, 0))
		}
	}
	return nil
}

func levelIndex(level string) int {
	for i, l := range config.Levels {
		if l == level {
			return i
		}
	}
	return 0
}

func (m *Model) levelKey(key string) tea.Cmd {
	switch key {
	case "up", "k":
		m.levelSel = max(m.levelSel-1, 0)
	case "down", "j":
		m.levelSel = min(m.levelSel+1, len(config.Levels)-1)
	case "1", "2", "3":
		m.levelSel = int(key[0] - '1')
		return m.saveLevel()
	case "enter":
		return m.saveLevel()
	case "esc":
		// Not now: beginner is in force until a level is chosen.
		m.overlay = overNone
	}
	return nil
}

func (m *Model) saveLevel() tea.Cmd {
	m.overlay = overNone
	level := config.Levels[m.levelSel]
	if m.chosen && level == m.level {
		m.say(false, "The experience level is already "+level+".")
		return nil
	}
	save := m.o.SaveLevel
	return func() tea.Msg {
		if save == nil {
			return levelSavedMsg{level, errors.New("there is no configuration file to save it in")}
		}
		return levelSavedMsg{level, save(level)}
	}
}

func (m *Model) paletteKey(k tea.KeyPressMsg, key string) tea.Cmd {
	found := app.Palette(m.query)
	switch key {
	case "esc":
		m.overlay = overNone
	case "up", "ctrl+p":
		m.palSel = max(m.palSel-1, 0)
	case "down", "ctrl+n":
		m.palSel = min(m.palSel+1, max(len(found)-1, 0))
	case "enter":
		if len(found) > 0 {
			m.action, m.overlay = found[m.palSel], overAction
		}
	case "backspace":
		if r := []rune(m.query); len(r) > 0 {
			m.query, m.palSel = string(r[:len(r)-1]), 0
		}
	default:
		if k.Text != "" && k.Mod&^tea.ModShift == 0 && len([]rune(m.query)) < 40 {
			m.query, m.palSel = m.query+k.Text, 0
		}
	}
	return nil
}

// Styles, by role. Colours come only from the theme (D-066).
func (m *Model) base() theme.Style { return theme.Fg(theme.InkPrimary).On(theme.BgBase) }

func (m *Model) bar() theme.Style {
	if !m.pt.p.Paints() {
		return theme.Style{Rev: true}
	}
	return theme.Fg(theme.InkPrimary).On(theme.BgRecessed)
}

var (
	stPlain  = theme.Style{}
	stStrong = theme.Style{Bold: true}
	stSecond = theme.Fg(theme.InkSecondary)
	stAccent = theme.Fg(theme.AccentPrimary)
	stWarn   = theme.Fg(theme.StateWarn).Strong()
	stDanger = theme.Fg(theme.StateDanger).Strong()
	stOk     = theme.Fg(theme.StateOk)
)

// selected marks the row with focus: a marker and weight, and the hover
// surface where the terminal paints (never colour alone, D-066).
func (m *Model) selected() theme.Style {
	st := theme.Fg(theme.InkPrimary).On(theme.BgHover).Strong()
	if !m.pt.p.Paints() {
		st.Rev = true
	}
	return st
}

// View draws the whole screen.
func (m *Model) View() tea.View {
	v := tea.NewView(m.screen())
	v.AltScreen = true
	return v
}

func (m *Model) screen() string {
	w, h := m.pt.w, m.h
	if w <= 0 || h <= 0 {
		return ""
	}
	if w < theme.MinWidth || h < theme.MinHeight {
		return m.tooSmall()
	}
	lines := []string{m.topBar()}
	body := m.body()
	room := h - 3
	// A view longer than the screen never ends silently: the last line
	// says how much is below.
	if len(body) > room && room > 1 {
		more := len(body) - room + 1
		body = append(body[:room-1:room-1], m.text(s(stSecond, fmt.Sprintf("… %s below", plural(more, "more line")))))
	}
	for i := 0; i < room; i++ {
		if i < len(body) {
			lines = append(lines, body[i])
		} else {
			lines = append(lines, m.pt.line(m.base()))
		}
	}
	lines = append(lines, m.noticeLine(), m.hintBar())
	return strings.Join(lines, "\n")
}

func (m *Model) tooSmall() string {
	msg := fmt.Sprintf("Gitbox needs at least %d×%d; this terminal is %d×%d.", theme.MinWidth, theme.MinHeight, m.pt.w, m.h)
	var lines []string
	for i := 0; i < m.h; i++ {
		if i == m.h/2 {
			lines = append(lines, m.pt.line(m.base(), s(stPlain, msg)))
		} else if i == m.h/2+1 {
			lines = append(lines, m.pt.line(m.base(), s(stSecond, "Make it larger, or press q to quit.")))
		} else {
			lines = append(lines, m.pt.line(m.base()))
		}
	}
	return strings.Join(lines, "\n")
}

func (m *Model) topBar() string {
	// The tabs and the level keep their place; a long name is cut.
	left := []seg{s(stStrong, " gitbox")}
	for i, n := range tabNames {
		st := stPlain
		if i == m.tab && m.overlay == overNone {
			st = stStrong.Under()
		}
		left = append(left, s(stPlain, " "), s(st, fmt.Sprintf("%d %s", i+1, n)))
	}
	left = append(left, s(stPlain, "  "+m.o.Repo))
	lvl := "level " + m.level
	if !m.chosen {
		lvl += ", not chosen"
	}
	right := []seg{s(stPlain, lvl+" ")}
	if m.o.Trusted != nil {
		// On every screen: this session works on the user's own folder.
		right = append([]seg{s(stWarn, strings.ToUpper(m.o.Trusted.Name())), s(stPlain, "  ")}, right...)
	}
	return m.pt.split(m.bar(), left, right)
}

func (m *Model) noticeLine() string {
	if m.notice == "" {
		return m.pt.line(m.base())
	}
	st := stPlain
	if m.noticeWarn {
		st = stWarn
	}
	return m.pt.line(m.base(), s(stPlain, " "), s(st, m.notice))
}

func (m *Model) hintBar() string {
	var keys []string
	switch m.overlay {
	case overLevel:
		keys = []string{"↑↓ choose", "enter save", "esc not now"}
	case overHelp:
		keys = []string{"esc close"}
	case overAction:
		keys = []string{"esc close"}
		if runKey[m.action.ID] != "" && len(m.o.Blocked) == 0 {
			keys = []string{"enter start", "esc close"}
		}
	case overPalette:
		keys = []string{"type to find", "↑↓ choose", "enter open", "esc close"}
	case overBranches:
		keys = []string{"↑↓ choose", "enter switch", "n new branch", "d delete", "esc close"}
		if m.naming != nil {
			keys = []string{"type the name", "enter create", "esc cancel"}
		}
	case overRecovery:
		keys = m.recoveryHints()
	case overBackup:
		keys = m.backupHints()
	case overNone:
		if m.flow != nil && m.tab == tabWork {
			keys = m.flowHints()
			break
		}
		if m.diff != nil && m.tab == tabWork {
			keys = []string{"↑↓ scroll", "space page", "n p next file", "esc back", "q quit"}
			break
		}
		if m.tab == tabActivity && len(m.o.Blocked) == 0 {
			keys = []string{"↑↓ scroll", "r reread", "1 workbench", "? keys", "q quit"}
			break
		}
		if m.tab == tabInspector {
			keys = m.inspectorHints()
			break
		}
		fallthrough
	default:
		keys = []string{"↑↓ move", "enter changes", "c save", "u upload", "g get", "b branches", "? keys", "q quit"}
		if len(m.o.Blocked) > 0 {
			keys = []string{"3 inspector", "? keys", "q quit"}
		}
	}
	return m.pt.line(m.bar(), s(stPlain, " "+strings.Join(keys, "  ")))
}

func (m *Model) body() []string {
	var b []string
	switch m.overlay {
	case overLevel:
		b = m.levelBody()
	case overHelp:
		b = m.helpBody()
	case overPalette:
		b = m.paletteBody()
	case overAction:
		b = m.actionBody()
	case overBranches:
		b = m.branchesBody()
	case overRecovery:
		b = m.recoveryBody()
	case overBackup:
		b = m.backupBody()
	default:
		switch {
		case len(m.o.Blocked) > 0 && m.tab != tabInspector:
			b = m.gateBody()
		case m.tab == tabWork && m.flow != nil:
			b = m.flowBody()
		case m.tab == tabWork && m.diff != nil:
			b = m.diffBody()
		case m.tab == tabWork:
			b = m.workBody()
		case m.tab == tabActivity:
			b = m.activityBody()
		case m.tab == tabInspector:
			b = m.inspectorBody()
		}
	}
	return append([]string{m.pt.line(m.base())}, b...)
}

// text draws one indented line of the body.
func (m *Model) text(segs ...seg) string {
	return m.pt.line(m.base(), append([]seg{s(stPlain, "  ")}, segs...)...)
}

// prose draws wrapped text, indented.
func (m *Model) prose(st theme.Style, text string) []string {
	var out []string
	for _, l := range wrap(text, m.pt.w-4) {
		out = append(out, m.text(s(st, l)))
	}
	return out
}

// row draws a list row; the row with focus has a marker, weight and the
// hover surface across the whole line (never colour alone, D-066).
func (m *Model) row(sel bool, segs ...seg) string {
	if !sel {
		return m.pt.line(m.base(), append([]seg{s(stPlain, "    ")}, segs...)...)
	}
	return m.pt.line(m.selected(), append([]seg{s(stStrong, "  › ")}, segs...)...)
}

func (m *Model) levelBody() []string {
	b := []string{m.text(s(stStrong, "How much should Gitbox show?")), m.pt.line(m.base())}
	for i, l := range config.Levels {
		b = append(b, m.row(i == m.levelSel, s(stStrong, fmt.Sprintf("%d %-9s", i+1, l)), s(stSecond, "  "+app.LevelSummary[l])))
	}
	b = append(b, m.pt.line(m.base()))
	allowed := "what the sandbox allows, "
	if m.managed() {
		allowed = ""
	}
	b = append(b, m.prose(stSecond, "The level changes what Gitbox shows and how it explains it. It never changes "+allowed+"what is checked, or what needs your yes. Change it later with L.")...)
	return b
}

// managed is Managed Mode on Windows, which has no sandbox.
func (m *Model) managed() bool { return m.o.Trusted != nil && m.o.Trusted.Managed }

func (m *Model) helpBody() []string {
	b := []string{m.text(s(stStrong, "Keys")), m.pt.line(m.base())}
	keys := [][2]string{
		{"1 2 3, tab", "switch between Workbench, Activity and Inspector"},
		{"↑ ↓, j k", "move through a list, or scroll"},
		{"enter", "see a file's changes; n and p for the next and previous"},
		{"space", "mark a file for the next checkpoint (or page down in changes)"},
		{"e", "open the file in your editor, inside a sandbox"},
		{"c", "save a checkpoint of the marked files, or of every change"},
		{"u", "upload this branch's checkpoints to GitHub"},
		{"g", "get the latest of this branch from GitHub"},
		{"b", "branches: switch, n new, d to delete (or page up in changes)"},
		{"x", "discard changes to the marked files, or all, after a review"},
		{"R", "recovery snapshots: look, restore into a new folder, discard"},
		{"esc", "go back"},
		{"r", "read the workspace again"},
		{": or ctrl+k", "find any action, at every level"},
		{"L", "change the experience level"},
		{"?", "show these keys"},
		{"q, ctrl+c", "quit"},
	}
	if e := m.o.Editor; e != nil {
		// 'e' opens an editor of Gitbox's own, which this mode has not.
		for i := range keys {
			if keys[i][0] == "e" {
				keys[i] = [2]string{"v", "save the project's files that are open and unsaved in " + e.Name}
			}
		}
	}
	if m.o.Backup != nil {
		keys = slices.Insert(keys, len(keys)-7, [2]string{"s", "sign in to GitHub, and the backup of your work there"})
	}
	for _, k := range keys {
		// Long descriptions wrap under themselves, never cut.
		for i, l := range wrap(k[1], max(m.pt.w-4-14, 20)) {
			key := ""
			if i == 0 {
				key = k[0]
			}
			b = append(b, m.text(s(stStrong, fmt.Sprintf("%-12s", key)), s(stPlain, "  "+l)))
		}
	}
	return b
}

func (m *Model) paletteBody() []string {
	b := []string{m.text(s(stStrong, "Find an action: "), s(stPlain, m.query), s(stAccent, "_")), m.pt.line(m.base())}
	found := app.Palette(m.query)
	if len(found) == 0 {
		return append(b, m.text(s(stSecond, "No action matches. Backspace to widen the search.")))
	}
	room := max(m.h-8, 1)
	first := max(0, m.palSel-room+1)
	for i := first; i < len(found) && i < first+room; i++ {
		o := found[i]
		segs := []seg{s(stPlain, o.Name)}
		if !o.ShownAt(m.level) {
			segs = append(segs, s(stSecond, "  (more options)"))
		}
		if o.CommandShownAt(m.level) {
			segs = append(segs, s(stSecond, "  "+o.Command))
		}
		b = append(b, m.row(i == m.palSel, segs...))
	}
	return b
}

func (m *Model) actionBody() []string {
	o := m.action
	b := []string{m.text(s(stStrong, o.Name)), m.pt.line(m.base())}
	if ex := m.o.Backup.Explain(o.ID, m.o.Explain); ex != "" {
		st := stPlain
		if o.Warns {
			st = theme.Fg(theme.StateWarn)
		}
		b = append(b, m.prose(st, ex)...)
		b = append(b, m.pt.line(m.base()))
	}
	if o.CommandShownAt(m.level) {
		b = append(b, m.text(s(stSecond, "Git: "), s(stPlain, o.Command)))
		b = append(b, m.prose(stSecond, o.Technical)...)
		b = append(b, m.pt.line(m.base()))
	}
	if k := runKey[o.ID]; k != "" {
		b = append(b, m.prose(stPlain, "Press enter to start it; it shows what it would do before it changes anything. On the workbench the key is "+k+".")...)
		b = append(b, m.pt.line(m.base()))
		b = append(b, m.prose(stSecond, "From the command line:")...)
	} else {
		b = append(b, m.prose(stSecond, "This screen does not run it yet. From the command line:")...)
	}
	b = append(b, m.text(s(stStrong, "  "+CommandFor(o.ID, m.o.Repo))))
	return b
}

// runKey is the workbench key of each operation the screen runs.
var runKey = map[string]string{"save": "c", "upload": "u", "get": "g", "switch": "b", "new-branch": "b, then n",
	"discard": "x", "delete-branch": "b, then d", "recover-list": "R", "recover-show": "R", "recover-restore": "R", "recover-discard": "R"}

func (m *Model) runAction(id string) tea.Cmd {
	switch id {
	case "save":
		return m.checkpoint()
	case "upload":
		return m.upload()
	case "get":
		return m.getLatest()
	case "discard":
		return m.discard()
	case "recover-list", "recover-show", "recover-restore", "recover-discard":
		if m.o.Recovery == nil {
			return nil
		}
		return m.openRecovery()
	}
	cmd := m.openBranches()
	if id == "new-branch" {
		m.naming = newField("")
	}
	return cmd
}

func (m *Model) workBody() []string {
	switch {
	case m.status == nil && m.statusErr == nil:
		return []string{m.text(s(stSecond, "Reading the workspace…"))}
	case m.statusErr != nil:
		return m.problem(m.statusErr)
	}
	st := m.status
	var b []string
	switch {
	case st.Branch == "":
		b = append(b, m.text(s(stPlain, "Not on a branch, at checkpoint "), s(stStrong, short(st.Head))))
	case st.Head == "":
		b = append(b, m.text(s(stPlain, "On branch "), s(stStrong, st.Branch), s(stPlain, ", with no checkpoint yet.")))
	default:
		b = append(b, m.text(s(stPlain, "On branch "), s(stStrong, st.Branch)))
	}
	if st.Upstream != "" {
		b = append(b, m.prose(stSecond, "Uploads go to "+st.Upstream+": "+app.AheadBehind(st.Ahead, st.Behind)+".")...)
	}
	b = append(b, m.backupLines()...)
	if m.loading {
		b = append(b, m.text(s(stSecond, "Reading the workspace again…")))
	}
	b = append(b, m.pt.line(m.base()))
	if len(st.Files) == 0 {
		return append(b, m.text(s(stOk, "No changes since the last checkpoint.")))
	}
	head := []seg{s(stStrong, fmt.Sprintf("Changed files (%d)", len(st.Files)))}
	if n := len(m.markedPaths()); n > 0 {
		head = append(head, s(stSecond, fmt.Sprintf("  %d marked: c saves only those", n)))
	}
	b = append(b, m.text(head...))
	room := max(m.h-3-1-len(b)-1, 1)
	first := max(0, m.fileSel-room+1)
	for i := first; i < len(st.Files) && i < first+room; i++ {
		f := st.Files[i]
		// The name gets what is left of the row: 4 for the pointer, 2
		// for the mark, 22 for the state and 2 between.
		room := max(m.pt.w-30, 8)
		name := elide(f.Path, room)
		if f.Kind == gitop.KindRenamed {
			half := max((room-3)/2, 4)
			name = elide(f.Orig, half) + " → " + elide(f.Path, half)
		}
		stt := stPlain
		if f.Kind == gitop.KindConflict {
			stt = stDanger
		}
		mark := "  "
		if m.marked[f.Path] {
			mark = "✓ "
		}
		b = append(b, m.row(i == m.fileSel, s(stStrong, mark), s(stt, fmt.Sprintf("%-22s", app.FileState(f))), s(stPlain, "  "+name)))
	}
	return b
}

// gateBody is the preflight gate (D-066): the host check failed, so no
// sandbox can start, and Gitbox never falls back to a weaker profile.
func (m *Model) gateBody() []string {
	b := []string{m.text(s(stDanger, "Gitbox cannot start a sandbox on this computer as configured.")), m.pt.line(m.base())}
	for _, l := range m.o.Blocked {
		b = append(b, m.prose(stPlain, l)...)
	}
	b = append(b, m.pt.line(m.base()))
	b = append(b, m.prose(stSecond, "Nothing was started, and Gitbox does not fall back to a weaker profile. 'gitbox --check' lists every check with what to change; fix what it reports and open Gitbox again.")...)
	return b
}

func (m *Model) problem(err error) []string {
	var p *app.Problem
	if !errors.As(err, &p) {
		return append([]string{m.text(s(stDanger, "Gitbox could not read the workspace."))}, m.prose(stPlain, err.Error())...)
	}
	b := []string{m.text(s(stDanger, p.What))}
	for _, t := range []string{p.Safe, p.Next} {
		if t != "" {
			b = append(b, m.prose(stPlain, t)...)
		}
	}
	if p.Details != "" {
		b = append(b, m.prose(stSecond, "Details: "+p.Details)...)
	}
	return b
}

func short(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// args are what an operation needs on the command line, as its usage
// gives them; words in capitals stand for what the user fills in.
var args = map[string]string{
	"new-branch":    " NAME",
	"switch":        " NAME",
	"delete-branch": " NAME",
	"combine":       " BRANCH",
	"resolve":       " --keep mine|theirs|both|edited -- FILE",
	"revert":        " CHECKPOINT",
	"reset":         " CHECKPOINT",
	"amend":         " -m TEXT",
	"copy":          " CHECKPOINT",
	"rearrange":     " CHECKPOINT",
	"forget-kept":   " N",
	"recover-show":  " ID", "recover-diff": " ID", "recover-restore": " ID",
	"recover-discard": " ID", "recover-upload": " ID",
}

// CommandFor is the command line that runs operation id for repo.
func CommandFor(id, repo string) string {
	switch {
	case id == "activity":
		return "gitbox activity " + repo
	case id == "recover-list":
		return "gitbox recover list " + repo
	case strings.HasPrefix(id, "recover-"):
		return "gitbox recover " + strings.TrimPrefix(id, "recover-") + args[id]
	case id == "replace":
		return "gitbox git " + repo + " upload --replace"
	}
	return "gitbox git " + repo + " " + id + args[id]
}
