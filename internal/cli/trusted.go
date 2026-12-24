//go:build !windows

package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/trusted"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// trustedSession is one Trusted Mode session (D-071 to D-081): the
// user's own repository, opened once, locked by Gitbox, with a recovery
// copy at the start, before every write and at the end. Local steps run
// as the user's own Git; fetches and uploads go through transfer
// repositories and the sandboxed network step, signed in once for the
// session (D-078) or for every operation (D-079).
type trustedSession struct {
	repo    *trusted.Repo
	github  string // OWNER/REPO; "" when origin is not on GitHub
	why     string // why it is not, in plain words
	lock    *trusted.Lock
	snap    *trusted.Snapshotter
	journal *recovery.Journal
	native  *trusted.Native
	policy  string
	env     Env
	// history is the repository's activity history; nil when it could
	// not be opened, which was said.
	history  *activity.Log
	stateDir string

	// The network step; nil when the repository is local only. sel is
	// the backend it runs in, for the interfaces' contract.
	steps *session.NetworkSteps
	sel   *backend.Selected
	done  func()
	area  string
	// rt is the session's runtime directory: its record lets --panic end
	// this session and the next start sweep what a crash left, the
	// transfer area included (D-076).
	rt *runtimedir.Dir
}

// trustedConfirm asks before Gitbox uses a repository it has not used,
// or one whose folder or GitHub repository changed (D-074). It is
// replaced in tests.
var trustedConfirm = func(env Env, question string) bool { return confirm(env, question) }

// openTrusted opens opts.TrustedPath for a Trusted session. On failure it
// has said why and returns the exit status.
func openTrusted(ctx context.Context, opts *Options, cfg *config.Config, env Env) (*trustedSession, int) {
	if hostcheck.Gather().IsRoot {
		sayln(env.Stderr, "gitbox: refusing to run as root; run Gitbox as your normal user.")
		return nil, ExitFailure
	}
	mgr, err := workspace.NewManager(cfg.WorkspaceRoot)
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return nil, ExitFailure
	}
	home, _ := os.UserHomeDir()
	r, err := trusted.Open(opts.TrustedPath, trusted.Places{Home: home, WorkspaceRoot: mgr.Root, StateDir: mgr.StateDir})
	if err != nil {
		sayf(env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
		return nil, ExitFailure
	}
	s := &trustedSession{repo: r, policy: signInPolicy(opts, cfg), env: env}
	fail := func(code int) (*trustedSession, int) {
		s.close(ctx, false)
		return nil, code
	}
	if err := trusted.CheckGitLocks(r.GitDir); err != nil {
		sayf(env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
		return fail(ExitFailure)
	}
	origin, err := trusted.OriginOf(ctx, r)
	if err != nil {
		sayf(env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
		return fail(ExitFailure)
	}
	s.github, s.why = origin.GitHub, origin.Why

	// Confirm a repository Gitbox has not used, or one that changed.
	reg := trusted.Registry{StateDir: mgr.StateDir}
	change, old, err := reg.Lookup(r, s.github)
	if err != nil {
		sayf(env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
		return fail(ExitFailure)
	}
	if change != trusted.Same {
		where := "nowhere (" + s.why + ")"
		if s.github != "" {
			where = "github.com/" + s.github
		}
		var q string
		switch change {
		case trusted.New:
			q = fmt.Sprintf("Gitbox has not opened %s before. In Trusted Mode it works on this folder directly, as your own Git, and uploads and fetches with %s. Open it?",
				textsafe.Line(r.Path, 300), where)
		case trusted.Replaced:
			q = fmt.Sprintf("%s is not the folder Gitbox opened before: it was moved, replaced or made again. Open it as a new repository, uploading and fetching with %s?",
				textsafe.Line(r.Path, 300), where)
		default:
			was := "nowhere"
			if old != nil && old.GitHub != "" {
				was = "github.com/" + old.GitHub
			}
			q = fmt.Sprintf("%s used to upload and fetch with %s; its origin now says %s. Use %s from now on?",
				textsafe.Line(r.Path, 300), was, where, where)
		}
		if !trustedConfirm(env, q) {
			sayln(env.Stderr, "gitbox: nothing was opened or changed.")
			return fail(ExitFailure)
		}
		if err := reg.Record(r, s.github, time.Now()); err != nil {
			sayf(env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
			return fail(ExitFailure)
		}
	}
	if s.lock, err = reg.LockRepo(r); err != nil {
		sayf(env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
		return fail(ExitFailure)
	}

	// The network step needs a working sandbox. Preparing it may restart
	// Gitbox in a systemd scope, so it comes before the session writes
	// anything: a journal or a runtime directory made earlier would look
	// to the restarted Gitbox like a session that was interrupted.
	var p *session.Params
	if s.github != "" {
		o := *opts
		o.Repo = s.github
		var code int
		if p, s.sel, s.done, code = prepareSandbox(ctx, &o, cfg, env); p == nil {
			return fail(code)
		}
	}

	self, err := os.Executable()
	if err == nil {
		self, err = filepath.EvalSymlinks(self)
	}
	if err != nil {
		sayf(env.Stderr, "gitbox: cannot find the gitbox program: %v\n", err)
		return fail(ExitFailure)
	}
	id, err := session.NewID()
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return fail(ExitFailure)
	}
	// The journal lets a later start see an interrupted session; a
	// session without one still runs, and says so.
	if j, err := recovery.OpenJournal(mgr.StateDir, id); err == nil {
		if err := j.Append(recovery.Record{Type: recovery.JournalStart, Repo: r.Path, Mode: runtimedir.ModeTrusted, BootID: session.BootID(), PID: os.Getpid()}); err != nil {
			j.Discard()
		} else {
			s.journal = j
		}
	}
	if s.journal == nil {
		sayln(env.Stderr, "gitbox: if this session is interrupted, the next start will not notice it (no session journal).")
	}
	// What a crashed session left, Trusted or Isolated, goes before this
	// one starts, as an Isolated start does (DESIGN §7).
	if base, _, err := runtimedir.Base(); err == nil {
		if stale, err := session.SweepStale(base, StaleRemovers()); err == nil {
			sayAdvice(env, stale)
		}
	}
	if s.rt, err = trustedRuntime(id, r.Path); err != nil {
		if s.github != "" {
			// Transfer repositories live only in memory (D-073).
			sayf(env.Stderr, "gitbox: no private runtime directory in memory for the transfer area: %s\n", textsafe.Line(err.Error(), 300))
			return fail(ExitFailure)
		}
		sayf(env.Stderr, "gitbox: 'gitbox --panic' will not find this session (no runtime directory: %s).\n", textsafe.Line(err.Error(), 300))
		s.rt = nil
	}
	// Recovery copies are not optional here: Gitbox works on the user's
	// only copy, so without a store nothing that writes runs (D-075).
	if !cfg.Recovery.Enabled {
		sayln(env.Stderr, "gitbox: recovery.enabled is false in the configuration; Trusted Mode works on your only copy, so it does not run without recovery copies.")
		return fail(ExitUsage)
	}
	if s.snap, err = trusted.OpenSnapshotter(r, mgr.StateDir, self, id, session.BootID()); err != nil {
		sayf(env.Stderr, "gitbox: recovery copies: %s\n", textsafe.Line(err.Error(), 500))
		return fail(ExitFailure)
	}
	s.snap.Journal = s.journal
	s.stateDir = mgr.StateDir
	if s.history, err = activity.OpenTrusted(mgr.StateDir, recovery.TrustedKey(r.Dev, r.Ino, r.Path)); err != nil {
		sayf(env.Stderr, "gitbox: changes will not be added to the activity history: %v\n", err)
		s.history = nil
	}
	before := interruptedHere(mgr.StateDir, r.Path, id, env)
	reason := recovery.ReasonSessionStart
	if len(before) > 0 {
		reason = recovery.ReasonInterrupted
	}
	m, err := s.snap.Take(ctx, reason)
	if err != nil {
		sayf(env.Stderr, "gitbox: could not keep a recovery copy of %s first, so nothing was started: %s\n", textsafe.Line(r.Path, 300), textsafe.Line(err.Error(), 500))
		return fail(ExitFailure)
	}
	reviewInterrupted(before, r.Path, m, env)
	s.native = &trusted.Native{Repo: r, Self: self, BeforeWrite: s.snap.BeforeWrite}

	if s.github == "" {
		sayf(env.Stderr, "gitbox: %s: %s.\n", textsafe.Line(r.Path, 300), s.why)
		return s, -1
	}
	// The network step's transfer repositories have a place in memory.
	s.area = s.rt.Join("transfer")
	if err = os.Mkdir(s.area, 0o700); err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return fail(ExitFailure)
	}
	objects, format, err := trusted.ObjectsOf(ctx, r.Path)
	if err != nil {
		sayf(env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
		return fail(ExitFailure)
	}
	if s.policy == SignInSession && s.sel.Backend.Name() != "bwrap" {
		// Only bwrap passes the broker's descriptor into a sandbox that
		// stays up (D-078 b); containers sign in for every step (18.16).
		sayf(env.Stderr, "gitbox: the %s backend cannot keep one sign-in for the whole session, so you will sign in to GitHub for each upload and fetch.\n", s.sel.Backend.Name())
		s.policy = SignInEveryOperation
	}
	s.steps = &session.NetworkSteps{Params: *p, Area: s.area, Objects: objects, EveryOperation: s.policy == SignInEveryOperation,
		Notice: func(m string) { sayf(s.env.Stderr, "gitbox: %s.\n", textsafe.Line(m, 300)) }}
	s.native.Net = &trusted.Network{Area: s.area, Objects: objects, Format: format, Open: s.openStep}
	sayf(env.Stderr, "gitbox: Trusted Mode: %s, as your own Git; uploads and fetches with github.com/%s, signing in %s.\n",
		textsafe.Line(r.Path, 300), s.github, map[string]string{SignInSession: "once for this session", SignInEveryOperation: "for every upload and fetch"}[s.policy])
	return s, -1
}

// interruptedHere returns the earlier Trusted sessions of repo that ended
// without finishing, oldest first (PLAN 18.10).
func interruptedHere(stateDir, repo, self string, env Env) []recovery.Interrupted {
	found, err := recovery.ScanJournals(stateDir)
	if err != nil {
		sayf(env.Stderr, "gitbox: could not check for interrupted sessions: %s\n", textsafe.Line(err.Error(), 300))
		return nil
	}
	var mine []recovery.Interrupted
	for _, i := range found {
		if i.Session != self && i.Mode == runtimedir.ModeTrusted && i.Repo == repo {
			mine = append(mine, i)
		}
	}
	return mine
}

// reviewInterrupted reports the newest of them and resolves them all,
// once the snapshot taken at this start (m, nil when the repository
// matched the last one) keeps the repository as they left it. Gitbox
// does not change the repository for them: their work is in it.
func reviewInterrupted(before []recovery.Interrupted, repo string, m *recovery.Manifest, env Env) {
	if len(before) == 0 {
		return
	}
	i := before[len(before)-1]
	what := "was interrupted"
	switch {
	case i.Dirty:
		what = "ended without finishing its cleanup"
	case i.BootID != "" && !i.SameBoot(session.BootID()):
		what = "was interrupted before this computer restarted"
	}
	kept := "The repository matches its last recovery copy."
	if m != nil {
		kept = fmt.Sprintf("Recovery copy %s, taken now, keeps it as it is; see 'gitbox recover show %s'.", m.ID, m.ID)
	}
	sayf(env.Stderr, "gitbox: the last Trusted Mode session of %s (started %s) %s. Its work is in the repository as it was left. %s\n",
		textsafe.Line(repo, 300), i.Started.Local().Format("2006-01-02 15:04"), what, kept)
	for _, j := range before {
		if err := j.Resolve(); err != nil {
			sayf(env.Stderr, "gitbox: session journal %s: %s\n", j.Session, textsafe.Line(err.Error(), 300))
		}
	}
}

// trustedRuntime makes the session's runtime directory and records the
// session in it.
func trustedRuntime(id, repo string) (*runtimedir.Dir, error) {
	base, _, err := runtimedir.Base()
	if err != nil {
		return nil, err
	}
	d, err := runtimedir.Create(base, id)
	if err != nil {
		return nil, err
	}
	m, err := runtimedir.NewMeta(id, "", "")
	if err == nil {
		m.Mode, m.Repo = runtimedir.ModeTrusted, repo
		err = d.WriteMeta(m)
	}
	if err != nil {
		d.Remove()
		return nil, err
	}
	return d, nil
}

// view is what the interfaces show of this session.
func (s *trustedSession) view() *uiview.Trusted {
	return &uiview.Trusted{Path: s.repo.Path, Facts: trusted.Facts}
}

// params are the network step's sandbox parameters, for the interfaces
// to bring its sign-in codes and teardowns to the screen; nil when the
// repository is local only. Set them before the first upload or fetch.
func (s *trustedSession) params() *session.Params {
	if s.steps == nil {
		return nil
	}
	return &s.steps.Params
}

// sayTo has the session report to w from now on, its network step's
// sign-in included, which would otherwise write over an interface.
func (s *trustedSession) sayTo(w io.Writer) {
	s.env.Stderr = w
	if p := s.params(); p != nil {
		p.Stderr = w
	}
}

// openStep gives the network step for one operation (trusted.Network.Open).
func (s *trustedSession) openStep(ctx context.Context) (trusted.Courier, func(), error) {
	c, release, err := s.steps.Open(ctx)
	if err != nil {
		return nil, nil, err
	}
	return c, release, nil
}

// close ends the session: the signed-in sandbox first, then a last
// recovery copy (when end is set), the journal, the lock and the
// transfer area.
func (s *trustedSession) close(ctx context.Context, end bool) int {
	code := -1
	if s.steps != nil {
		if err := s.steps.Close(time.Minute); err != nil {
			sayf(s.env.Stderr, "gitbox: the signed-in GitHub sandbox did not end cleanly: %s\n", textsafe.Line(err.Error(), 300))
			code = ExitGitbox
		}
	}
	if end && s.snap != nil {
		if _, err := s.snap.Take(ctx, recovery.ReasonSessionEnd); err != nil {
			sayf(s.env.Stderr, "gitbox: no recovery copy was kept at the end: %s\n", textsafe.Line(err.Error(), 300))
			code = ExitGitbox
		}
	}
	if s.area != "" {
		if err := os.RemoveAll(s.area); err != nil {
			sayf(s.env.Stderr, "gitbox: %v\n", err)
			code = ExitGitbox
		}
	}
	if s.rt != nil {
		if err := s.rt.Remove(); err != nil {
			sayf(s.env.Stderr, "gitbox: %v\n", err)
			code = ExitGitbox
		}
	}
	if s.journal != nil {
		outcome := recovery.EndClean
		if code == ExitGitbox {
			outcome = recovery.EndDirty
		}
		s.journal.End(outcome)
	}
	if s.done != nil {
		s.done()
	}
	s.lock.Release()
	s.repo.Close()
	return code
}

// app is the Git application on this session's repository.
func (s *trustedSession) app() *app.App {
	name := s.github
	if name == "" {
		name = filepath.Base(s.repo.Path)
	}
	// No identity is passed: the user's own Git picks the name and email,
	// the repository's own setting included.
	a := &app.App{Repo: name, Runner: nativeRunner{s.native}, Watch: s.repo, Trusted: true}
	if s.history != nil {
		a.Activity, a.RecordFailed = s.history, activityFailed(s.env)
	}
	return a
}

// readHistory reads this repository's activity history, for the
// interfaces.
func (s *trustedSession) readHistory(limit int) ([]activity.Entry, int, error) {
	return readTrustedActivity(s.stateDir, recovery.TrustedKey(s.repo.Dev, s.repo.Ino, s.repo.Path), limit)
}

type nativeRunner struct{ n *trusted.Native }

func (r nativeRunner) RunGit(ctx context.Context, c app.Call) ([]byte, error) {
	return r.n.Run(ctx, c.Name, c.Request, c.Write, c.Network)
}

// target is how suggested commands name this session's repository.
func (s *trustedSession) target() string {
	return "--mode trusted " + textsafe.ShellQuote(s.repo.Path)
}
