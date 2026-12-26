package cli

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/managed"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/web"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// homeSignIn is the sign-in to GitHub before a project is chosen (S-02,
// D-088). It signs the student out as a session does, and goes to the project
// that they choose, for which alone it is good from then on. If that does not
// open, it comes back.
type homeSignIn struct {
	cfg    *config.Config
	env    Env
	home   *web.Home
	stop   func()        // ends Home
	closed chan struct{} // closed when Home has ended

	mu      sync.Mutex
	g       *managed.GitHub // nil while a project has it
	s       *managedSession // that project's; it hears what Windows says
	repos   web.HomeRepos   // as last listed
	leaving *leaving
	unwatch func()

	idle context.CancelFunc
}

func newHomeSignIn(cfg *config.Config, env Env, stop func()) *homeSignIn {
	h := &homeSignIn{cfg: cfg, env: env, stop: stop, closed: make(chan struct{})}
	h.g = h.fresh()
	return h
}

// begin watches Windows. It is called once Home is there.
func (h *homeSignIn) begin(home *web.Home) {
	h.home = home
	stop, err := winsys.Watch("Gitbox is making a last copy of your work", h.happened)
	if err != nil {
		h.env.notWatched(err)
	} else {
		h.unwatch = stop
	}
	if h.cfg.Auth.ClientID != "" && hasPeople() {
		var ctx context.Context
		ctx, h.idle = context.WithCancel(context.Background())
		go whileIdle(ctx, h.cfg.Auth.Idle(), func() bool {
			g := h.mine()
			return g != nil && g.Grant() != nil
		}, func(why string) { h.leave(why, false) })
	}
}

// fresh is a way to GitHub that is for no project yet.
func (h *homeSignIn) fresh() *managed.GitHub {
	g := gitHubOf(h.cfg)
	h.takes(g)
	return g
}

// takes has g speak to Home.
func (h *homeSignIn) takes(g *managed.GitHub) {
	g.Show = func(c *courier.Code) { h.home.ShowSignIn(codeOf(c)) }
	g.Signed, g.Notice, g.Progress = nil, nil, nil
	g.Ended = func() { h.home.SignedOut(endedElsewhere()) }
}

func (h *homeSignIn) mine() *managed.GitHub {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.g
}

// signIn has the student sign in, and gives the account's name; "" is that
// they do not want to now.
func (h *homeSignIn) signIn(ctx context.Context) (string, error) {
	h.mu.Lock()
	if l := h.leaving; l != nil { // the end of the last one comes first
		h.mu.Unlock()
		<-l.done
		h.mu.Lock()
	}
	if h.g != nil && h.g.Repo() != "" && h.g.Grant() == nil { // it was for a project that did not open
		h.g.Close()
		h.g = h.fresh()
	}
	g := h.g
	h.mu.Unlock()
	if g == nil {
		return "", nil
	}
	grant, err := g.SignIn(ctx)
	switch {
	case errors.Is(err, managed.ErrLater), errors.Is(err, managed.ErrAway):
		return "", nil
	case err != nil:
		return "", g.Explain(err)
	case grant == nil:
		return "", nil // signed out in the same moment
	case grant.Who.Login == "":
		<-h.leave("", false).done
		return "", &app.Problem{What: "GitHub did not say who signed in.", Safe: "Nobody is signed in now.", Next: "Try again in a moment.", Details: grant.WhoProblem}
	}
	return grant.Who.Login, nil
}

func (h *homeSignIn) later() {
	h.mu.Lock()
	g, s := h.g, h.s
	h.mu.Unlock()
	if g == nil && s != nil { // the project that is being opened asks
		s.mu.Lock()
		g = s.github
		s.mu.Unlock()
	}
	if g != nil {
		g.Later()
	}
}

// onlyFor is why the student has to sign in once more.
func onlyFor(repo string) string {
	return "Your sign-in was for " + repo + " only. Gitbox asks for a new one for each project."
}

// anew has the student sign in once more, as g is for one project from
// before, which did not open. A nil answer without an error is that they do
// not want to; nobody is signed in then.
func (h *homeSignIn) anew(ctx context.Context, g *managed.GitHub) (*managed.GitHub, error) {
	why := ""
	if g.Grant() != nil {
		why = onlyFor(g.Repo())
	}
	revoke(context.Background(), g)
	g.Close()
	h.mu.Lock()
	if h.g != g {
		h.mu.Unlock()
		return nil, nil
	}
	next := h.fresh()
	next.Show = func(c *courier.Code) {
		code := codeOf(c)
		if code != nil {
			code.Why = why
		}
		h.home.ShowSignIn(code)
	}
	h.g = next
	h.mu.Unlock()
	who, err := h.signIn(ctx)
	next.Hand(func() { h.takes(next) })
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	h.home.SignedIn(who)
	if err != nil || who == "" {
		return nil, err
	}
	return next, nil
}

// list is which projects the account can open. A sign-in that is for one
// project already lists nothing: with now the student signs in once more, and
// otherwise it is what was so before.
func (h *homeSignIn) list(ctx context.Context, now bool) (web.HomeRepos, error) {
	h.mu.Lock()
	g, last := h.g, h.repos
	h.mu.Unlock()
	if now && g != nil && g.Repo() != "" {
		var err error
		if g, err = h.anew(ctx, g); err != nil {
			return web.HomeRepos{}, err
		} else if g == nil {
			return web.HomeRepos{}, context.Canceled
		}
	}
	if g == nil || g.Repo() != "" {
		return last, nil // the sign-in lists nothing any more
	}
	l, err := g.Repos(ctx)
	if errors.Is(err, managed.ErrNotAsked) {
		return web.HomeRepos{}, web.ErrNotAsked
	} else if err != nil {
		return web.HomeRepos{}, g.Explain(err)
	}
	repos := web.HomeRepos{All: l.All}
	for _, r := range l.Repos {
		repos.Repos = append(repos.Repos, web.HomeRepo(r))
	}
	h.mu.Lock()
	h.repos = repos
	h.mu.Unlock()
	return repos, nil
}

// signOut is the student's own, and says what came of it.
func (h *homeSignIn) signOut(ctx context.Context) error {
	select {
	case <-h.leave("", false).done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// leave signs out of GitHub, unless that is under way already. Home says so
// once it is done. why goes on from "Gitbox signed out of GitHub at 14:32".
func (h *homeSignIn) leave(why string, hurry bool) *leaving {
	h.mu.Lock()
	defer h.mu.Unlock()
	if l := h.leaving; l != nil {
		if hurry {
			l.hurry()
		}
		return l
	}
	l := &leaving{done: make(chan struct{})}
	var ctx context.Context
	ctx, l.hurry = context.WithCancel(context.Background())
	if hurry {
		l.hurry()
	}
	g := h.g
	h.leaving = l
	go func() {
		defer close(l.done)
		defer l.hurry()
		var r *courier.Revoked
		var grant *auth.Grant
		if g != nil {
			r, grant = revoke(ctx, g)
		}
		h.mu.Lock()
		h.leaving, h.repos = nil, web.HomeRepos{}
		h.mu.Unlock()
		if grant != nil {
			_, left := r.Result.Report(r.Why, grant.Kind, grant.Expires)
			h.home.SignedOut(signedOutWords(why, left))
		}
	}()
	return l
}

// happened runs on the thread that Windows waits for.
func (h *homeSignIn) happened(e winsys.Event) {
	h.mu.Lock()
	s := h.s
	h.mu.Unlock()
	if s != nil {
		s.happened(e)
		return
	}
	switch e {
	case winsys.Locked:
		h.leave(whyLocked, false)
	case winsys.Sleeping:
		h.leave(whySleep, true).wait(hurried)
	case winsys.Awake:
		h.leave(whySleep, false)
	case winsys.Ending:
		h.leave(whyEnding, true).wait(hurried)
		h.stop()
		select {
		case <-h.closed:
		case <-time.After(closingTime):
		}
	}
}

// give has the project of s have the sign-in. With look it is one that GitHub
// may not show; then the sign-in stays here, for another one.
func (h *homeSignIn) give(ctx context.Context, s *managedSession, repo string, look bool) (*managed.GitHub, error) {
	g := h.mine()
	if had := g.Repo(); had != "" && !strings.EqualFold(had, repo) {
		// It was for a project that did not open, and is for no other.
		if g.Grant() != nil {
			s.again = onlyFor(had)
		}
		revoke(context.Background(), g)
		g.Close()
		g = h.fresh()
	}
	if g.Repo() != "" {
		g.Hand(func() { s.takes(g, repo) })
	} else if err := g.Bind(ctx, repo, look, func() { s.takes(g, repo) }); err != nil {
		if look || ctx.Err() != nil {
			return nil, g.ExplainFor(repo, err)
		}
		// A project that is on this PC opens all the same.
		revoke(context.Background(), g)
		g.Close()
		g = h.fresh()
		if err := g.Bind(ctx, repo, false, func() { s.takes(g, repo) }); err != nil {
			return nil, err
		}
	}
	h.mu.Lock()
	h.g = nil
	h.mu.Unlock()
	return g, nil
}

// watchFor has s hear what Windows says, instead of Home.
func (h *homeSignIn) watchFor(s *managedSession) {
	h.mu.Lock()
	h.s = s
	h.mu.Unlock()
	s.unwatch = h.unwatch
}

// back takes over again what s had, which did not open.
func (h *homeSignIn) back(s *managedSession) {
	s.mu.Lock()
	g, away := s.github, s.away
	s.github = nil
	s.mu.Unlock()
	if g != nil {
		g.Hand(func() { h.takes(g) })
	}
	h.mu.Lock()
	h.s = nil
	if g != nil {
		h.g = g
	}
	g = h.g
	h.mu.Unlock()
	who := ""
	if grant := g.Grant(); grant != nil {
		who = grant.Who.Login
	}
	h.home.SignedIn(who)
	if away != "" {
		h.leave(away, false)
	}
}

// end is the end of Home. If a project has the sign-in it is over already.
func (h *homeSignIn) end() {
	if h.idle != nil {
		h.idle()
	}
	h.mu.Lock()
	l, g := h.leaving, h.g
	h.mu.Unlock()
	if l != nil {
		<-l.done
	}
	if g != nil {
		if r, grant := revoke(context.Background(), g); grant != nil {
			line, _ := r.Result.Report(r.Why, grant.Kind, grant.Expires)
			sayf(h.env.Stderr, "gitbox: signed out on this PC; %s\n", textsafe.Line(line, textsafe.MaxText))
		}
		g.Close()
	}
	close(h.closed)
	if h.unwatch != nil {
		h.unwatch()
	}
}

// revoke has GitHub take the sign-in of g back, if there is one. Gitbox's own
// copy is gone in every case. The end of hurry leaves it little time.
func revoke(hurry context.Context, g *managed.GitHub) (*courier.Revoked, *auth.Grant) {
	ctx, cancel := context.WithTimeout(context.Background(), signOutLimit)
	defer cancel()
	defer soon(hurry, cancel)()
	r, grant, err := g.SignOut(ctx)
	if grant != nil && err != nil {
		r = &courier.Revoked{Result: auth.RevokeNotDone, Why: err.Error()}
	}
	return r, grant
}

// signedOutWords is what the page says after a sign-out. left is what GitHub
// has not confirmed.
func signedOutWords(why, left string) string {
	said := "Gitbox signed out of GitHub at " + time.Now().Format("15:04") + why + "."
	if left != "" {
		said += " Nobody can use the sign-in on this PC any more, but GitHub has not confirmed the end of it."
	}
	return said
}

func endedElsewhere() string {
	return "You were signed out of GitHub, noticed at " + time.Now().Format("15:04") + ": when you end Gitbox on one computer, GitHub signs you out of it on all of them."
}
