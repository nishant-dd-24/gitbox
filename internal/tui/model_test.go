package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/tui/theme"
)

type fakeWorkspace struct {
	st    *gitop.Status
	err   error
	calls int
	// diffs answers Changes by staged and path; diffErr fails it.
	diffs   map[string]*gitop.Diff
	diffErr error
	asked   []string

	// The operations: each answers what its field holds and records
	// what it was asked in did.
	cpPlan    *app.CheckpointPlan
	upPlan    *app.SyncPlan
	moved     *gitop.Moved
	got       *gitop.Log
	branches  *gitop.Branches
	swPlan    *app.SwitchPlan
	opErr     error // fails the plan or read
	runErr    error // fails the change
	did       []string
	signInMid func() // runs in the middle of a network change
	log       *gitop.Log
	logErr    error
	disPlan   *app.DiscardPlan
	delErr    error // fails DeleteBranch without force
}

func (f *fakeWorkspace) PlanDiscard(_ context.Context, paths []string) (*app.DiscardPlan, error) {
	f.did = append(f.did, "plan-discard "+strings.Join(paths, ","))
	return f.disPlan, f.opErr
}

func (f *fakeWorkspace) Discard(_ context.Context, p *app.DiscardPlan) (*gitop.Status, error) {
	f.did = append(f.did, fmt.Sprintf("discard %d", len(p.Files)))
	return f.st, f.runErr
}

func (f *fakeWorkspace) DeleteBranch(_ context.Context, b string, force bool) (*gitop.Moved, error) {
	f.did = append(f.did, fmt.Sprintf("delete-branch %s force=%v", b, force))
	if !force && f.delErr != nil {
		return nil, f.delErr
	}
	if f.runErr != nil {
		return nil, f.runErr
	}
	return &gitop.Moved{Branch: b, Old: strings.Repeat("9a", 20)}, nil
}

func (f *fakeWorkspace) History(_ context.Context, rev string, limit int) (*gitop.Log, error) {
	f.did = append(f.did, fmt.Sprintf("history %s %d", rev, limit))
	return f.log, f.logErr
}

func (f *fakeWorkspace) PlanCheckpoint(_ context.Context, paths []string) (*app.CheckpointPlan, error) {
	f.did = append(f.did, "plan-save "+strings.Join(paths, ","))
	return f.cpPlan, f.opErr
}

func (f *fakeWorkspace) Checkpoint(_ context.Context, _ *app.CheckpointPlan, message string) (*gitop.Saved, error) {
	f.did = append(f.did, "save "+message)
	if f.runErr != nil {
		return nil, f.runErr
	}
	return &gitop.Saved{ID: strings.Repeat("ab", 20), Branch: "main"}, nil
}

func (f *fakeWorkspace) PlanUpload(_ context.Context, fetch bool) (*app.SyncPlan, error) {
	f.did = append(f.did, fmt.Sprintf("plan-upload fetch=%v", fetch))
	return f.upPlan, f.opErr
}

func (f *fakeWorkspace) Upload(context.Context, *app.SyncPlan) (*gitop.Moved, error) {
	f.did = append(f.did, "upload")
	if f.signInMid != nil {
		f.signInMid()
	}
	if f.runErr != nil {
		return nil, f.runErr
	}
	return f.moved, nil
}

func (f *fakeWorkspace) GetLatestNow(context.Context) (*gitop.Moved, *gitop.Log, error) {
	f.did = append(f.did, "get")
	if f.signInMid != nil {
		f.signInMid()
	}
	if f.runErr != nil {
		return nil, nil, f.runErr
	}
	return f.moved, f.got, nil
}

func (f *fakeWorkspace) Branches(context.Context) (*gitop.Branches, error) {
	f.did = append(f.did, "branches")
	return f.branches, f.opErr
}

func (f *fakeWorkspace) PlanSwitch(_ context.Context, b string) (*app.SwitchPlan, error) {
	f.did = append(f.did, "plan-switch "+b)
	return f.swPlan, f.opErr
}

func (f *fakeWorkspace) Switch(_ context.Context, p *app.SwitchPlan) (*gitop.Moved, error) {
	f.did = append(f.did, "switch "+p.Branch)
	if f.runErr != nil {
		return nil, f.runErr
	}
	return &gitop.Moved{Branch: p.Branch, New: strings.Repeat("cd", 20)}, nil
}

func (f *fakeWorkspace) NewBranch(_ context.Context, b, from string) (*gitop.Moved, error) {
	f.did = append(f.did, "new-branch "+b+" from="+from)
	if f.runErr != nil {
		return nil, f.runErr
	}
	return &gitop.Moved{Branch: b, New: strings.Repeat("ef", 20)}, nil
}

func (f *fakeWorkspace) Changes(_ context.Context, staged bool, paths []string) (*gitop.Diff, error) {
	k := "unstaged:"
	if staged {
		k = "staged:"
	}
	k += strings.Join(paths, ",")
	f.asked = append(f.asked, k)
	if f.diffErr != nil {
		return nil, f.diffErr
	}
	if d, ok := f.diffs[k]; ok {
		return d, nil
	}
	return &gitop.Diff{Files: []gitop.DiffFile{}}, nil
}

func (f *fakeWorkspace) Status(context.Context) (*gitop.Status, error) {
	f.calls++
	return f.st, f.err
}

func key(k string) tea.KeyPressMsg {
	switch k {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case "ctrl+k":
		return tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "ctrl+w":
		return tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl}
	}
	r := []rune(k)[0]
	if unicode.IsUpper(r) {
		// As a terminal sends it: shift with the letter.
		return tea.KeyPressMsg{Code: unicode.ToLower(r), Mod: tea.ModShift, Text: k}
	}
	return tea.KeyPressMsg{Code: r, Text: k}
}

// harness runs the model's messages and commands synchronously.
type harness struct {
	t    *testing.T
	m    *Model
	quit bool
}

func newHarness(t *testing.T, o Options, w, h int) *harness {
	t.Helper()
	if o.Repo == "" {
		o.Repo = "octo/hello"
	}
	hn := &harness{t: t, m: New(context.Background(), o)}
	hn.send(tea.WindowSizeMsg{Width: w, Height: h})
	hn.run(hn.m.Init())
	return hn
}

func (hn *harness) run(c tea.Cmd) {
	if c == nil {
		return
	}
	msg := c()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			hn.run(c)
		}
		return
	}
	if _, ok := msg.(tea.QuitMsg); ok {
		hn.quit = true
		return
	}
	hn.send(msg)
}

func (hn *harness) send(msg tea.Msg) {
	_, c := hn.m.Update(msg)
	hn.run(c)
}

func (hn *harness) press(keys ...string) {
	for _, k := range keys {
		hn.send(key(k))
	}
}

// screen returns the screen's lines without escape codes, checking that
// each is exactly as wide as the terminal.
func (hn *harness) screen() []string {
	hn.t.Helper()
	v := hn.m.View()
	if !v.AltScreen {
		hn.t.Error("the TUI does not use the alternate screen")
	}
	lines := strings.Split(v.Content, "\n")
	if len(lines) != hn.m.h {
		hn.t.Fatalf("screen has %d lines, terminal has %d", len(lines), hn.m.h)
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w != hn.m.pt.w {
			hn.t.Fatalf("line %d is %d cells wide, terminal is %d: %q", i, w, hn.m.pt.w, ansi.Strip(l))
		}
		lines[i] = ansi.Strip(l)
	}
	return lines
}

func (hn *harness) text() string { return strings.Join(hn.screen(), "\n") }

func (hn *harness) has(want ...string) {
	hn.t.Helper()
	txt := hn.text()
	for _, w := range want {
		if !strings.Contains(txt, w) {
			hn.t.Errorf("screen lacks %q:\n%s", w, txt)
		}
	}
}

func (hn *harness) lacks(bad ...string) {
	hn.t.Helper()
	txt := hn.text()
	for _, b := range bad {
		if strings.Contains(txt, b) {
			hn.t.Errorf("screen shows %q:\n%s", b, txt)
		}
	}
}

func status() *gitop.Status {
	return &gitop.Status{Branch: "main", Head: strings.Repeat("a", 40), Upstream: "origin/main", Ahead: 2,
		Files: []gitop.File{
			{Path: "README.md", Index: ".", Worktree: "M", Kind: gitop.KindChanged},
			{Path: "new.txt", Kind: gitop.KindUntracked},
		}}
}

func TestWorkbench(t *testing.T) {
	ws := &fakeWorkspace{st: status()}
	for _, p := range []theme.Profile{theme.NoColor, theme.Colors16, theme.Colors256, theme.TrueColor} {
		hn := newHarness(t, Options{App: ws, Level: config.Beginner, LevelChosen: true, Profile: p}, 80, 24)
		hn.has("gitbox", "octo/hello", "1 Workbench", "level beginner", "On branch main",
			"origin/main: 2 checkpoints not uploaded", "Changed files (2)", "README.md", "modified", "new, not tracked", "q quit")
	}
	if ws.calls != 4 {
		t.Errorf("Status called %d times for 4 starts", ws.calls)
	}
}

func TestFocusIsNotColourAlone(t *testing.T) {
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status()}, LevelChosen: true, Level: config.Beginner}, 80, 24)
	marked := func() string {
		for _, l := range hn.screen() {
			if strings.HasPrefix(l, "  › ") {
				return l
			}
		}
		t.Fatalf("no row has the focus marker:\n%s", hn.text())
		return ""
	}
	if l := marked(); !strings.Contains(l, "README.md") {
		t.Errorf("focus starts on %q", l)
	}
	hn.press("down")
	if l := marked(); !strings.Contains(l, "new.txt") {
		t.Errorf("down moved focus to %q", l)
	}
	hn.press("down", "down", "j")
	if l := marked(); !strings.Contains(l, "new.txt") {
		t.Errorf("focus left the list: %q", l)
	}
	hn.press("up", "k", "k")
	if l := marked(); !strings.Contains(l, "README.md") {
		t.Errorf("focus left the list: %q", l)
	}
}

func TestEmptyAndFailedStatus(t *testing.T) {
	hn := newHarness(t, Options{App: &fakeWorkspace{st: &gitop.Status{Branch: "main", Head: "abc"}}, LevelChosen: true}, 80, 24)
	hn.has("No changes since the last checkpoint.")

	prob := &app.Problem{What: "The workspace is not a Git repository.", Next: "Clone it first."}
	hn = newHarness(t, Options{App: &fakeWorkspace{err: prob}, LevelChosen: true}, 80, 24)
	hn.has("The workspace is not a Git repository.", "Clone it first.")

	hn = newHarness(t, Options{App: &fakeWorkspace{err: errors.New("the sandbox \x1b[31mbroke")}, LevelChosen: true}, 80, 24)
	hn.has("could not read the workspace", `the sandbox \x1b[31mbroke`)
}

func TestLoading(t *testing.T) {
	m := New(context.Background(), Options{App: &fakeWorkspace{st: status()}, LevelChosen: true, Repo: "o/r"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Init() // started, not finished
	if txt := ansi.Strip(m.View().Content); !strings.Contains(txt, "Reading the workspace…") {
		t.Errorf("no loading state:\n%s", txt)
	}
}

func TestTooSmallAndResize(t *testing.T) {
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status()}, LevelChosen: true}, 79, 24)
	hn.has("needs at least 80×24; this terminal is 79×24")
	hn.lacks("Changed files")
	hn.send(tea.WindowSizeMsg{Width: 80, Height: 23})
	hn.has("this terminal is 80×23")
	for _, sz := range [][2]int{{80, 24}, {120, 40}, {200, 60}} {
		hn.send(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		hn.has("Changed files (2)")
	}
}

func TestTabs(t *testing.T) {
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status()}, LevelChosen: true, Level: config.Expert, Explain: false, Version: "gitbox 9.9"}, 80, 24)
	hn.press("3")
	hn.has("Experience level", "expert", "off, warnings still shown", "no colour", "gitbox 9.9")
	hn.press("tab")
	hn.has("Workbench", "Changed files")
	hn.press("shift+tab")
	hn.has("Explanations")
	hn.press("2")
	hn.has("Checkpoints on main", "What Gitbox changed")
	hn.press("1")
	hn.has("Changed files")
}

func TestFirstStartAsksTheLevel(t *testing.T) {
	var saved []string
	o := Options{App: &fakeWorkspace{st: status()}, SaveLevel: func(l string) error { saved = append(saved, l); return nil }}
	hn := newHarness(t, o, 80, 24)
	hn.has("How much should Gitbox show?", "beginner", "advanced", "expert", app.LevelSummary[config.Expert],
		"what the sandbox allows", "level beginner, not chosen", "esc not now")
	hn.lacks("Changed files")
	hn.press("down", "enter")
	if len(saved) != 1 || saved[0] != config.Advanced {
		t.Fatalf("saved %v, want [advanced]", saved)
	}
	hn.has("level advanced", "Changed files", "Experience level: advanced")
	hn.lacks("not chosen")

	// L opens it again on the level in force; the same level saves nothing.
	hn.press("L")
	hn.has("How much should Gitbox show?")
	hn.press("enter")
	if len(saved) != 1 {
		t.Errorf("saving the same level wrote %v", saved)
	}
	hn.has("already advanced")
	hn.press("L", "3")
	if len(saved) != 2 || saved[1] != config.Expert {
		t.Errorf("saved %v, want expert last", saved)
	}
}

func TestLevelNotNowAndSaveFailure(t *testing.T) {
	o := Options{App: &fakeWorkspace{st: status()}, SaveLevel: func(string) error { return errors.New("read-only file system") }}
	hn := newHarness(t, o, 80, 24)
	hn.press("esc")
	hn.has("Changed files", "level beginner, not chosen")
	hn.press("L", "enter")
	hn.has("The level was not saved: read-only file system", "not chosen")
}

func TestPalette(t *testing.T) {
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status()}, LevelChosen: true, Level: config.Beginner, Explain: true}, 80, 24)
	hn.press(":")
	hn.has("Find an action:", "Save a checkpoint", "esc close")
	for _, k := range []string{"r", "e", "p", "l", "a", "c", "e"} {
		hn.press(k)
	}
	hn.has("Find an action: replace", "Replace GitHub's copy of this branch", "(more options)")
	hn.lacks("Save a checkpoint", "git push --force-with-lease")
	hn.press("enter")
	hn.has("Replace GitHub's copy of this branch", "gitbox git octo/hello upload --replace", "This screen does not run it yet")
	hn.press("esc")
	hn.has("Changed files")

	hn.press("ctrl+k", "z", "z", "z")
	hn.has("No action matches")
	hn.press("backspace", "backspace", "backspace", "esc")
	hn.has("Changed files")
}

func TestExpertSeesGitCommands(t *testing.T) {
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status()}, LevelChosen: true, Level: config.Expert}, 120, 40)
	hn.press(":", "s", "a", "v", "e")
	hn.has("git commit")
	hn.press("enter")
	hn.has("Git: git commit", "gitbox git octo/hello save")
}

func TestHelpAndQuit(t *testing.T) {
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status()}, LevelChosen: true}, 80, 24)
	hn.press("?")
	hn.has("Keys", "find any action")
	hn.press("q")
	if hn.quit {
		t.Error("q in the key list quit instead of closing it")
	}
	hn.has("Changed files")
	hn.press("q")
	if !hn.quit {
		t.Error("q did not quit")
	}
	hn = newHarness(t, Options{App: &fakeWorkspace{st: status()}}, 80, 24)
	hn.press("ctrl+c")
	if !hn.quit {
		t.Error("ctrl+c did not quit from the level question")
	}
}

func TestRereadAndNotes(t *testing.T) {
	ws := &fakeWorkspace{st: status()}
	notes := &Notes{}
	hn := newHarness(t, Options{App: ws, LevelChosen: true, Notes: notes}, 80, 24)
	notes.Write([]byte("gitbox: NOT ENFORCED in this session: memory\nhalf"))
	ws.st = &gitop.Status{Branch: "dev", Head: "abc"}
	hn.press("r")
	if ws.calls != 2 {
		t.Errorf("r read the workspace %d times in all", ws.calls)
	}
	hn.has("On branch dev", "NOT ENFORCED in this session: memory")
	hn.press("3")
	hn.has("What the sandbox reported", "half")
}

func TestHostileText(t *testing.T) {
	st := &gitop.Status{Branch: "main\x1b]0;pwned\x07", Head: "abc", Files: []gitop.File{
		{Path: "evil\x1b[2J\u202ename.txt", Index: "M", Worktree: ".", Kind: gitop.KindChanged},
		{Path: strings.Repeat("宽", 200), Index: "A", Worktree: ".", Kind: gitop.KindChanged},
		{Path: "tab\there", Index: "A", Worktree: ".", Kind: gitop.KindChanged},
	}}
	hn := newHarness(t, Options{App: &fakeWorkspace{st: st}, LevelChosen: true, Repo: "o/r\x1b[1m"}, 80, 24)
	for _, l := range strings.Split(hn.m.View().Content, "\n") {
		for _, bad := range []string{"\x1b]", "\x07", "\x1b[2J", "\u202e", "\t"} {
			if strings.Contains(l, bad) {
				t.Errorf("raw %q reached the terminal: %q", bad, l)
			}
		}
	}
	hn.has(`main\x1b]0;pwned\x07`, `evil\x1b[2J<U+202E>name.txt`, "…")
}

func TestNotes(t *testing.T) {
	n := &Notes{}
	n.Write([]byte("gitbox: one\n\ntwo\r\nthr"))
	if got := n.Unread(); got != "two" {
		t.Errorf("Unread = %q", got)
	}
	if got := n.Unread(); got != "" {
		t.Errorf("second Unread = %q", got)
	}
	n.Write([]byte("ee\x1b[31m\n"))
	if got := n.All(); strings.Join(got, "|") != `one|two|three\x1b[31m` {
		t.Errorf("All = %q", got)
	}
	for i := 0; i < maxNotes+5; i++ {
		n.Write([]byte("x\n"))
	}
	if len(n.All()) != maxNotes {
		t.Errorf("kept %d lines", len(n.All()))
	}
}

func TestCommandFor(t *testing.T) {
	for id, want := range map[string]string{
		"save":         "gitbox git o/r save",
		"replace":      "gitbox git o/r upload --replace",
		"recover-list": "gitbox recover list o/r",
		"recover-show": "gitbox recover show ID",
		"activity":     "gitbox activity o/r",
	} {
		if got := CommandFor(id, "o/r"); got != want {
			t.Errorf("CommandFor(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestPainter(t *testing.T) {
	pt := painter{p: theme.TrueColor, w: 10}
	base := theme.Fg(theme.InkPrimary).On(theme.BgBase)
	l := pt.split(base, []seg{s(theme.Style{}, "abcdefghij")}, []seg{s(theme.Style{}, "xyz")})
	if got := ansi.Strip(l); got != "abcdef xyz" && got != "abcde… xyz" {
		t.Errorf("split = %q", got)
	}
	if w := ansi.StringWidth(l); w != 10 {
		t.Errorf("width %d", w)
	}
	// A segment without a background takes the line's.
	bg := strings.TrimSuffix(strings.TrimPrefix(theme.Style{}.On(theme.BgBase).SGR(theme.TrueColor), "\x1b["), "m")
	if bg == "" || strings.Count(l, bg) < 2 {
		t.Errorf("line not painted with its background: %q", l)
	}
	for _, w := range wrap(strings.Repeat("word ", 40), 200) {
		if ansi.StringWidth(w) > theme.Prose {
			t.Errorf("prose wider than %d: %q", theme.Prose, w)
		}
	}
}

// Two calls never run at once: each sandbox holds the workspace.
func TestCallsRunOneAtATime(t *testing.T) {
	m := New(context.Background(), Options{App: &fakeWorkspace{st: status()}, LevelChosen: true})
	var running, most int32
	var mu sync.Mutex
	f := func() tea.Msg {
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		return nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); m.background(f)() }()
	}
	wg.Wait()
	if most != 1 {
		t.Fatalf("%d calls ran at once", most)
	}
}

// TestWatchReadsStatusOnChange: in Trusted Mode the status is read on
// the first look and again when the repository's state changes, and
// only then; a change seen while a read runs is looked at again on the
// next look.
func TestWatchReadsStatusOnChange(t *testing.T) {
	m := New(context.Background(), Options{App: &fakeWorkspace{st: status()}, LevelChosen: true, Repo: "o/r",
		Watch: func() (string, error) { return "", nil }, WatchEvery: time.Hour})
	if m.watch(0) == nil {
		t.Fatal("no watch in Trusted Mode")
	}
	m.Update(watchMsg{state: "one"})
	if !m.loading {
		t.Fatal("the first look did not read the status")
	}
	m.Update(statusMsg{s: status()})
	m.Update(watchMsg{state: "one"})
	if m.loading {
		t.Fatal("an unchanged state read the status")
	}
	m.Update(watchMsg{state: "two"})
	if !m.loading || m.watched != "two" {
		t.Fatalf("a change did not read the status: loading %v, watched %q", m.loading, m.watched)
	}
	m.Update(watchMsg{state: "three"})
	if m.watched != "two" {
		t.Fatal("a change seen during a read was taken as read")
	}
	m.Update(statusMsg{s: status()})
	m.Update(watchMsg{state: "three"})
	if !m.loading || m.watched != "three" {
		t.Fatal("the change was not read on the next look")
	}
	if New(context.Background(), Options{App: &fakeWorkspace{st: status()}}).watch(0) != nil {
		t.Fatal("a watch in Isolated Mode")
	}
}
