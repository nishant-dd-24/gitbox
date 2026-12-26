package managed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// GitHub is a session's way to GitHub. The courier that holds the sign-in
// is started when it is first needed and ends with the session.
type GitHub struct {
	// Start starts a courier.
	Start func() (*courier.Client, error)
	// Settings are for the courier. Without a repository somebody can sign
	// in and see the names of theirs, and Bind chooses one.
	Settings courier.Settings
	// App is the GitHub App's short name, "" when it is not known.
	App string
	// Show gets the code to type on GitHub, and nil when it is over.
	Show func(*courier.Code)
	// Signed hears of each sign-in that worked.
	Signed func(*auth.Grant)
	// Ended hears that GitHub no longer accepts the sign-in, which is gone
	// here by then. The user can sign in again.
	Ended func()
	// Log hears what the courier writes into the log.
	Log func(string)
	// Notice hears what the user should know; Progress how many bytes of
	// a download have come. Both may be nil.
	Notice   func(string)
	Progress func(int64)

	mu    sync.Mutex // one operation at a time
	state sync.Mutex // for the rest
	c     *courier.Client
	grant *auth.Grant
	over  bool
	// yield ends the backup that is under way, later the sign-in that is,
	// and op whatever the user wants of GitHub; each is nil without one.
	yield, later, op context.CancelCauseFunc
	away             int // more than 0 while the session signs out
	// first, if set, runs after each sign-in, before Signed.
	first func()
}

var (
	// ErrNotAsked: something else goes before the list of projects.
	ErrNotAsked = errors.New("GitHub was not asked for the projects")
	// errYield: the user wants something of GitHub, which goes first.
	errYield = errors.New("the backup made way for something else")
	// ErrLater: the user does not want to sign in now.
	ErrLater = errors.New("nobody signed in to GitHub")
	// ErrAway: the session signs out, so nothing new begins.
	ErrAway = errors.New("Gitbox is signing out of GitHub")
)

// Grant is the sign-in that the session has, or nil.
func (g *GitHub) Grant() *auth.Grant {
	g.state.Lock()
	defer g.state.Unlock()
	if g.c == nil || !g.c.Alive() {
		return nil
	}
	return g.grant
}

// nearEnd is how long before a sign-in runs out it is not used any more.
const nearEnd = time.Minute

// client is the running courier, or a new one.
func (g *GitHub) client(ctx context.Context) (*courier.Client, error) {
	g.state.Lock()
	defer g.state.Unlock()
	if g.over {
		return nil, ErrEnded
	}
	if g.c != nil && g.grant != nil && !g.grant.Expires.IsZero() && time.Until(g.grant.Expires) < nearEnd {
		g.c.Close()
	}
	if g.c != nil && g.c.Alive() {
		return g.c, nil
	}
	g.c, g.grant = nil, nil
	c, err := g.Start()
	if err != nil {
		return nil, err
	}
	c.Log = g.Log
	if err := c.Open(ctx, g.Settings); err != nil {
		c.Close()
		return nil, err
	}
	g.c = c
	return c, nil
}

// signIn is the running courier with a sign-in, which the user makes now
// if there is none.
func (g *GitHub) signIn(ctx context.Context) (*courier.Client, error) {
	c, err := g.client(ctx)
	if err != nil || g.Grant() != nil {
		return c, err
	}
	if g.Show != nil {
		defer g.Show(nil)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	g.set(&g.later, cancel)
	defer g.set(&g.later, nil)
	g.state.Lock()
	away := g.away > 0 // since begin
	g.state.Unlock()
	if away {
		return nil, ErrAway
	}
	grant, err := c.SignIn(ctx, func(code courier.Code) {
		if g.Show != nil {
			g.Show(&code)
		}
	})
	if err != nil {
		return nil, err
	}
	g.state.Lock()
	g.grant = grant
	g.state.Unlock()
	if g.first != nil {
		g.first()
	}
	if g.Signed != nil {
		g.Signed(grant)
	}
	return c, nil
}

func (g *GitHub) set(f *context.CancelCauseFunc, to context.CancelCauseFunc) {
	g.state.Lock()
	*f = to
	g.state.Unlock()
}

func (g *GitHub) call(f *context.CancelCauseFunc, why error) {
	g.state.Lock()
	defer g.state.Unlock()
	if *f != nil {
		(*f)(why)
	}
}

// Later ends a sign-in that waits for the user: they do not want to now.
func (g *GitHub) Later() { g.call(&g.later, ErrLater) }

// quietly runs do with the sign-in that there is, and does not ask for
// one. It ends as soon as the user wants something of GitHub, if give is
// set, and does not begin while they do.
func (g *GitHub) quietly(ctx context.Context, give bool, do func(ctx context.Context, c *courier.Client, who auth.Account) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	if !give {
		if !g.hold(ctx) {
			return ctx.Err()
		}
	} else if !g.mu.TryLock() {
		return errYield
	} else {
		g.set(&g.yield, cancel)
		defer g.set(&g.yield, nil)
	}
	defer g.mu.Unlock()
	grant := g.Grant()
	if grant == nil {
		return ErrLater
	}
	if grant.Who.ID <= 0 {
		return errors.New("GitHub did not say whose sign-in it is: " + grant.WhoProblem)
	}
	c, err := g.client(ctx)
	if err != nil {
		return err
	}
	if g.Grant() == nil { // it ran out just now
		return ErrLater
	}
	if err = do(ctx, c, grant.Who); g.ended(err) {
		return ErrLater
	}
	if err != nil && errors.Is(context.Cause(ctx), errYield) {
		return errYield
	}
	return err
}

// ended is whether err says that GitHub no longer accepts the sign-in. It
// is then forgotten here too.
func (g *GitHub) ended(err error) bool {
	if !courier.IsProblem(err, courier.SignedOut) {
		return false
	}
	g.drop()
	if g.Ended != nil {
		g.Ended()
	}
	return true
}

// SignIn has the user sign in, if they are not.
func (g *GitHub) SignIn(ctx context.Context) (*auth.Grant, error) {
	ctx, done, err := g.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	if _, err := g.signIn(ctx); err != nil {
		return nil, err
	}
	return g.Grant(), nil
}

// Repo is the project that this is for, OWNER/REPO, or "" before one is
// chosen.
func (g *GitHub) Repo() string {
	g.state.Lock()
	defer g.state.Unlock()
	if g.Settings.Repo == "" {
		return ""
	}
	return g.Settings.Owner + "/" + g.Settings.Repo
}

// Repos are the projects that the account can open with Gitbox, asked for
// before one is chosen. It makes way for whatever the user wants of GitHub.
func (g *GitHub) Repos(ctx context.Context) (l *courier.Listed, err error) {
	err = g.quietly(ctx, true, func(ctx context.Context, c *courier.Client, _ auth.Account) error {
		l, err = c.List(ctx)
		return err
	})
	if errors.Is(err, errYield) || errors.Is(err, ErrLater) {
		return nil, ErrNotAsked // the page has something else to show
	}
	return l, err
}

// Bind chooses the project, once and for good: the sign-in, if there is one,
// is good for no other from now on. With look GitHub is asked first whether
// it shows that project to the account; if not, nothing is chosen. taken runs
// once it is, before anything else is asked of GitHub.
func (g *GitHub) Bind(ctx context.Context, repo string, look bool, taken func()) error {
	owner, name, _ := strings.Cut(repo, "/")
	ctx, done, err := g.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if g.Repo() != "" {
		return errors.New("this sign-in is for " + g.Repo() + " only")
	}
	grant := g.Grant()
	if grant != nil {
		c, err := g.client(ctx)
		if err != nil {
			return err
		}
		if g.Grant() != nil { // it has not run out just now
			if grant, err = c.Bind(ctx, courier.Binding{Owner: owner, Repo: name, Look: look}); err != nil {
				g.ended(err)
				return err
			}
		} else {
			grant = nil
		}
	}
	if grant == nil {
		g.drop() // a courier without a project
	}
	g.state.Lock()
	g.Settings.Owner, g.Settings.Repo = owner, name
	if grant != nil {
		g.grant = grant
	}
	g.state.Unlock()
	taken()
	return nil
}

// Hand has f run while nothing is under way with GitHub, so that Show, Signed
// and the others can change hands.
func (g *GitHub) Hand(f func()) {
	g.call(&g.yield, errYield)
	g.mu.Lock()
	defer g.mu.Unlock()
	f()
}

// begin waits for the turn of something that the user wants of GitHub.
// done ends it.
func (g *GitHub) begin(ctx context.Context) (_ context.Context, done func(), err error) {
	g.call(&g.yield, errYield)
	g.mu.Lock()
	ctx, cancel := context.WithCancelCause(ctx)
	g.state.Lock()
	defer g.state.Unlock()
	if g.away > 0 {
		cancel(nil)
		g.mu.Unlock()
		return nil, nil, ErrAway
	}
	g.op = cancel
	return ctx, func() {
		g.set(&g.op, nil)
		cancel(nil)
		g.mu.Unlock()
	}, nil
}

// hold waits for the turn of the session itself, but not after the end of
// ctx.
func (g *GitHub) hold(ctx context.Context) bool {
	for !g.mu.TryLock() {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(10 * time.Millisecond):
		}
	}
	return true
}

// with runs do, which asks GitHub for something. Only when GitHub does
// not show it to everyone does the user have to sign in.
func (g *GitHub) with(ctx context.Context, signedIn bool, do func(ctx context.Context, c *courier.Client) error) (err error) {
	ctx, done, err := g.begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if errors.Is(context.Cause(ctx), ErrAway) && err != nil {
			err = ErrAway
		}
		done()
	}()
	if !signedIn {
		c, err := g.client(ctx)
		if err != nil {
			return err
		}
		if err := do(ctx, c); !g.ended(err) && !courier.IsProblem(err, courier.NoSignIn) {
			return err
		}
	}
	for again := true; ; again = false {
		c, err := g.signIn(ctx)
		if err != nil {
			return err
		}
		if err = do(ctx, c); !g.ended(err) || !again {
			return err
		}
	}
}

// Away keeps the user from beginning anything with GitHub, and ends a
// sign-in that waits for them, until back is called. The backup goes on.
func (g *GitHub) Away() (back func()) {
	g.state.Lock()
	g.away++
	g.state.Unlock()
	g.Later()
	return func() {
		g.state.Lock()
		g.away--
		g.state.Unlock()
	}
}

// SignOut has GitHub take the sign-in back, and ends the courier with
// whatever it is doing. The user can sign in again later. It returns nil
// if nobody was signed in. At the end of ctx it has only ended the
// courier, so that nobody has the sign-in any more.
func (g *GitHub) SignOut(ctx context.Context) (*courier.Revoked, *auth.Grant, error) {
	defer g.Away()()
	g.call(&g.yield, errYield)
	g.call(&g.op, ErrAway)
	held := g.hold(ctx)
	if held {
		defer g.mu.Unlock()
	}
	grant := g.Grant()
	defer g.drop()
	if grant == nil {
		return nil, nil, nil
	}
	if !held {
		return nil, grant, ctx.Err()
	}
	r, err := g.c.Revoke(ctx)
	return r, grant, err
}

// drop ends the courier that there is.
func (g *GitHub) drop() {
	g.state.Lock()
	defer g.state.Unlock()
	if g.c != nil {
		g.c.Close()
	}
	g.c, g.grant = nil, nil
}

// Close ends the courier, and with it an operation that is under way.
func (g *GitHub) Close() error {
	g.state.Lock()
	defer g.state.Unlock()
	g.over = true
	if g.c == nil {
		return nil
	}
	return g.c.Close()
}

// idle waits until no operation is under way, but not longer than limit.
func (g *GitHub) idle(limit time.Duration) {
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if g.mu.TryLock() {
			g.mu.Unlock()
			return
		}
	}
}

// notice says something once, where somebody listens.
func (g *GitHub) notice(format string, args ...any) {
	if g.Notice != nil {
		g.Notice(fmt.Sprintf(format, args...))
	}
}

const (
	fetchService = "git-upload-pack"
	pushService  = "git-receive-pack"
	tracking     = "refs/remotes/origin/"
	// recoveryBranches are not brought here (D-052, and backups).
	recoveryBranches = "refs/heads/gitbox/recovery/"
)

// Fetch brings GitHub's branches into refs/remotes/origin, and takes away
// those that are gone from GitHub. Nothing else changes: tags are left
// alone, as are the project's files and its own branches. It returns the
// name of GitHub's default branch, "" when there is none.
func (p *Project) Fetch(ctx context.Context, g *GitHub) (string, error) {
	head := ""
	err := g.with(ctx, false, func(ctx context.Context, c *courier.Client) (err error) {
		head, err = p.fetch(ctx, g, c, nil)
		return err
	})
	return head, err
}

// fetch does it. One that nobody asked for has a hold: it says nothing, and
// waits with hold until no command changes the project, as Git's lock files
// would stop that one.
func (p *Project) fetch(ctx context.Context, g *GitHub, c *courier.Client, hold func(context.Context) (func(), error)) (string, error) {
	progress := g.Progress
	if hold != nil {
		progress = nil
	}
	there, err := listRefs(ctx, c, fetchService)
	if err != nil {
		return "", err
	}
	have, err := p.tracked(ctx)
	if err != nil {
		return "", err
	}
	want, cannot := map[string]string{}, []string(nil)
	seen := map[string]string{} // names that Windows takes for the same
	for name := range have {
		if there.refs["refs/heads/"+strings.TrimPrefix(name, tracking)] != "" {
			seen[winsys.UpperName(name)] = name
		}
	}
	for _, name := range there.order {
		branch, ok := strings.CutPrefix(name, "refs/heads/")
		if !ok || !gitop.ValidRefName(branch) || strings.HasPrefix(name, recoveryBranches) {
			continue // a backup is somebody's half-finished work, not the project's
		}
		mine := tracking + branch
		if other, ok := seen[winsys.UpperName(mine)]; !holds(branch) || ok && other != mine {
			cannot = append(cannot, branch)
			continue
		}
		seen[winsys.UpperName(mine)] = mine
		want[mine] = there.refs[name]
	}
	if len(cannot) > 0 && hold == nil {
		g.notice("Windows cannot hold these branches of GitHub's beside the others, so they are left out: %s", some(cannot))
	}

	var lines, tips, gone, moved []string
	for _, mine := range slices.Sorted(mapKeys(want)) {
		if have[mine] == want[mine] {
			continue
		}
		moved = append(moved, "update "+mine+"\x00"+want[mine]+"\x00"+orZero(have[mine])+"\x00")
		tips = append(tips, want[mine])
		lines = append(lines, want[mine]+" refs/heads/"+strings.TrimPrefix(mine, tracking))
	}
	for _, name := range slices.Sorted(mapKeys(have)) {
		if want[name] == "" {
			gone = append(gone, "delete "+name+"\x00"+have[name]+"\x00")
		}
	}
	if len(lines) > 0 {
		if _, _, err := p.relay(ctx, c, fetchService, there, lines, progress,
			"fetch-pack", "--stateless-rpc", "--stdin", "--thin", "--no-progress", "https://github.com/"+p.Repo+".git"); err != nil {
			return "", err
		}
		// As git fetch does: every commit, folder and file that these
		// branches need is here, before anything points to them.
		if _, err := p.feed(ctx, strings.Join(tips, "\n")+"\n", transferLimit, "rev-list", "--objects", "--stdin", "--not", "--all", "--quiet"); err != nil {
			return "", fmt.Errorf("the download is not complete: %w", err)
		}
	}
	if hold != nil && len(gone)+len(moved) > 0 {
		release, err := hold(ctx)
		if err != nil {
			return "", err
		}
		defer release()
	}
	// A new branch a/b cannot stand beside one a that is gone.
	for _, change := range [][]string{gone, moved} {
		if len(change) == 0 {
			continue
		}
		if _, err := p.feed(ctx, "start\x00"+strings.Join(change, "")+"prepare\x00commit\x00", time.Minute, "update-ref", "-z", "--stdin", "-m", "gitbox: fetch"); err != nil {
			return "", err
		}
	}
	head, ok := strings.CutPrefix(there.head, "refs/heads/")
	if !ok || want[tracking+head] == "" {
		return "", nil
	}
	if _, err := p.query(ctx, "symbolic-ref", tracking+"HEAD", tracking+head); err != nil {
		return "", err
	}
	return head, nil
}

// tracked are the branches of GitHub's as they were last seen.
func (p *Project) tracked(ctx context.Context) (map[string]string, error) {
	out, err := p.query(ctx, "for-each-ref", "--format=%(refname)%00%(objectname)%00%(symref)", tracking)
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if f := strings.Split(l, "\x00"); len(f) == 3 && f[2] == "" {
			refs[f[0]] = f[1]
		}
	}
	return refs, nil
}

// push uploads a branch to the same name on GitHub. It is never forced: a
// branch with newer work there is refused. With a lease it replaces
// GitHub's branch, if that is still what the user saw.
func (p *Project) push(ctx context.Context, g *GitHub, req *gitop.Request) (*gitop.Moved, error) {
	var m *gitop.Moved
	err := g.with(ctx, true, func(ctx context.Context, c *courier.Client) (err error) {
		m, err = p.pushTo(ctx, c, req)
		return err
	})
	return m, err
}

func (p *Project) pushTo(ctx context.Context, c *courier.Client, req *gitop.Request) (*gitop.Moved, error) {
	name := "refs/heads/" + req.Branch
	id, err := p.commit(ctx, name)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, &gitop.Error{Kind: gitop.ErrBadRevision}
	}
	if req.Lease != "" {
		// The plan was made against GitHub's branch as last fetched.
		if seen, err := p.commit(ctx, tracking+req.Branch); err != nil {
			return nil, err
		} else if seen != req.Lease {
			return nil, &gitop.Error{Kind: gitop.ErrRejected, Detail: "GitHub's branch changed since the plan"}
		}
		// Keep what is about to leave GitHub's branch, before it leaves.
		if _, err := p.query(ctx, "update-ref", gitop.ReplacedRef(req.Branch, req.Lease), req.Lease); err != nil {
			return nil, err
		}
	}
	there, err := listRefs(ctx, c, pushService)
	if err != nil {
		return nil, err
	}
	old := there.refs[name]
	spec := name + ":" + name
	switch {
	case req.Lease != "" && old != req.Lease:
		return nil, &gitop.Error{Kind: gitop.ErrRejected, Detail: "GitHub's branch changed since the plan"}
	case req.Lease != "":
		spec = "+" + spec
	case old != "" && old != id && !p.ancestor(ctx, old, id):
		return nil, &gitop.Error{Kind: gitop.ErrRejected, Detail: "GitHub's " + req.Branch + " has work that is not here"}
	}
	if old != id {
		out, said, err := p.relay(ctx, c, pushService, there, []string{spec}, nil,
			"send-pack", "--stateless-rpc", "--helper-status", "--thin", "--no-progress", "--stdin", "https://github.com/"+p.Repo+".git")
		if err := uploaded(out, said, name, err); err != nil {
			return nil, err
		}
	}
	if _, err := p.query(ctx, "update-ref", tracking+req.Branch, id); err != nil {
		return nil, err
	}
	// A first upload sets where the branch is tracked, as push -u would.
	if _, err := p.query(ctx, "config", "--get", "branch."+req.Branch+".merge"); err != nil {
		for _, kv := range [][2]string{{"remote", "origin"}, {"merge", name}} {
			if _, err := p.query(ctx, "config", "branch."+req.Branch+"."+kv[0], kv[1]); err != nil {
				return nil, err
			}
		}
	}
	return &gitop.Moved{Branch: req.Branch, Old: old, New: id}, nil
}

// uploaded reads what send-pack says about ref: "ok REF" or "error REF
// WHY". said is what GitHub and Git said on the side.
func uploaded(out, said, ref string, err error) error {
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if l == "ok "+ref {
			return nil
		}
		why, ok := strings.CutPrefix(l, "error "+ref)
		if !ok {
			continue
		}
		why = strings.TrimSpace(why)
		switch {
		case gitop.Protected(why) || gitop.Protected(said):
			return &gitop.Error{Kind: gitop.ErrProtected, Detail: strings.TrimSpace(why + "\n" + said)}
		case strings.Contains(why, "non-fast") || strings.Contains(why, "fetch first") || strings.Contains(why, "stale info") || strings.Contains(why, "failed to update ref") || strings.Contains(why, "cannot lock ref") || strings.Contains(why, "incorrect old value"):
			return &gitop.Error{Kind: gitop.ErrRejected, Detail: why}
		}
		return &gitop.Error{Kind: gitop.ErrGitFailed, Detail: "GitHub refused the upload: " + strings.TrimSpace(why+"\n"+said)}
	}
	if err != nil {
		return err
	}
	return &gitop.Error{Kind: gitop.ErrGitFailed, Detail: "unexpected git send-pack output"}
}

// commit is the id of a commit, or "" when there is none of that name.
func (p *Project) commit(ctx context.Context, rev string) (string, error) {
	out, err := p.query(ctx, "for-each-ref", "--format=%(objectname)", rev)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(out)
	if id != "" && !gitop.ValidID(id) {
		return "", errors.New("git for-each-ref gave an unexpected answer")
	}
	return id, nil
}

// ancestor is whether old is in the history of id. One that is not here
// is not.
func (p *Project) ancestor(ctx context.Context, old, id string) bool {
	_, err := p.query(ctx, "merge-base", "--is-ancestor", old, id)
	return err == nil
}

// network carries out the part of req that needs GitHub. done is false
// when its local half remains, which is an ordinary request.
func (r *Runner) network(ctx context.Context, req *gitop.Request) (out []byte, done bool, err error) {
	if r.GitHub == nil {
		return nil, false, ErrNetwork
	}
	res := &gitop.Result{Version: gitop.Version}
	switch req.Op {
	case gitop.OpFetch, gitop.OpPull:
		if _, err := r.Project.Fetch(ctx, r.GitHub); err != nil {
			return nil, false, r.GitHub.Explain(err)
		}
		return nil, false, nil
	case gitop.OpPush:
		res.Moved, err = r.Project.push(ctx, r.GitHub, req)
		var ge *gitop.Error
		if errors.As(err, &ge) {
			res.Error, err = ge, nil
		}
		if err != nil {
			return nil, false, r.GitHub.Explain(err)
		}
		out, err = json.Marshal(res)
		return out, true, err
	}
	return nil, false, fmt.Errorf("%s is not an operation on GitHub", req.Op)
}

func mapKeys(m map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

func orZero(id string) string {
	if id == "" {
		return strings.Repeat("0", 40)
	}
	return id
}

// NetworkError is why GitHub was not asked or did not do it, in words for
// the user (app.Explained).
type NetworkError struct {
	Repo  string
	Err   error
	App   string      // the GitHub App's short name, if it is known
	Grant *auth.Grant // the sign-in at that time, nil without one
}

func (e *NetworkError) Error() string { return e.Err.Error() }
func (e *NetworkError) Unwrap() error { return e.Err }

// SignIn is whether the sign-in is what did not work.
func (e *NetworkError) SignIn() bool {
	for _, k := range []string{courier.Denied, courier.Expired, courier.NoClient, courier.NoSignIn, courier.SignedOut} {
		if courier.IsProblem(e.Err, k) {
			return true
		}
	}
	return errors.Is(e.Err, courier.ErrGone) || errors.Is(e.Err, ErrLater) || errors.Is(e.Err, ErrAway)
}

// Plain is what happened, what it means for the user's work, and what they
// can do.
func (e *NetworkError) Plain() (what, safe, next string) {
	safe = "Nothing was uploaded, and your files are as they were."
	switch {
	case courier.IsProblem(e.Err, courier.Denied):
		return "The sign-in was refused on GitHub.", safe, "Try again, and choose Authorize on GitHub's page."
	case courier.IsProblem(e.Err, courier.Expired):
		return "The code was not typed on GitHub in time.", safe, "Try again for a new code. It works for 15 minutes."
	case errors.Is(e.Err, ErrLater), courier.IsProblem(e.Err, courier.NoSignIn):
		return "This needs a sign-in to GitHub.", safe, "Try again, and type the code on GitHub's page."
	case errors.Is(e.Err, ErrAway):
		return "Gitbox has just signed out of GitHub.", safe, "Sign in again, then try once more."
	case courier.IsProblem(e.Err, courier.NoClient):
		return "Gitbox is not set up to sign in to GitHub on this PC.", safe,
			"Whoever installed Gitbox has to put the client ID of a GitHub app into its configuration (auth.client_id)."
	case errors.Is(e.Err, courier.ErrGone):
		return "The part of Gitbox that holds your GitHub sign-in has stopped, and the sign-in is gone with it.", safe, "Try again; you sign in once more."
	case courier.IsProblem(e.Err, courier.SignedOut):
		return "GitHub no longer accepts your sign-in.", safe, "Sign in again, then try once more."
	case courier.IsProblem(e.Err, courier.Offline):
		return "Gitbox cannot reach GitHub.", safe, "Check the internet connection, then try again."
	case e.shutOut() == noAccess:
		return "GitHub does not show " + e.Repo + " to Gitbox.", safe,
			"Check the name first. If it is right, " + e.owner() + " has to let you and Gitbox in. Send them this message."
	case e.shutOut() == noWriting:
		return "You can see " + e.Repo + ", but you cannot change it yet.", safe,
			"Its owner, " + e.owner() + ", has to allow it. Send them this message."
	case e.shutOut() == noApp:
		return "GitHub does not let Gitbox upload to " + e.Repo + " yet.", safe,
			"Its owner, " + e.owner() + ", has to allow it. Send them this message."
	case e.shutOut() == ownProject:
		return "GitHub does not let Gitbox into " + e.Repo + " yet.", safe,
			"It is on your own account, so you can allow it. If the name is right, " + e.allow() + " Then try again."
	case courier.IsProblem(e.Err, courier.Refused):
		return "That was not accepted for " + e.Repo + ".", safe, "Try again. If it happens again, show the details to somebody who can help."
	}
	return "Gitbox could not finish that with GitHub.", safe, "Try again. If it happens again, report it with the details."
}

// Why GitHub keeps somebody out who is signed in.
type shutOut int

const (
	letIn      shutOut = iota
	noAccess           // GitHub shows no such project
	noWriting          // the app is allowed there, and the account may only read
	noApp              // the project can be seen; the app, or the account, is not allowed
	ownProject         // the same or noAccess, in a project of the account's own
)

// shutOut tells the reasons apart, as far as GitHub does: whether a project
// does not exist or is hidden, it says to nobody.
func (e *NetworkError) shutOut() shutOut {
	unseen, readOnly := courier.IsProblem(e.Err, courier.Unseen), courier.IsProblem(e.Err, courier.ReadOnly)
	switch g := e.Grant; {
	case !unseen && !readOnly:
		return letIn
	case g != nil && strings.EqualFold(g.Who.Login, e.owner()):
		return ownProject
	case unseen:
		return noAccess
	case g != nil && g.Reach != nil && g.Reach.Includes:
		return noWriting
	}
	return noApp
}

func (e *NetworkError) owner() string {
	owner, _, _ := strings.Cut(e.Repo, "/")
	return owner
}

// allow is what an owner does so that Gitbox's app may work on a project.
func (e *NetworkError) allow() string {
	if e.App != "" {
		return "open https://github.com/apps/" + e.App + "/installations/new and choose the project."
	}
	return "on github.com, open Settings, then Applications, choose the app that Gitbox uses, and add the project."
}

// Ask is the message for the project's owner, "" when nobody has to be asked.
func (e *NetworkError) Ask() string {
	me := "my account"
	if e.Grant != nil && e.Grant.Who.Login != "" {
		me = "my account, " + e.Grant.Who.Login
	}
	begin := "Hello, I want to work on " + e.Repo + " with Gitbox, "
	invite := "In the project on github.com, open Settings, then Collaborators, and add " + me + ". If I am there already, give me the role Write."
	switch e.shutOut() {
	case noWriting:
		return begin + "and I can see it but not upload to it. Could you please change that?\n\n" + invite + "\n\nThank you!"
	case noAccess, noApp:
		how := "and GitHub does not let me in yet."
		if e.shutOut() == noApp {
			how = "and GitHub does not let me upload yet."
		}
		return begin + how + " Could you please do two things?\n\n1. " + invite + "\n2. Allow Gitbox for the project: " + e.allow() + "\n\nThank you!"
	}
	return ""
}

// Explain puts err into words, but for those that have some.
func (g *GitHub) Explain(err error) error {
	var said interface {
		Plain() (string, string, string)
	}
	if err == nil || errors.As(err, &said) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrEnded) {
		return err
	}
	return g.ExplainFor(g.Repo(), err)
}

// ExplainFor is Explain for a project that is not chosen yet.
func (g *GitHub) ExplainFor(repo string, err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	return &NetworkError{Repo: repo, Err: err, App: g.App, Grant: g.Grant()}
}
