package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/managed"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/web"
)

// The automatic backup to GitHub (D-086 r), as the commands and the
// interfaces use it.

// backup is what the interfaces show and do. a is the session's.
func (s *managedSession) backup(a *app.App) *app.BackupLink {
	b := s.Backups
	if b == nil {
		return nil
	}
	return &app.BackupLink{
		State: s.backupState,
		SignIn: func(ctx context.Context) error {
			_, err := s.github.SignIn(ctx)
			if errors.Is(err, managed.ErrLater) || errors.Is(err, managed.ErrAway) || errors.Is(err, context.Canceled) {
				return nil
			}
			return app.InWords(s.github.Explain(err))
		},
		Later:   s.github.Later,
		SignOut: s.signOutNow,
		Look:    func(ctx context.Context) error { return app.InWords(b.Look(ctx)) },
		Delete: func(ctx context.Context, id string) error {
			if t := s.Typing(); t != nil && t.Copy == id {
				return s.LeaveTyping(t)
			}
			return app.InWords(b.Forget(ctx, id))
		},
		BringBack: func(ctx context.Context, id string) (*gitop.Moved, error) {
			e := s.backupState().With(id)
			switch {
			case e == nil:
				return nil, &app.Problem{Kind: app.ProblemInput, What: "There is no such backup any more.", Safe: "Nothing was changed."}
			case e.Local:
				return a.PutBack(ctx, func(ctx context.Context) error { return s.PutBack(ctx, id) })
			}
			m, err := a.BringBack(ctx, *e)
			if err == nil {
				b.Brought(id)
			}
			return m, err
		},
	}
}

func (s *managedSession) backupState() app.BackupState {
	st := s.Backups.State()
	out := app.BackupState{Repo: s.repo, Editor: visualStudioName, CanSign: s.canSign, Account: st.Account, Time: st.Time, All: st.All,
		Branch: st.Branch, Unsaved: st.Unsaved, Left: st.Left, Trouble: st.Trouble, Before: st.Before, Checked: st.Checked, News: st.News}
	s.mu.Lock()
	out.Why = s.why
	s.mu.Unlock()
	if t := s.Typing(); t != nil {
		out.Earlier = append(out.Earlier, app.EarlierBackup{ID: t.Copy, Time: t.Time, Unsaved: t.Files, Local: true})
	}
	for _, f := range st.Found {
		out.Earlier = append(out.Earlier, app.EarlierBackup{ID: f.Session, Commit: f.Commit, Time: f.Time, Branch: f.Branch, Unsaved: f.Unsaved, Left: f.Left, Here: f.Here})
	}
	return out
}

// onBackup has f run when the backup's state is another.
func (s *managedSession) onBackup(f func()) {
	s.mu.Lock()
	s.backed = f
	s.mu.Unlock()
}

func (s *managedSession) backedUp() {
	s.mu.Lock()
	f := s.backed
	s.mu.Unlock()
	if f != nil {
		f()
	}
}

// askForSignIn has the user sign in when an interface opens, as nothing is
// backed up before. They can put it off.
func (s *managedSession) askForSignIn(ctx context.Context) {
	if s.Backups == nil || !s.canSign || s.github.Grant() != nil {
		return
	}
	if _, err := s.github.SignIn(ctx); err != nil && ctx.Err() == nil && !errors.Is(err, managed.ErrLater) && !errors.Is(err, managed.ErrAway) {
		sayf(s.env.Stderr, "gitbox: %s\n", textsafe.Line(explained(s.github.Explain(err)).Error(), 500))
	}
}

// lastWords are how a session ended, a sentence each; safe is whether
// GitHub has the work.
type lastWords struct {
	lines []string
	safe  bool
}

// finish makes the last copy and the last backup, and says what GitHub has
// then: the student may be about to leave this PC for good. Again it only
// says the same.
func (s *managedSession) finish(ctx context.Context) lastWords {
	s.last.Do(func() {
		// Once the window is closed, Windows gives Gitbox a few seconds.
		ctx, stop := context.WithCancel(ctx)
		defer stop()
		defer soon(s.rush, stop)()
		s.Finish(ctx) // End returns what went wrong with the copy
		s.words = s.lastly(context.WithoutCancel(ctx))
	})
	return s.words
}

// before says how things stand while the session is still open, in the
// words that finish will have: a backup comes first, if somebody is signed
// in, so that the last page has nothing to say that comes as a surprise
// (UX-09).
func (s *managedSession) before(ctx context.Context) web.Ending {
	if s.Backups != nil && s.github.Grant() != nil {
		b, stop := context.WithTimeout(ctx, awayBackup)
		s.BackUpNow(b) // what does not work is in the backup's state
		stop()
	}
	w := s.lastly(ctx)
	e := web.Ending{Words: w.lines, Safe: w.safe}
	if w.safe {
		e.Title = "GitHub has your work, but not every file"
		return e
	}
	e.Title = "Your work is only on this PC"
	if s.Backups == nil {
		return e
	}
	st := s.backupState()
	if !st.Time.IsZero() || !st.Before.IsZero() {
		e.Title = "Some of your work is only on this PC"
	}
	e.Connect = st.CanSign && st.Account == ""
	e.Again = st.Account != "" && !st.Safe()
	return e
}

// hurried is how long the last backup, and then the sign-out, may take
// once the window is closed.
const hurried = 1500 * time.Millisecond

// askEditor is what Visual Studio has not saved. Tests replace it.
var askEditor = func(ctx context.Context, s *managedSession) app.EditorState {
	return s.app().EditorState(ctx)
}

// lastly says how things stand. Text that is only in Visual Studio's
// window is in the last copies, but the student has to know: the window
// is still open, and closing it asks a question that is easy to get wrong.
func (s *managedSession) lastly(ctx context.Context) lastWords {
	s.mu.Lock()
	gone := s.gone
	s.mu.Unlock()
	if gone != "" {
		return lastWords{lines: []string{gone}, safe: true}
	}
	w := s.onGitHub(ctx)
	if !s.open || s.rush.Err() != nil { // a single command says it with its result
		return w
	}
	ed := askEditor(ctx, s)
	if ed.Clear() {
		return w
	}
	where := " The backup has it as you typed it."
	if s.Backups == nil || !s.backupState().Safe() || s.backupState().All {
		where, w.safe = " Only the recovery copy on this PC has it as you typed it.", false
		if len(w.lines) > 0 && w.lines[0] == allThere {
			w.lines[0] = "GitHub has everything that is saved."
		}
	}
	for i, l := range ed.Words() {
		if i == 0 && len(ed.Unsaved) > 0 {
			l += where
		}
		w.lines = append(w.lines, l)
	}
	return w
}

const allThere = "GitHub has all your work."

// onGitHub says what GitHub has of the work that is saved.
func (s *managedSession) onGitHub(ctx context.Context) lastWords {
	var st app.BackupState
	if s.Backups != nil {
		if st = s.backupState(); st.Safe() && !s.Backups.Waiting() {
			w := lastWords{lines: []string{allThere}, safe: true}
			if !st.All {
				w.lines[0] = "Your work is backed up on GitHub as it is now, in the branch " + st.Branch + ". It is not uploaded yet: 'gitbox " + s.repo + "' goes on with it, here or on another PC."
			}
			for _, l := range st.Left {
				w.lines = append(w.lines, "Only on this PC: "+l+".")
			}
			w.lines = append(w.lines, s.databasesHere(ctx)...)
			if s.hints {
				w.lines = append(w.lines, "To take the project off this PC: gitbox --destroy "+s.repo)
			}
			return w
		}
	}
	// A single command says so only when a backup did not work: the student
	// is still at it.
	if !s.open && st.Trouble == "" {
		return lastWords{}
	}
	what, err := s.Project.OnlyHere(ctx)
	switch {
	case err != nil:
		what = "what you did"
	case what == "":
		return lastWords{lines: []string{allThere}, safe: true}
	}
	if st.Account == "" && !st.Time.IsZero() { // signed out before the end
		return lastWords{lines: []string{"GitHub has your work as it was at " + st.Time.Local().Format("15:04") + ". What came after that is only on this PC, in " + s.Project.Folder + "."}}
	}
	if st.Account == "" && !st.Before.IsZero() { // nobody signed in this time
		w := lastWords{lines: []string{"Not uploaded: " + what + ". " + st.Had() + ", in " + s.Project.Folder + "."}}
		if st.Why != "" {
			w.lines = append(w.lines, st.Why)
		}
		w.lines = append(w.lines, s.databasesHere(ctx)...)
		return w
	}
	w := lastWords{lines: []string{"NOT on GitHub: " + what + ". It is only on this PC, in " + s.Project.Folder + "."}}
	switch {
	case s.Backups == nil:
	case st.Trouble != "":
		w.lines = append(w.lines, "The backup did not work: "+st.Trouble)
	case !s.canSign:
		w.lines = append(w.lines, "There is no backup, because Gitbox is not set up to sign in to GitHub on this PC.")
	case st.Account == "" && st.Why != "":
		w.lines = append(w.lines, st.Why+" There was no backup before that.")
	case st.Account == "":
		w.lines = append(w.lines, "There is no backup, because nobody was signed in to GitHub.")
	default:
		w.lines = append(w.lines, "There was no time for a backup.")
	}
	w.lines = append(w.lines, s.databasesHere(ctx)...)
	return w
}

// sayLast prints how the session ended.
func (s *managedSession) sayLast(ctx context.Context) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	if s.Backups != nil && s.github.Grant() != nil {
		t := time.AfterFunc(2*time.Second, func() {
			sayln(s.env.Stderr, "gitbox: backing up your work to GitHub before the session ends; Ctrl-C leaves that out.")
		})
		defer t.Stop()
	}
	for _, l := range s.finish(ctx).lines {
		sayf(s.env.Stderr, "gitbox: %s\n", textsafe.Line(l, 600))
	}
}
