package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/trusted"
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

	// The network step; nil params when the repository is local only.
	params *session.Params
	sel    string // the backend's name
	done   func()
	area   string

	mu      sync.Mutex
	courier *session.Courier
	ended   chan error // the courier's session result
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
	if _, err := s.snap.Take(ctx, recovery.ReasonSessionStart); err != nil {
		sayf(env.Stderr, "gitbox: could not keep a recovery copy of %s first, so nothing was started: %s\n", textsafe.Line(r.Path, 300), textsafe.Line(err.Error(), 500))
		return fail(ExitFailure)
	}
	s.native = &trusted.Native{Repo: r, Self: self, BeforeWrite: s.snap.BeforeWrite}

	if s.github == "" {
		sayf(env.Stderr, "gitbox: %s: %s.\n", textsafe.Line(r.Path, 300), s.why)
		return s, -1
	}
	// The network step needs a working sandbox and a place in memory for
	// its transfer repositories.
	o := *opts
	o.Repo = s.github
	p, sel, done, code := prepareSessionSel(ctx, &o, cfg, env)
	if p == nil {
		return fail(code)
	}
	s.params, s.done, s.sel = p, done, sel.Backend.Name()
	if s.area, err = os.MkdirTemp(p.RuntimeBase, "gitbox-transfer-"); err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return fail(ExitFailure)
	}
	objects, format, err := trusted.ObjectsOf(ctx, r.Path)
	if err != nil {
		sayf(env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
		return fail(ExitFailure)
	}
	if s.policy == SignInSession && s.sel != "bwrap" {
		// Only bwrap passes the broker's descriptor into a sandbox that
		// stays up (D-078 b); containers sign in for every step (18.16).
		sayf(env.Stderr, "gitbox: the %s backend cannot keep one sign-in for the whole session, so you will sign in to GitHub for each upload and fetch.\n", s.sel)
		s.policy = SignInEveryOperation
	}
	s.native.Net = &trusted.Network{Area: s.area, Objects: objects, Format: format, Open: s.openCourier}
	sayf(env.Stderr, "gitbox: Trusted Mode: %s, as your own Git; uploads and fetches with github.com/%s, signing in %s.\n",
		textsafe.Line(r.Path, 300), s.github, map[string]string{SignInSession: "once for this session", SignInEveryOperation: "for every upload and fetch"}[s.policy])
	return s, -1
}

// openCourier gives the network step for one operation (trusted.Network.Open).
func (s *trustedSession) openCourier(ctx context.Context) (trusted.Courier, func(), error) {
	if s.policy == SignInEveryOperation {
		return &stepCourier{s: s}, func() {}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.courier != nil {
		select {
		case err := <-s.ended:
			// The signed-in sandbox ended on its own: say so, and sign in
			// again rather than fail every later step.
			s.courier = nil
			if err != nil {
				sayf(s.env.Stderr, "gitbox: the signed-in GitHub sandbox ended (%s); signing in again.\n", textsafe.Line(err.Error(), 300))
			}
		default:
			return s.courier, func() {}, nil
		}
	}
	objects := s.native.Net.Objects
	c, err := session.NewCourier(s.area, objects)
	if err != nil {
		return nil, nil, err
	}
	p := *s.params
	p.Courier = c
	ended := make(chan error, 1)
	go func() {
		code, err := session.Run(context.WithoutCancel(ctx), p)
		if err == nil && code != 0 {
			err = fmt.Errorf("it exited with status %d", code)
		}
		ended <- err
	}()
	s.courier, s.ended = c, ended
	return c, func() {}, nil
}

// stepCourier signs in for one fetch or upload (D-079): each request is
// a session of its own, ended, its credential wiped, when it returns.
type stepCourier struct{ s *trustedSession }

func (c *stepCourier) Do(dir string, request []byte) ([]byte, error) {
	if !gitop.ValidTransferName(dir) {
		return nil, errors.New("bad transfer repository name")
	}
	var out []byte
	p := *c.s.params
	p.Transfer = &session.Transfer{Dir: filepath.Join(c.s.area, dir), Objects: c.s.native.Net.Objects}
	p.GitOp = &session.GitOp{Name: "network step", Request: request, Write: true, Network: true, Result: &out}
	code, err := session.Run(context.Background(), p)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("the network step exited with status %d", code)
	}
	return out, nil
}

// close ends the session: the signed-in sandbox first, then a last
// recovery copy (when end is set), the journal, the lock and the
// transfer area.
func (s *trustedSession) close(ctx context.Context, end bool) int {
	code := -1
	s.mu.Lock()
	c, ended := s.courier, s.ended
	s.courier = nil
	s.mu.Unlock()
	if c != nil {
		c.Close()
		select {
		case err := <-ended:
			if err != nil {
				sayf(s.env.Stderr, "gitbox: the signed-in GitHub sandbox did not end cleanly: %s\n", textsafe.Line(err.Error(), 300))
				code = ExitGitbox
			}
		case <-time.After(60 * time.Second):
			sayln(s.env.Stderr, "gitbox: the signed-in GitHub sandbox did not end within a minute; run 'gitbox --cleanup'.")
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
	return &app.App{Repo: name, Runner: nativeRunner{s.native}}
}

type nativeRunner struct{ n *trusted.Native }

func (r nativeRunner) RunGit(ctx context.Context, c app.Call) ([]byte, error) {
	return r.n.Run(ctx, c.Name, c.Request, c.Write, c.Network)
}

// target is how suggested commands name this session's repository.
func (s *trustedSession) target() string {
	return "--mode trusted " + textsafe.ShellQuote(s.repo.Path)
}
