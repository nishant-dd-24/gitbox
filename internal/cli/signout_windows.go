package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// Signing out of GitHub without being asked (D-086 s). The next person at
// a shared PC must not find somebody's sign-in, and the student who left
// did not think of it.

const (
	// awayBackup bounds the last backup before a sign-out. The PC goes on
	// running, but the sign-in must not wait for a slow network.
	awayBackup = time.Minute
	// signOutLimit bounds the sign-out itself, the request and the look
	// whether GitHub has done it.
	signOutLimit = 15 * time.Second
	// closingTime is how long Windows' shutdown waits for the interface.
	closingTime = 3 * time.Second
)

// Tests replace these.
var (
	sinceInput = winsys.SinceInput
	uptime     = winsys.Uptime
	idleLook   = 15 * time.Second // how often to look whether anybody is there
	hasPeople  = hasDesktop       // a remote command has no keyboard to look at
)

// leaving is a sign-out under way.
type leaving struct {
	hurry context.CancelFunc // no backup any more, and little time
	done  chan struct{}
}

// leave makes a last backup and signs out of GitHub, unless that is under
// way already. why goes on from "Gitbox signed out of GitHub at 14:32".
// Without backUp there is hardly any time. The session goes on, and the
// student can sign in again.
func (s *managedSession) leave(why string, backUp bool) *leaving {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.leaving; l != nil {
		if !backUp {
			l.hurry()
		}
		return l
	}
	l := &leaving{done: make(chan struct{})}
	ctx, hurry := context.WithCancel(context.Background())
	l.hurry = hurry
	if !backUp {
		hurry()
	}
	s.leaving = l
	go func() {
		defer close(l.done)
		defer hurry()
		s.goAway(ctx, why)
		s.mu.Lock()
		s.leaving = nil
		s.mu.Unlock()
		s.backedUp()
	}()
	return l
}

// goAway does what leave says; the end of ctx is the hurry.
func (s *managedSession) goAway(ctx context.Context, why string) {
	defer s.github.Away()()
	if ctx.Err() == nil {
		b, stop := context.WithTimeout(ctx, awayBackup)
		// What does not work is in the backup's state, and the local copy
		// has a notice of its own.
		if err := s.BackUpNow(b); err != nil && s.Backups == nil {
			sayf(s.env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
		}
		stop()
	}
	r, g := s.revoke(ctx)
	if g == nil {
		return
	}
	line, left := r.Result.Report(r.Why, g.Kind, g.Expires)
	said := "Gitbox signed out of GitHub at " + time.Now().Format("15:04") + why + "."
	sayf(s.env.Stderr, "gitbox: %s %s\n", said, textsafe.Line(line, textsafe.MaxText))
	if left != "" {
		said += " Nobody can use the sign-in on this PC any more, but GitHub has not confirmed the end of it."
	}
	s.mu.Lock()
	s.why = said
	s.mu.Unlock()
}

// endedElsewhere says that GitHub has ended the sign-in by itself.
func (s *managedSession) endedElsewhere() {
	said := "You were signed out of GitHub, noticed at " + time.Now().Format("15:04") + ": when you end Gitbox on one computer, GitHub signs you out of it on all of them."
	sayf(s.env.Stderr, "gitbox: %s\n", said)
	s.mu.Lock()
	s.why = said
	s.mu.Unlock()
	s.backedUp()
}

// soon calls cancel a moment after the end of hurry, unless stop comes
// first.
func soon(hurry context.Context, cancel func()) (stop func()) {
	over := make(chan struct{})
	go func() {
		select {
		case <-over:
			return
		case <-hurry.Done():
		}
		select {
		case <-over:
		case <-time.After(hurried):
			cancel()
		}
	}()
	return func() { close(over) }
}

// revoke has GitHub take the sign-in back, if there is one. Gitbox's own
// copy is gone in every case. The end of hurry leaves it little time.
func (s *managedSession) revoke(hurry context.Context) (*courier.Revoked, *auth.Grant) {
	ctx, cancel := context.WithTimeout(context.Background(), signOutLimit)
	defer cancel()
	defer soon(hurry, cancel)()
	r, g, err := s.github.SignOut(ctx)
	if g != nil && err != nil {
		r = &courier.Revoked{Result: auth.RevokeNotDone, Why: err.Error()}
	}
	return r, g
}

// signOut is the sign-out at the end, and says what came of it. An
// interface that is still open may have done it before.
func (s *managedSession) signOut() {
	s.signOff()
	s.mu.Lock()
	line := s.signedOff
	s.signedOff = ""
	s.mu.Unlock()
	if line != "" {
		sayf(s.env.Stderr, "gitbox: signed out on this PC; %s\n", textsafe.Line(line, textsafe.MaxText))
	}
}

// signOff signs out for good, and leaves what the terminal says of it in
// signedOff. It returns the words for the page, which is gone by then.
func (s *managedSession) signOff() string {
	s.mu.Lock()
	l, some := s.leaving, s.github != nil
	s.mu.Unlock()
	if !some {
		return ""
	}
	if l != nil {
		l.hurry()
		<-l.done
	}
	r, g := s.revoke(s.rush)
	if g == nil {
		return "Nobody is signed in to GitHub on this PC."
	}
	line, left := r.Result.Report(r.Why, g.Kind, g.Expires)
	s.mu.Lock()
	s.signedOff = line
	s.mu.Unlock()
	if left == "" {
		said := "You are signed out of GitHub, and GitHub no longer accepts the sign-in from this PC."
		if g.Kind == auth.KindApp {
			said += " It ends all of your Gitbox sign-ins together: on another computer you sign in again."
		}
		return said
	}
	said := "You are signed out: nobody can use your sign-in on this PC any more. GitHub has not confirmed the end of it"
	if !g.Expires.IsZero() {
		said += "; it stops working by itself at " + g.Expires.Local().Format("15:04")
	}
	return said + ". To end it yourself, open " + auth.SettingsURL(g.Kind) + " on your phone."
}

// signOutNow is the student's own "Sign out".
func (s *managedSession) signOutNow(ctx context.Context) error {
	select {
	case <-s.leave("", true).done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// watch keeps the student's work, and signs them out, when Windows says
// that they are away. It ends the session before Windows signs out or
// shuts down.
func (s *managedSession) watch() {
	stop, err := winsys.Watch("Gitbox is making a last copy of your work", s.happened)
	if err != nil {
		sayf(s.env.Stderr, "gitbox: Gitbox will not notice when Windows locks or shuts down (%v). Its last copy is then the one from a few minutes before, and you have to end Gitbox yourself to sign out of GitHub.\n", err)
		return
	}
	s.unwatch = stop
}

// begun is whether the session has begun. Before that a download may be
// under way, which goes on; the student is then signed out as soon as the
// session begins, for the reason why.
func (s *managedSession) begun(why string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Session == nil {
		s.away = why
		return false
	}
	return true
}

// happened runs on the thread that Windows waits for.
func (s *managedSession) happened(e winsys.Event) {
	switch e {
	case winsys.Locked:
		if s.begun(whyLocked) {
			s.leave(whyLocked, true)
		}
	case winsys.Sleeping:
		// Windows waits about two seconds: enough for a copy here and for
		// the sign-out, not for a backup.
		if !s.begun(whySleep) {
			return
		}
		l := s.leave(whySleep, false)
		if err := s.CopyNow(context.Background()); err != nil {
			sayf(s.env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
		}
		l.wait(hurried)
	case winsys.Awake:
		// Should the PC have been asleep before the sign-out was done.
		if s.begun(whySleep) {
			s.leave(whySleep, true)
		}
	case winsys.Ending:
		s.hurry()
		if !s.begun(whyEnding) {
			s.signOut()
			return
		}
		l := s.leave(whyEnding, false)
		err := s.FinishAlone(context.Background())
		l.wait(hurried)
		if e := s.Session.End(context.Background()); e != nil {
			err = e
		}
		if err != nil {
			sayf(s.env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
		}
		if s.quit != nil {
			// When this returns, Windows ends Gitbox: the interface gets a
			// moment to take its private folder away first.
			s.quit()
			select {
			case <-s.closed:
			case <-time.After(closingTime):
			}
		}
	}
}

const (
	whyLocked = ", because Windows was locked"
	whySleep  = ", because the PC went to sleep"
	whyEnding = ", because Windows was shutting down"
)

func (l *leaving) wait(limit time.Duration) {
	select {
	case <-l.done:
	case <-time.After(limit):
	}
}

// whileIdle signs the student out once nobody has touched the PC for
// limit, whatever program it was in: they work in Visual Studio, not in
// Gitbox. It returns with the end of ctx.
func (s *managedSession) whileIdle(ctx context.Context, limit time.Duration) {
	t := time.NewTicker(idleLook)
	defer t.Stop()
	before := uptime()
	var since time.Duration // of the sign-in: a phone is not this PC's keyboard
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := uptime()
		slept := now-before > idleLook+time.Minute // and Windows did not say so
		before = now
		if s.github.Grant() == nil {
			since = 0
			continue
		}
		if since == 0 {
			since = now
		}
		if slept {
			s.leave(whySleep, true)
			continue
		}
		idle, err := sinceInput()
		if err != nil {
			continue
		}
		if idle >= limit && now-since >= limit {
			s.leave(fmt.Sprintf(", because nobody had used this PC for %s", minutes(limit)), true)
		}
	}
}

func minutes(d time.Duration) string {
	if n := int(d / time.Minute); n != 1 {
		return fmt.Sprintf("%d minutes", n)
	}
	return "a minute"
}
