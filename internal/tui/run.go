package tui

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/tui/theme"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
)

// Options are what the command line hands the TUI.
type Options struct {
	Repo string
	App  Workspace
	// Level is the level in force; LevelChosen is false until the user
	// chose one, and the TUI then asks first (D-060).
	Level       string
	LevelChosen bool
	// SaveLevel saves a newly chosen level in the configuration.
	SaveLevel func(level string) error
	// Explain shows what each operation does (ui.explanations); what is
	// lost or set aside is shown either way (D-062).
	Explain bool
	// Sandbox says what each operation runs in: the backend and the
	// profile whose checks passed.
	Sandbox string
	// Trusted, when set, is a Trusted Mode session (D-071): the top bar
	// says so on every screen and the Inspector says what that means.
	Trusted *Trusted
	// Watch, in Trusted Mode, reads the repository's state and status
	// (app.App.Seen); the screen reads the status again when it changes,
	// as other programs change that repository at any moment (D-074,
	// D-082). WatchEvery is how often (0 is two seconds); a slow read
	// spaces the looks out.
	Watch      func() (string, error)
	WatchEvery time.Duration
	// Editor, when set, is asked what it has not saved, and to save it.
	Editor *app.EditorLink
	// Backup, when set, is the automatic backup to GitHub (Managed Mode).
	Backup *app.BackupLink
	// Databases, when set, are the project's (Managed Mode).
	Databases *app.DatabaseLink
	// Blocked, when set, is why no sandbox can start here: the TUI shows
	// only that, with how to fix it (the preflight gate, D-066).
	Blocked []string
	Profile theme.Profile
	Version string
	// Notes collects what the sessions write to standard error while the
	// TUI has the terminal; it is shown on the screen instead.
	Notes *Notes
	// SignIn brings a session's GitHub sign-in code to the screen while
	// the session waits for it; the command line hands it to the
	// sessions it starts.
	SignIn *SignIn
	// Activity reads the newest entries of what Gitbox changed in this
	// workspace (PLAN 14.4), with how many could not be read.
	Activity func(limit int) ([]activity.Entry, int, error)
	// Recovery reaches this workspace's recovery snapshots (PLAN 15.4).
	Recovery Recovery
	// Contract is what isolates the sessions, as the host check found it;
	// Ledger brings each sandbox's teardown to the screen; Diagnose runs
	// the host check again and returns its report (PLAN 15.5).
	Contract *Contract
	Ledger   *Ledger
	Diagnose func() ([]string, error)
	// Edit makes the command that opens path, or the workspace when path
	// is empty, in a terminal editor inside its own sandboxed session
	// (D-070); the TUI hands it the terminal until it ends.
	Edit    func(path string) *exec.Cmd
	In, Out *os.File
	Env     []string
}

// Trusted is what the TUI shows of a Trusted Mode session.
type Trusted = uiview.Trusted

// Run shows the TUI until the user quits.
func Run(ctx context.Context, o Options) error {
	// Bubbletea writes a trace or a panic log into files when these are
	// set; Gitbox writes no file the user did not ask for (D-065).
	os.Unsetenv("TEA_TRACE")
	os.Unsetenv("TEA_DEBUG")
	var env []string
	for _, e := range o.Env {
		if !strings.HasPrefix(e, "TEA_TRACE=") && !strings.HasPrefix(e, "TEA_DEBUG=") {
			env = append(env, e)
		}
	}
	// Quitting cancels what is still running, and waits for it: each
	// call is a sandbox, which cleans up when its context ends.
	ctx, cancel := context.WithCancel(ctx)
	m := New(ctx, o)
	defer m.calls.Wait()
	defer cancel()
	p := tea.NewProgram(m,
		tea.WithContext(ctx),
		tea.WithInput(o.In),
		tea.WithOutput(o.Out),
		tea.WithEnvironment(env),
		// Given, so Bubbletea runs no program and reads no terminfo to
		// find it out (D-065).
		tea.WithColorProfile(colorProfile(o.Profile)),
	)
	// What arrives from the sessions while the screen runs is sent to it.
	if pending := o.SignIn.attach(p.Send); pending != nil {
		go p.Send(*pending)
	}
	for _, t := range o.Ledger.attach(p.Send) {
		go p.Send(teardownMsg{t})
	}
	defer o.Ledger.attach(nil)
	// A note never waits on the screen: while an editor has the terminal
	// (D-070) the screen reads no messages, and the editor's session,
	// whose standard error the notes are, would wait on it in turn.
	// Waiting notes become one message.
	noted := make(chan struct{}, 1)
	o.Notes.notify(func() {
		select {
		case noted <- struct{}{}:
		default:
		}
	})
	defer o.Notes.notify(nil)
	go func() {
		for {
			select {
			case <-noted:
				p.Send(notesMsg{})
			case <-ctx.Done():
				return
			}
		}
	}()
	defer o.SignIn.attach(nil)
	_, err := p.Run()
	return err
}

func colorProfile(p theme.Profile) colorprofile.Profile {
	switch p {
	case theme.TrueColor:
		return colorprofile.TrueColor
	case theme.Colors256:
		return colorprofile.ANSI256
	case theme.Colors16:
		return colorprofile.ANSI
	}
	return colorprofile.Ascii
}

// Notes is a writer that keeps what is written to it as lines, made safe
// for the terminal, for the TUI to show. It is safe for concurrent use.
type Notes struct {
	mu      sync.Mutex
	partial string
	lines   []string
	shown   int
	dropped int    // lines let go to keep at most maxNotes
	onLine  func() // tells the screen; called outside the lock
}

func (n *Notes) notify(f func()) {
	if n == nil {
		return
	}
	n.mu.Lock()
	n.onLine = f
	n.mu.Unlock()
}

const maxNotes = 200

func (n *Notes) Write(b []byte) (int, error) {
	n.mu.Lock()
	before := len(n.lines) + n.dropped
	n.write(b)
	added, tell := len(n.lines)+n.dropped > before, n.onLine
	n.mu.Unlock()
	if added && tell != nil {
		tell()
	}
	return len(b), nil
}

func (n *Notes) write(b []byte) {
	n.partial += string(b)
	for {
		i := strings.IndexByte(n.partial, '\n')
		if i < 0 {
			break
		}
		n.add(n.partial[:i])
		n.partial = n.partial[i+1:]
	}
	if len(n.partial) > textsafe.MaxLine {
		n.add(n.partial)
		n.partial = ""
	}
}

func (n *Notes) add(l string) {
	l = strings.TrimSpace(strings.TrimSuffix(l, "\r"))
	if l == "" {
		return
	}
	n.lines = append(n.lines, textsafe.Line(strings.TrimPrefix(l, "gitbox: "), 0))
	if over := len(n.lines) - maxNotes; over > 0 {
		n.lines = n.lines[over:]
		n.dropped += over
		n.shown = max(n.shown-over, 0)
	}
}

// Unread returns the newest line not returned before, or "", and marks
// every line read.
func (n *Notes) Unread() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.shown >= len(n.lines) {
		return ""
	}
	n.shown = len(n.lines)
	return n.lines[len(n.lines)-1]
}

// All returns every line kept, oldest first, with any unfinished one.
func (n *Notes) All() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := append([]string(nil), n.lines...)
	if p := strings.TrimSpace(n.partial); p != "" {
		out = append(out, textsafe.Line(p, 0))
	}
	return out
}
