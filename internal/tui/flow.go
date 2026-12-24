package tui

import (
	"fmt"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/tui/theme"
)

// A flow is one operation on the screen: reading what it would do, the
// plan for the user to approve, running it, and the outcome (addendum
// §5). Every change waits for an explicit approval; reading needs none.
type flow struct {
	id    string // the operation, as in app's catalogue
	title string
	stage flowStage
	busy  string // what is happening while working
	// changing is set while the operation may be changing something:
	// it cannot be stopped from the screen then, only by quitting,
	// which ends it the way an interrupted command does.
	changing bool
	// network: the operation reaches GitHub, so a sign-in may come.
	network bool

	review []fline
	input  *field // the checkpoint's description; nil for other operations
	text   string // the input as approved, for run
	// must, when set, is what the input has to read before enter runs
	// it: a name typed to confirm what cannot easily be undone.
	must string
	yes  string // what approving does, for the hint: "upload", "switch"
	run  func() flowMsg

	done []fline
	err  error
}

type flowStage int

const (
	flowWorking flowStage = iota
	flowReview
	flowDone
)

// fline is one line of a plan or an outcome; prose lines are wrapped.
type fline struct {
	st    theme.Style
	text  string
	prose bool
}

func say(st theme.Style, text string) fline  { return fline{st: st, text: text} }
func sayP(st theme.Style, text string) fline { return fline{st: st, text: text, prose: true} }
func blank() fline                           { return fline{} }
func item(state, name string) fline {
	return fline{st: stPlain, text: fmt.Sprintf("  %-22s  %s", state, name)}
}
func commitLine(c gitop.Commit) fline {
	return fline{st: stPlain, text: "  " + short(c.ID) + "  " + c.Subject}
}
func moreLine(n int, more bool, what string) fline {
	if !more {
		return fline{}
	}
	return say(stSecond, fmt.Sprintf("  … and more %s than the %d shown", what, n))
}

// flowMsg is what a flow's reading or running sent back: a plan to
// approve (review and run), an outcome (done) or a problem (err).
type flowMsg struct {
	f      *flow
	review []fline
	input  *field
	must   string
	yes    string
	run    func() flowMsg
	done   []fline
	err    error
}

// start opens a flow and runs its first step off the screen.
func (m *Model) start(f *flow, first func() flowMsg) tea.Cmd {
	m.flow, m.diff, m.notice = f, nil, ""
	f.stage = flowWorking
	return m.background(func() tea.Msg {
		msg := first()
		msg.f = f
		return msg
	})
}

func (m *Model) gotFlow(msg flowMsg) tea.Cmd {
	f := msg.f
	if f != m.flow {
		return nil // a review the user closed; reading changed nothing
	}
	f.changing = false
	switch {
	case msg.err != nil:
		f.stage, f.err = flowDone, msg.err
	case msg.run != nil:
		f.stage, f.review, f.input, f.must, f.yes, f.run = flowReview, msg.review, msg.input, msg.must, msg.yes, msg.run
		return nil
	default:
		f.stage, f.done = flowDone, msg.done
	}
	// Whatever happened, the workspace is read again, and the activity
	// when it is next shown.
	m.act.stale = true
	return m.loadStatus()
}

func (m *Model) approve() tea.Cmd {
	f := m.flow
	run := f.run
	if f.input != nil {
		f.text = f.input.String()
	}
	f.stage, f.changing, f.run = flowWorking, true, nil
	return m.background(func() tea.Msg {
		msg := run()
		msg.f = f
		return msg
	})
}

func (m *Model) flowKey(k tea.KeyPressMsg, key string) tea.Cmd {
	f := m.flow
	switch f.stage {
	case flowWorking:
		if key == "esc" && !f.changing {
			m.flow = nil
			m.say(false, "Stopped before anything changed.")
		}
		if key == "q" && !f.changing {
			return tea.Quit
		}
	case flowReview:
		switch {
		case key == "esc":
			m.flow = nil
			m.say(false, notDone(f.id))
		case f.input != nil && key == "enter":
			if f.must != "" && f.input.String() != f.must {
				return nil
			}
			return m.approve()
		case f.input != nil:
			f.input.key(k)
		case key == "y":
			return m.approve()
		case key == "q":
			return tea.Quit
		}
	case flowDone:
		switch key {
		case "esc", "enter", "left":
			m.flow = nil
		case "q":
			return tea.Quit
		}
	}
	return nil
}

func notDone(id string) string {
	switch id {
	case "save":
		return "Not saved; nothing was changed."
	case "upload":
		return "Not uploaded; nothing was changed."
	case "switch":
		return "Not switched; nothing was changed."
	case "discard":
		return "Not discarded; nothing was changed."
	case "delete-branch":
		return "Not deleted; nothing was changed."
	}
	return "Nothing was changed."
}

func (m *Model) flowHints() []string {
	f := m.flow
	switch f.stage {
	case flowWorking:
		if f.changing {
			return []string{"ctrl+c stop and quit"}
		}
		return []string{"esc back", "q quit"}
	case flowReview:
		if f.must != "" {
			return []string{"type the name", "enter " + f.yes, "esc cancel"}
		}
		if f.input != nil {
			return []string{"type to describe", "enter save", "esc cancel"}
		}
		return []string{"y " + f.yes, "esc cancel"}
	}
	return []string{"enter back", "q quit"}
}

func (m *Model) flowBody() []string {
	f := m.flow
	b := []string{m.text(s(stStrong, f.title)), m.pt.line(m.base())}
	if f.stage == flowWorking && m.signIn != nil && f.network {
		return append(b, m.signInBody()...)
	}
	switch f.stage {
	case flowWorking:
		return append(b, m.text(s(stSecond, f.busy)))
	case flowDone:
		if f.err != nil {
			return append(b, m.problem(f.err)...)
		}
		return append(b, m.flines(f.done)...)
	}
	if o, ok := app.Lookup(f.id); ok {
		if ex := m.o.Backup.Explain(o.ID, m.o.Explain); ex != "" {
			st := stSecond
			if o.Warns {
				st = theme.Fg(theme.StateWarn)
			}
			b = append(b, m.prose(st, ex)...)
			b = append(b, m.pt.line(m.base()))
		}
		if o.CommandShownAt(m.level) {
			b = append(b, m.text(s(stSecond, "Git: "), s(stPlain, o.Command)), m.pt.line(m.base()))
		}
	}
	// The plan scrolls no further than the screen; the input and the
	// question stay in view.
	room := max(m.h-3-1-len(b)-3, 1)
	lines := m.flines(f.review)
	if len(lines) > room {
		lines = append(lines[:room-1], m.text(s(stSecond, "… (more than fits; make the terminal taller to see it all)")))
	}
	b = append(b, lines...)
	b = append(b, m.pt.line(m.base()))
	switch {
	case f.must != "":
		b = append(b, m.text(s(stStrong, "Type "+f.must+" to "+f.yes+": "), s(stPlain, f.input.tail(20)), s(stAccent, "_")))
	case f.input != nil:
		b = append(b, m.text(s(stStrong, "Description: "), s(stPlain, f.input.tail(m.pt.w-20)), s(stAccent, "_")))
	default:
		b = append(b, m.text(s(stStrong, "Press y to "+f.yes+", or esc to leave it.")))
	}
	return b
}

func (m *Model) flines(ls []fline) []string {
	var out []string
	for _, l := range ls {
		switch {
		case l.text == "":
			out = append(out, m.pt.line(m.base()))
		case l.prose:
			out = append(out, m.prose(l.st, l.text)...)
		default:
			out = append(out, m.text(s(l.st, l.text)))
		}
	}
	return out
}

// field is a one-line text input.
type field struct{ r []rune }

const maxField = 500

func newField(text string) *field { return &field{r: []rune(text)} }

func (f *field) String() string { return string(f.r) }

func (f *field) key(k tea.KeyPressMsg) {
	switch k.Keystroke() {
	case "backspace":
		if len(f.r) > 0 {
			f.r = f.r[:len(f.r)-1]
		}
	case "ctrl+u":
		f.r = nil
	case "ctrl+w":
		t := strings.TrimRight(string(f.r), " ")
		if i := strings.LastIndexByte(t, ' '); i >= 0 {
			f.r = []rune(t[:i+1])
		} else {
			f.r = nil
		}
	default:
		if k.Text != "" && k.Mod&^tea.ModShift == 0 {
			f.add(k.Text)
		}
	}
}

// add appends typed or pasted text, on one line.
func (f *field) add(text string) {
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, text)
	for _, r := range text {
		if len(f.r) >= maxField {
			return
		}
		f.r = append(f.r, r)
	}
}

// tail is the end of the text, so what is being typed stays in view.
func (f *field) tail(width int) string {
	r := f.r
	if width > 1 && len(r) > width {
		r = append([]rune("…"), r[len(r)-width+1:]...)
	}
	return string(r)
}

// signInMsg carries the GitHub sign-in code to the screen; ended clears it.
type signInMsg struct {
	uri, code string
	expires   time.Time
	ended     bool
}

func (m *Model) signInBody() []string {
	si := m.signIn
	b := m.prose(stPlain, "GitHub needs you to sign in for this. Use your phone or another computer, not this one:")
	b = append(b, m.pt.line(m.base()))
	b = append(b, m.text(s(stSecond, "Open   "), s(stStrong, si.uri)))
	b = append(b, m.text(s(stSecond, "Enter  "), s(stAccent.Strong(), si.code)))
	b = append(b, m.pt.line(m.base()))
	b = append(b, m.prose(stSecond, fmt.Sprintf("The code works until %s. Gitbox waits here, and the credential is wiped from memory when the operation ends. Ctrl+C stops and quits.", si.expires.Local().Format("15:04")))...)
	return b
}

// SignIn carries the GitHub sign-in code from a session to the screen
// while the session waits for it (D-066: the device-auth gate). It is
// safe for concurrent use; a code that comes before the screen starts
// waits for it.
type SignIn struct {
	mu      sync.Mutex
	send    func(tea.Msg)
	pending *signInMsg
}

// Show shows the code and where to enter it.
func (s *SignIn) Show(uri, code string, expires time.Time) {
	s.post(&signInMsg{uri: textsafe.Line(uri, textsafe.MaxLine), code: textsafe.Line(code, 64), expires: expires})
}

// Ended takes the code off the screen.
func (s *SignIn) Ended() { s.post(&signInMsg{ended: true}) }

// post sends msg to the screen, outside the lock, so a screen busy
// reading never holds up the session, nor the session the screen.
func (s *SignIn) post(msg *signInMsg) {
	if s == nil {
		return
	}
	s.mu.Lock()
	send := s.send
	if send == nil {
		s.pending = msg
	}
	s.mu.Unlock()
	if send != nil {
		send(*msg)
	}
}

func (s *SignIn) attach(send func(tea.Msg)) *signInMsg {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.send = send
	p := s.pending
	s.pending = nil
	return p
}
