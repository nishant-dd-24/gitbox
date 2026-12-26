package managed

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/vstudio"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// StoreKey names the one recovery store in a project's private folder.
const StoreKey = "copies"

// Session is one Gitbox at work on a project: the only one on this PC,
// with a recovery copy at the start, before every change, every few
// minutes, and at the end.
type Session struct {
	Project *Project
	ID      string
	Copies  *Copies
	Runner  *Runner
	Backups *Backups // nil without backups to GitHub

	// Locks are the files that a Git which was cut off had left, and
	// which are gone now.
	Locks []string
	// Before are earlier sessions that ended without finishing.
	Before []recovery.Interrupted
	// First is the copy made at the start; nil when the newest one from
	// before has the same files, or when there are none.
	First *recovery.Manifest

	lock   *Lock
	notice func(string)
	stop   context.CancelFunc
	rounds sync.WaitGroup
	// soon asks for a copy and backup before the clock does, and up for
	// what is left to do on GitHub.
	soon, up     chan struct{}
	ask          chan struct{} // for news
	typedLock    sync.Mutex
	typed        []Typing // by earlier sessions, newest first
	finish, once sync.Once
	finished     error
	ended        error
	removed      bool // the folder is deleted; under Runner.writing
	hold         <-chan struct{}
}

// StartOptions say how a session runs.
type StartOptions struct {
	Self   string        // gitbox.exe
	Every  time.Duration // between copies; 0 makes none by the clock
	Notice func(string)  // what goes wrong with them
	GitHub *GitHub       // the way to GitHub; nil is none
	// Backup keeps what GitHub does not have on a branch of its own there,
	// while the user is signed in. Backed hears how that goes; may be nil.
	Backup bool
	Backed func(BackupState)
	// Hold keeps the backup from sending anything until it is closed; nil
	// does not. The first branch that an empty project gets on GitHub is
	// what GitHub shows of it, and that should be the student's.
	Hold <-chan struct{}
}

// Start opens a session on p. When it fails, nothing of it is left but
// the recovery copies it made.
func (p *Project) Start(ctx context.Context, o StartOptions) (_ *Session, err error) {
	if err := p.CheckFolder(); err != nil {
		return nil, err
	}
	id, err := runtimedir.NewSessionID()
	if err != nil {
		return nil, err
	}
	s := &Session{Project: p, ID: id, notice: o.Notice, stop: func() {}, soon: make(chan struct{}, 1), up: make(chan struct{}, 1), ask: make(chan struct{}, 1), hold: o.Hold}
	if s.notice == nil {
		s.notice = func(string) {}
	}
	if s.lock, s.Locks, err = p.Lock(); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			if s.Copies != nil && s.Copies.Journal != nil {
				s.Copies.Journal.Discard()
			}
			s.lock.Release()
		}
	}()
	if _, e := os.Lstat(filepath.Join(p.dir, copying)); !errors.Is(e, fs.ErrNotExist) {
		err = &GiveUp{"Gitbox was cut off while it copied this project.", "The folder that you chose is as it was.", "Close Gitbox and start it again. Then choose your folder again."}
		return nil, err
	}
	if err = p.finish(ctx); err != nil {
		return nil, fmt.Errorf("the download of %s was cut off, and the rest of its files could not be written: %w", p.Repo, err)
	}
	if s.Copies, err = p.OpenCopies(o.Self, id); err != nil {
		return nil, fmt.Errorf("recovery copies: %w", err)
	}
	said := "" // each reason once
	s.Copies.Notice = func(m string) {
		if m != said {
			said = m
			s.notice(m)
		}
	}
	// Whoever has the lock can tell which journals are left over.
	if s.Before, err = recovery.ScanJournals(p.dir); err != nil {
		return nil, fmt.Errorf("the journals of earlier sessions: %w", err)
	}
	j, err := recovery.OpenJournal(p.dir, id)
	if err != nil {
		return nil, err
	}
	s.Copies.Journal = j
	if err = j.Append(recovery.Record{Type: recovery.JournalStart, Repo: p.Repo, Mode: runtimedir.ModeManaged,
		BootID: winsys.BootID(), PID: os.Getpid()}); err != nil {
		return nil, err
	}
	reason := recovery.ReasonSessionStart
	if len(s.Before) > 0 {
		reason = recovery.ReasonInterrupted
	}
	if s.First, err = s.Copies.Take(ctx, reason); err != nil {
		return nil, fmt.Errorf("no recovery copy could be made first, so nothing was started: %w", err)
	}
	if s.typed, _, err = p.typings(s.Copies.Store, id); err != nil {
		s.notice("whether something was not saved in Visual Studio when Gitbox was last here cannot be said: " + err.Error())
	}
	// The files are as those sessions left them, and copied.
	for _, i := range s.Before {
		if e := i.Resolve(); e != nil {
			s.notice(fmt.Sprintf("the journal of session %s stays: %v", i.Session, e))
		}
	}
	s.Runner = &Runner{Project: p, Self: o.Self, BeforeWrite: s.Copies.BeforeWrite, GitHub: o.GitHub}
	if o.Backup && o.GitHub != nil {
		s.Backups = &Backups{Project: p, Copies: s.Copies, GitHub: o.GitHub, Session: id, Changed: o.Backed, dirty: true}
		if g := p.LastOnGitHub(); g != nil {
			s.Backups.state.Before = g.Time
		}
		s.Backups.hold = s.still
		s.Runner.After = func() { poke(s.soon) }
		s.Runner.BeforeWrite = func(ctx context.Context, name string, paths []string) error {
			err := s.Copies.BeforeWrite(ctx, name, paths)
			if err == nil && !filesStay(name) {
				s.prepare(ctx)
			}
			return err
		}
		o.GitHub.state.Lock()
		o.GitHub.first = func() {
			s.Backups.todo()
			s.Backups.update(func(*BackupState) {})
			poke(s.soon)
			poke(s.ask)
		}
		o.GitHub.state.Unlock()
		if o.GitHub.Grant() != nil {
			poke(s.soon)
			poke(s.ask)
		}
	}
	if o.Every > 0 {
		var cctx context.Context
		cctx, s.stop = context.WithCancel(context.WithoutCancel(ctx))
		s.rounds.Go(func() { s.everyFew(cctx, o.Every) })
		if s.Backups != nil {
			s.rounds.Go(func() { s.sendAll(cctx) })
		}
	}
	return s, nil
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// backupPause is the least time between two copies that are asked for.
var backupPause = time.Minute

// newsEvery is how often GitHub is asked what others uploaded, and newsAgain
// when, after the user wanted something of GitHub's just then.
var newsEvery, newsAgain = 5 * time.Minute, 10 * time.Second

// sendAll does what is to be done on GitHub. What did not work is tried
// again after the next copy. It also asks for news, while somebody is
// signed in.
func (s *Session) sendAll(ctx context.Context) {
	if s.hold != nil {
		select {
		case <-ctx.Done():
			return
		case <-s.hold:
		}
		if s.Backups.Waiting() {
			poke(s.up) // BackUpNow leaves it to this
		}
	}
	look := time.NewTimer(newsEvery)
	defer look.Stop()
	news := func() {
		if s.Backups.GitHub.Grant() == nil {
			return // signing in asks
		}
		if err := s.Backups.news(ctx); errors.Is(err, errYield) {
			look.Reset(newsAgain)
			return
		}
		look.Reset(newsEvery)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.ask:
			news()
			continue
		case <-look.C:
			news()
			continue
		case <-s.up:
		}
		if err := s.Backups.send(ctx, true); errors.Is(err, errAgain) || errors.Is(err, errYield) {
			poke(s.soon)
		}
	}
}

// everyFew makes a copy every so often. A failure is said once, not
// every time, and once more when copies work again.
func (s *Session) everyFew(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	failing := ""
	var last time.Time
	var asked <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.soon:
			// Only for the backup: the clock's copies are enough here.
			if asked == nil && s.Backups.GitHub.Grant() != nil {
				asked = time.After(time.Until(last.Add(backupPause)))
			}
			continue
		case <-asked:
		case <-t.C:
		}
		asked, last = nil, time.Now()
		err := s.CopyNow(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil && err.Error() != failing:
			failing = err.Error()
			s.notice("no recovery copy could be made just now: " + failing)
		case err == nil && failing != "":
			failing = ""
			s.notice("recovery copies are made again")
		}
	}
}

// CopyNow makes a recovery copy between two of the clock's. While Git
// changes the files there is none: the one made just before counts.
func (s *Session) CopyNow(ctx context.Context) error {
	if !s.Runner.writing.TryLock() {
		return nil
	}
	defer s.Runner.writing.Unlock()
	if s.Runner.over {
		return nil
	}
	_, err := s.Copies.Take(ctx, recovery.ReasonPeriodic)
	if err == nil {
		s.prepare(ctx)
	}
	return err
}

// BackUpNow makes a copy, and a backup of it if the user is signed in,
// and waits until GitHub has it. A change under way comes first. The end
// of ctx ends the waiting and the backup, not the copy.
func (s *Session) BackUpNow(ctx context.Context) error {
	release, err := s.still(ctx)
	if err != nil {
		return err
	}
	_, err = s.Copies.Take(context.WithoutCancel(ctx), recovery.ReasonPeriodic)
	if err == nil {
		s.gather(ctx)
	}
	release()
	if err != nil {
		return err
	}
	return s.upload(ctx)
}

// still waits until nobody changes the project, and keeps it so until
// release is called.
func (s *Session) still(ctx context.Context) (release func(), err error) {
	for !s.Runner.writing.TryLock() {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	if s.Runner.over {
		s.Runner.writing.Unlock()
		return nil, ErrEnded
	}
	return s.Runner.writing.Unlock, nil
}

// prepare makes a backup of the copy just made, and has it sent. The
// caller holds Runner.writing.
func (s *Session) prepare(ctx context.Context) {
	if s.gather(ctx) && s.Backups.Waiting() {
		poke(s.up)
	}
}

// upload sends what gather made, and does both once more if GitHub has
// something else than this PC thought.
func (s *Session) upload(ctx context.Context) error {
	if s.hold != nil {
		select {
		case <-s.hold:
		default:
			return nil
		}
	}
	for again := false; ; again = true {
		// One that is on its way counts only once it has arrived.
		if s.Backups != nil && s.Backups.GitHub.hold(ctx) {
			s.Backups.GitHub.mu.Unlock()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.Backups == nil || !s.Backups.Waiting() || s.Backups.GitHub.Grant() == nil {
			return nil
		}
		err := s.Backups.send(ctx, false)
		if again || !errors.Is(err, errAgain) {
			return err
		}
		s.Runner.writing.Lock()
		s.gather(ctx)
		s.Runner.writing.Unlock()
	}
}

// gather makes a backup of the copy just made, if the user is signed in,
// and returns whether it did. The caller holds Runner.writing.
func (s *Session) gather(ctx context.Context) bool {
	if s.Backups == nil {
		return false
	}
	g := s.Backups.GitHub.Grant()
	if g == nil || g.Who.ID <= 0 {
		return false
	}
	if err := s.Backups.prepare(ctx, g.Who); err != nil {
		if ctx.Err() == nil {
			s.Backups.trouble(err)
		}
		return false
	}
	return true
}

// SaveInEditor has Visual Studio save the project's files, and says what
// is still unsaved. Told by another program it saves without a question,
// also over a file that changed on the disk since it was opened. So two
// copies come first: the files as they are, and as the editor holds them.
func (s *Session) SaveInEditor(ctx context.Context) (*Editors, error) {
	s.Runner.writing.Lock()
	defer s.Runner.writing.Unlock()
	if s.Runner.over {
		return nil, ErrEnded
	}
	for _, unsaved := range []bool{false, true} {
		if _, err := s.Copies.take(ctx, recovery.ReasonBeforeGitOp, unsaved, "", nil); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrNoCopy, err)
		}
	}
	return s.Project.Editors(s.Copies.Self, vstudio.DoSave), nil
}

// lastBackup bounds the backup at the end. The next session goes on with
// what it did not get done.
const lastBackup = 5 * time.Minute

// Finish waits for a change under way, makes a last copy, and a last
// backup if the user is signed in. The end of ctx ends the backup, not the
// copy. Afterwards the session only waits for End.
//
// A sign-in that waits for the user's phone ends first: they are leaving,
// and the last backup would wait its turn behind it.
func (s *Session) Finish(ctx context.Context) error {
	s.finish.Do(func() {
		if g := s.Runner.GitHub; g != nil {
			defer g.Away()()
		}
		s.stop()
		s.rounds.Wait()
		s.Runner.writing.Lock()
		s.Runner.over = true
		s.Runner.writing.Unlock()
		if _, s.finished = s.Copies.Take(context.WithoutCancel(ctx), recovery.ReasonSessionEnd); s.finished != nil || s.Copies.alone {
			return
		}
		s.Copies.prune(time.Now())
		if s.Backups == nil {
			return
		}
		ctx, cancel := context.WithTimeout(ctx, lastBackup)
		defer cancel()
		s.Runner.writing.Lock()
		s.gather(ctx)
		s.Runner.writing.Unlock()
		s.upload(ctx) // what goes wrong is in the backup's state
		if err := s.Backups.settle(context.WithoutCancel(ctx)); err != nil {
			s.notice("the next session will offer to bring back this one's backup: " + err.Error())
		}
	})
	return s.finished
}

// End is Finish, and lets others work on the project. It may be called
// more than once, also from two places at a time; each call returns when
// the session has ended.
func (s *Session) End(ctx context.Context) error {
	s.once.Do(func() {
		err := s.Finish(ctx)
		if s.Runner.GitHub != nil {
			// An upload or download under way ends here, and leaves the
			// project as it was.
			s.Runner.GitHub.Close()
			s.Runner.GitHub.idle(2 * time.Second)
		}
		end := func() error { return s.Copies.Journal.End(recovery.EndClean) }
		if err != nil {
			problem := err.Error()
			end = func() error { return s.Copies.Journal.EndWith(problem) }
			err = fmt.Errorf("no recovery copy was made at the end: %w", err)
		}
		if e := end(); e != nil {
			err = errors.Join(err, e)
		}
		s.ended = errors.Join(err, s.lock.Release())
		if s.removed && s.ended == nil {
			if e := s.Project.erase(); e != nil {
				s.notice("what Gitbox kept of the project could not be deleted yet, and Gitbox does that when it is started next: " + e.Error())
			}
		}
	})
	return s.ended
}

// FinishAlone is Finish while Windows shuts down: it may no longer let a
// new program start, so the last copy is made without asking Git, and
// there is no backup.
func (s *Session) FinishAlone(ctx context.Context) error {
	s.Copies.mu.Lock()
	s.Copies.alone = true
	s.Copies.mu.Unlock()
	return s.Finish(ctx)
}

// Restored is where a restored copy of the project gets a new folder of
// its own: beside the project, where its owner will see it.
func (p *Project) Restored() string { return filepath.Dir(p.Folder) }

// Name is the project's folder without the way to it.
func (p *Project) Name() string { return filepath.Base(p.Folder) }

// Interrupted are the sessions of the project that ended without
// finishing.
func (p *Project) Interrupted() ([]recovery.Interrupted, error) { return recovery.ScanJournals(p.dir) }
