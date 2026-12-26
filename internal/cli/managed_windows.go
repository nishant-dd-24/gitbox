package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/managed"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
	"github.com/nishant-dd-24/gitbox/internal/vstudio"
	"github.com/nishant-dd-24/gitbox/internal/web"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// managedFacts are what every interface says about a Managed session.
var managedFacts = []string{
	"Visual Studio, your build and everything else you run work outside any sandbox, as you.",
	"Your GitHub sign-in is held by a separate part of Gitbox, in memory only. It ends when this session does, and Gitbox then asks GitHub to take it back.",
	"Gitbox keeps the project's history in a private folder of its own and runs Git for you. The project's folder has no .git, so Visual Studio finds no repository there.",
	"Managed Mode does not isolate your programs: they can read and change your files, and the history that Gitbox keeps, like any program you run.",
}

// managedSession is one Managed Mode session (D-086) as the commands and
// interfaces use it.
type managedSession struct {
	*managed.Session
	env     Env // Stderr is says
	says    *movable
	history *activity.Log // nil when it could not be opened, which was said
	unwatch func()        // ends watching Windows; may be nil
	quit    func()        // stops the interface when Windows ends the session; may be nil
	closed  chan struct{} // closed when the interface has stopped
	home    *web.Home     // where the project was chosen on Home; may be nil
	from    *homeSignIn   // the sign-in there; nil without home
	again   string        // why the student has to sign in once more; may be ""
	github  *managed.GitHub
	repo    string        // OWNER/REPO
	hold    chan struct{} // the backup waits until it is closed; nil if it need not
	arrived *web.Arrived  // what came of a first upload; nil without one
	canSign bool          // the configuration names a GitHub app
	last    sync.Once
	words   lastWords // once last is done
	open    bool      // an interface is open, not a single command
	backsUp bool      // while signed in, the work is backed up to GitHub
	hints   bool      // the interface cannot remove the project; the end says what can

	mu        sync.Mutex
	show      func(*courier.Code) // shows the code to type on GitHub; under mu
	account   *managed.Account    // whose name is on checkpoints; under mu
	backed    func()              // hears that the backup's state is another; under mu
	leaving   *leaving            // a sign-out that is under way; under mu
	why       string              // how the last sign-out came about; under mu
	gone      string              // the project is off this PC, in words; under mu
	away      string              // why to sign out as soon as the session begins; under mu
	signedOff string              // what came of the last sign-out and is not said yet; under mu

	rush  context.Context // ends when there is hardly any time left
	hurry context.CancelFunc
	idle  context.CancelFunc // ends the look for whether anybody is there; may be nil
}

// showOn has the codes for signing in to GitHub shown by f.
func (s *managedSession) showOn(f func(*courier.Code)) {
	s.mu.Lock()
	s.show = f
	s.mu.Unlock()
}

// startCourier starts the process that holds the GitHub sign-in. Tests
// replace it.
var startCourier = func() (*courier.Client, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	root, err := managed.Root()
	if err != nil {
		return nil, err
	}
	p, err := courier.Start(self, filepath.Join(filepath.Dir(root), "program"))
	if err != nil {
		return nil, err
	}
	return p.Client, nil
}

// gitHubOf is a way to GitHub as cfg says, for no project yet.
func gitHubOf(cfg *config.Config) *managed.GitHub {
	return &managed.GitHub{Start: startCourier, App: cfg.Auth.App,
		Settings: courier.Settings{ClientID: cfg.Auth.ClientID, Scopes: cfg.Auth.Scopes, Proxy: cfg.Network.UpstreamProxy}}
}

// connect gives the session its way to GitHub for repo; nobody is asked to
// sign in yet. With look, repo may be one that GitHub does not show, which is
// then the error if somebody is signed in already.
func (s *managedSession) connect(ctx context.Context, repo string, cfg *config.Config, look bool) error {
	id, err := workspace.ParseID(repo)
	if err != nil {
		return err
	}
	var g *managed.GitHub
	if s.from != nil {
		if g, err = s.from.give(ctx, s, repo, look); err != nil {
			return err
		}
	} else {
		g = gitHubOf(cfg)
		g.Settings.Owner, g.Settings.Repo = id.Owner, id.Repo
		s.takes(g, repo)
	}
	s.mu.Lock() // the watch may look at it
	s.github = g
	s.mu.Unlock()
	return nil
}

// takes has g speak to the session, which is for repo.
func (s *managedSession) takes(g *managed.GitHub, repo string) {
	s.repo = repo
	g.Show = func(c *courier.Code) {
		s.mu.Lock()
		show := s.show
		s.mu.Unlock()
		show(c)
	}
	g.Signed = func(gr *auth.Grant) { s.signedIn(repo, gr) }
	g.Ended = s.endedElsewhere
	g.Notice = func(m string) { sayf(s.env.Stderr, "gitbox: %s.\n", textsafe.Line(m, 500)) }
}

// showInTerminal is how a code is shown where no interface is open.
func (s *managedSession) showInTerminal(c *courier.Code) {
	if c != nil {
		if s.backsUp {
			sayf(s.env.Stderr, "%s\n", textsafe.Text(app.ExplainBackup(s.repo, visualStudioName), 2000, ""))
		}
		sayf(s.env.Stderr, "%s", (&auth.Code{UserCode: c.UserCode, VerificationURI: c.Address, Expires: c.Expires}).Describe())
	}
}

// signedIn tells what the sign-in is good for, and puts its name on the
// checkpoints from now on.
func (s *managedSession) signedIn(repo string, g *auth.Grant) {
	as := ""
	if g.Who.Login != "" {
		as = " as " + g.Who.Login
	}
	sayf(s.env.Stderr, "gitbox: signed in to GitHub%s. %s\n", as, textsafe.Line(g.Describe(repo), textsafe.MaxText))
	if g.Who.Login == "" {
		sayf(s.env.Stderr, "gitbox: GitHub did not say whose sign-in it is: %s\n", textsafe.Line(g.WhoProblem, 300))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	was := s.account
	s.why = ""
	s.account = &managed.Account{ID: g.Who.ID, Login: g.Who.Login, Name: g.Who.Name}
	if s.Session != nil {
		if err := s.Project.SetAccount(g.Who); err != nil {
			sayf(s.env.Stderr, "gitbox: the next session will ask you to sign in before it knows your name: %v\n", err)
		}
	}
	if was == nil || was.ID != s.account.ID {
		who := identityOf(s.account)
		sayf(s.env.Stderr, "gitbox: checkpoints are recorded as %s <%s>.\n", who.Name, who.Email)
	}
}

func identityOf(a *managed.Account) *gitop.Identity {
	if a == nil {
		return nil
	}
	id := &gitop.Identity{Name: a.Name, Email: auth.Account{ID: a.ID, Login: a.Login}.Address()}
	if id.Name == "" {
		id.Name = a.Login
	}
	if !id.Valid() {
		return nil
	}
	return id
}

// who is the name on checkpoints: the one in the variables that Git
// itself knows, or else that of the GitHub account. The Windows account's
// Git configuration is not asked: on a shared PC it can name somebody
// else.
func (s *managedSession) who() *gitop.Identity {
	if id := managedIdentity(); id != nil {
		return id
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return identityOf(s.account)
}

// movable is a writer that can be pointed elsewhere while it is in use:
// what a session reports goes to the terminal, and while an interface is
// open to its notes.
type movable struct {
	mu sync.Mutex
	w  io.Writer
}

func (m *movable) Write(b []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.w.Write(b)
}

func (m *movable) to(w io.Writer) {
	m.mu.Lock()
	m.w = w
	m.mu.Unlock()
}

// historyKey names the one activity history in a project's folder.
const historyKey = "project"

// findManaged is the project that opts names, by OWNER/REPO or by its
// folder. Its folder may be gone; opening it says so.
func findManaged(opts *Options, repo string, env Env) (*managed.Project, error) {
	root, err := managed.Root()
	if err != nil {
		return nil, err
	}
	managed.Tidy(root)
	all, bad, err := managed.List(root)
	if err != nil {
		return nil, err
	}
	for _, id := range bad {
		sayf(env.Stderr, "gitbox: the record of project %s cannot be read; it is left as it is, in %s.\n", id, filepath.Join(root, id))
	}
	if opts.TrustedPath != "" {
		path, err := filepath.Abs(opts.TrustedPath)
		if err != nil {
			return nil, err
		}
		for _, p := range all {
			if winsys.UpperName(p.Folder) == winsys.UpperName(path) {
				return p, nil
			}
		}
		return nil, fmt.Errorf("%s is not a project of Gitbox's; 'gitbox --list' shows those on this PC", path)
	}
	var found []*managed.Project
	for _, p := range all {
		if strings.EqualFold(p.Repo, repo) { // as GitHub compares them
			found = append(found, p)
		}
	}
	switch len(found) {
	case 0:
		return nil, &notHere{repo}
	case 1:
		return found[0], nil
	}
	// More than one student may have a copy on this PC.
	if live := slices.DeleteFunc(slices.Clone(found), func(p *managed.Project) bool { return p.CheckFolder() != nil }); len(live) == 1 {
		return live[0], nil
	}
	msg := fmt.Sprintf("%s is on this PC %d times; name the folder instead:", repo, len(found))
	for _, p := range found {
		msg += fmt.Sprintf("\n  %s  (since %s)", p.Folder, p.Created.Local().Format("2006-01-02 15:04"))
	}
	return nil, errors.New(msg)
}

// notHere: the repository has no project on this PC.
type notHere struct{ repo string }

func (n *notHere) Error() string {
	return fmt.Sprintf("%s is not on this PC; 'gitbox %s' downloads it, and 'gitbox --list' shows the projects that are here", n.repo, n.repo)
}

// download brings repo from GitHub to this PC. It asks where to, if
// somebody is there to answer.
func (s *managedSession) download(ctx context.Context, repo string, cfg *config.Config, env Env) (*managed.Project, error) {
	folder, err := freeFolder(repo)
	if err != nil {
		return nil, err
	}
	sayf(env.Stdout, "%s is not on this PC yet. Gitbox downloads it from GitHub into a new folder.\n", repo)
	if in, _ := terminalOf(env); in != nil {
		sayf(env.Stdout, "Folder, or Enter for this one [%s]: ", folder)
		line, err := bufio.NewReader(env.Stdin).ReadString('\n')
		if err != nil {
			select { // Ctrl-C, which is told a moment later
			case <-ctx.Done():
			case <-time.After(200 * time.Millisecond):
			}
			return nil, errors.New("nothing was downloaded")
		}
		if line = strings.Trim(strings.TrimSpace(line), `"`); line != "" {
			folder = line
		}
	}
	if folder, err = filepath.Abs(folder); err != nil {
		return nil, err
	}
	root, err := managed.Root()
	if err != nil {
		return nil, err
	}
	if err := s.connect(ctx, repo, cfg, true); err != nil {
		return nil, err
	}
	g := s.github
	// The sign-in comes first: the checkpoints need a name, and an upload
	// will need it anyway. Without a GitHub app what is public still comes.
	if cfg.Auth.ClientID != "" {
		if _, err := g.SignIn(ctx); err != nil {
			return nil, g.Explain(err)
		}
	}
	undo, err := makeParents(folder)
	if err != nil {
		return nil, err
	}
	if s.home != nil {
		g.Progress = s.home.Progress
	} else if in, out := terminalOf(env); in != nil {
		g.Progress = func(n int64) { fmt.Fprintf(out, "\r%.1f MB downloaded ", float64(n)/1e6) }
	}
	p, err := managed.Clone(ctx, root, repo, folder, g)
	if s.home != nil {
		s.home.Doing("Opening "+nameOf(repo)+".", false)
		g.Progress = nil
	} else if g.Progress != nil {
		fmt.Fprint(env.Stdout, "\r")
		g.Progress = nil
	}
	if p == nil {
		undo()
		return nil, err
	}
	if err != nil {
		return nil, &partly{fmt.Errorf("%s was downloaded, but not all of its files could be written: %w. 'gitbox %s' tries again", repo, err, repo)}
	}
	sayf(env.Stdout, "Downloaded into %s. Open the project in Visual Studio from there.\n", p.Folder)
	return p, nil
}

// partly is a failure after which something is there all the same.
type partly struct{ error }

func (p *partly) Unwrap() error { return p.error }

// makeParents makes the folders above folder that are missing. undo
// removes those again.
func makeParents(folder string) (undo func(), err error) {
	var made []string
	for d := filepath.Dir(folder); ; d = filepath.Dir(d) {
		if _, err := os.Lstat(d); err == nil || d == filepath.Dir(d) {
			break
		}
		made = append(made, d) // the innermost first
	}
	return func() {
		for _, d := range made {
			os.Remove(d) // only an empty one
		}
	}, os.MkdirAll(filepath.Dir(folder), 0o755)
}

// explained is err in the words it has for the user, on one line.
func explained(err error) error {
	var e app.Explained
	if !errors.As(err, &e) {
		return err
	}
	what, safe, next := e.Plain()
	return fmt.Errorf("%s %s %s (%s)", what, safe, next, textsafe.Line(e.Error(), 300))
}

// openManaged opens the project that opts names. On failure it has said
// why and returns the exit status. quit, which may be nil, is called when
// Windows signs out or shuts down, after the session has ended.
func openManaged(ctx context.Context, opts *Options, cfg *config.Config, env Env, quit func()) (*managedSession, int) {
	s, err := openProject(ctx, opts, cfg, env, quit, nil, nil)
	var some *partly
	switch {
	case err == nil:
		return s, -1
	case errors.Is(err, errNoCopies):
		sayf(env.Stderr, "gitbox: %s\n", err)
		return nil, ExitUsage
	case ctx.Err() != nil && !errors.As(err, &some):
		sayln(env.Stderr, cancelled)
		return nil, ExitFailure
	case errors.Is(err, managed.ErrInUse) && (opts.Command == CmdRun || opts.Command == CmdUI) && !opts.NoOpen && hasPage():
		// Its page may be in a tab that was closed (UX-44).
		if p, e := findManaged(opts, opts.Repo, env); e == nil {
			if base, _, e := runtimedir.Base(); e == nil && showPage(ctx, base, p.ID) == nil {
				sayf(env.Stdout, "%s is open already; its page is shown again.\n", p.Repo)
				env.seen()
				return nil, ExitOK
			}
		}
	}
	sayf(env.Stderr, "gitbox: %s\n", textsafe.Text(explained(err).Error(), 2000, "  "))
	return nil, ExitFailure
}

var errNoCopies = errors.New("recovery.enabled is false in the configuration; Managed Mode works on your only copy, so it does not run without recovery copies.")

// openProject is openManaged without words of its own. from, if it is not
// nil, is Home, where the project was chosen: it hears how far a download is,
// and the project takes over its sign-in. src, if it is not nil, is a folder
// that goes into opts.Repo, as a new project even if that one is here already;
// firstVersion has to follow.
func openProject(ctx context.Context, opts *Options, cfg *config.Config, env Env, quit func(), from *homeSignIn, src *managed.Source) (*managedSession, error) {
	fail := func(err error) (*managedSession, error) { return nil, err }
	if !cfg.Recovery.Enabled {
		return fail(errNoCopies)
	}
	every, err := time.ParseDuration(cfg.Recovery.SnapshotInterval)
	if err != nil {
		return fail(fmt.Errorf("recovery.snapshot_interval: %w", err))
	}
	ms := &managedSession{env: env, says: &movable{w: env.Stderr}, closed: make(chan struct{}),
		canSign: cfg.Auth.ClientID != "", backsUp: cfg.Recovery.BacksUp()}
	ms.env.Stderr = ms.says
	ms.show = ms.showInTerminal
	if from != nil {
		ms.from, ms.home = from, from.home
		ms.show = func(c *courier.Code) {
			code := codeOf(c)
			if code != nil {
				code.Why = ms.again
			}
			ms.home.ShowSignIn(code)
		}
	}
	ms.rush, ms.hurry = context.WithCancel(context.Background())
	ms.quit = quit
	ms.watch()
	// Whatever does not become a session takes the sign-in with it.
	begun := false
	defer func() {
		if !begun && from != nil {
			from.back(ms)
		} else if !begun {
			ms.signOut()
			if ms.unwatch != nil {
				ms.unwatch()
			}
		}
	}()
	var found *managed.Project
	if src != nil {
		ms.hold = make(chan struct{})
		found, err = ms.place(ctx, opts.Repo, src, cfg)
	} else {
		found, err = findManaged(opts, opts.Repo, env)
		if from != nil && err == nil && opts.Repo != "" && errors.Is(found.CheckFolder(), managed.ErrFolderGone) {
			err = &notHere{found.Repo} // chosen to be brought here again
		}
		var not *notHere
		if errors.As(err, &not) && (opts.Command == CmdRun || opts.Command == CmdUI) {
			found, err = ms.download(ctx, not.repo, cfg, env)
		}
	}
	if err != nil {
		return fail(err)
	}
	p, err := managed.Open(filepath.Dir(found.Dir()), found.ID)
	switch {
	case errors.Is(err, managed.ErrFolderGone), errors.Is(err, managed.ErrFolderReplaced):
		return fail(fmt.Errorf("%w. What Gitbox copied from it is still here: gitbox recover list %s", err, found.Repo))
	case err != nil:
		return fail(err)
	}
	self, err := os.Executable()
	if err != nil {
		return fail(fmt.Errorf("cannot find the gitbox program: %w", err))
	}
	if ms.github == nil {
		if err := ms.connect(ctx, p.Repo, cfg, false); err != nil {
			return fail(err)
		}
	}
	if g := ms.github.Grant(); g != nil {
		if err := p.SetAccount(g.Who); err != nil {
			return fail(err)
		}
	}
	ms.account = p.Account
	began, err := p.Start(ctx, managed.StartOptions{Self: self, Every: every, GitHub: ms.github, Backup: ms.backsUp, Hold: ms.hold,
		Backed: func(managed.BackupState) { ms.backedUp() },
		Notice: func(m string) { sayf(ms.env.Stderr, "gitbox: %s.\n", textsafe.Line(m, 500)) }})
	if err != nil {
		return fail(err)
	}
	begun = true
	ms.mu.Lock()
	ms.Session = began
	away := ms.away
	ms.mu.Unlock()
	if away != "" {
		ms.leave(away, true)
	}
	if ctx := context.Background(); ms.canSign && hasPeople() {
		ctx, ms.idle = context.WithCancel(ctx)
		go whileIdle(ctx, cfg.Auth.Idle(), func() bool { return ms.github.Grant() != nil }, func(why string) { ms.leave(why, true) })
	}
	if len(ms.Locks) > 0 {
		sayln(env.Stderr, "gitbox: a Git operation was cut off the last time; the lock files it left are removed.")
	}
	ms.sayInterrupted()
	ms.sayTyping(opts)
	if ms.history, err = activity.Open(p.Dir(), historyKey); err != nil {
		sayf(env.Stderr, "gitbox: changes will not be added to the activity history: %v\n", err)
		ms.history = nil
	}
	return ms, nil
}

// sayTyping tells of text that was never saved when an earlier session
// ended. The interfaces and the commands on backups offer it themselves.
func (s *managedSession) sayTyping(opts *Options) {
	t := s.Typing()
	if t == nil || opts.Command != CmdGit || opts.Git.Action == "backups" || opts.Git.Action == "bring-back" || opts.Git.Action == "delete-backup" {
		return
	}
	sayf(s.env.Stderr, "gitbox: %s 'gitbox git %s backups' offers it.\n",
		textsafe.Line(app.EarlierBackup{Time: t.Time, Unsaved: t.Files, Local: true}.Words(visualStudioName), 600), s.Project.Repo)
}

// sayInterrupted tells of the newest session that did not finish.
func (s *managedSession) sayInterrupted() {
	if len(s.Before) == 0 {
		return
	}
	i := s.Before[len(s.Before)-1]
	what := "was cut off"
	switch {
	case i.Dirty:
		what = "ended without its last recovery copy"
		if i.Problem != "" {
			what += " (" + textsafe.Line(i.Problem, 300) + ")"
		}
	case i.BootID != "" && !i.SameBoot(winsys.BootID()):
		what = "was cut off before this PC was started again"
	}
	kept := " They match the newest recovery copy."
	if s.First != nil {
		kept = fmt.Sprintf(" Recovery copy %s, made now, keeps it as it is.", s.First.ID)
	}
	sayf(s.env.Stderr, "gitbox: the last session of %s (started %s) %s. Your saved files are in the project's folder as they were left.%s\n",
		s.Project.Repo, i.Started.Local().Format("2006-01-02 15:04"), what, kept)
}

// end ends the session, and says what went wrong. It returns -1 when
// nothing did.
func (s *managedSession) end(ctx context.Context) int {
	if s.idle != nil {
		s.idle()
	}
	s.sayLast(ctx)
	s.signOut()
	// Until here Windows can still say that there is hardly any time.
	if s.unwatch != nil {
		s.unwatch()
	}
	if err := s.Session.End(ctx); err != nil {
		sayf(s.env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
		return ExitGitbox
	}
	return -1
}

// app is the Git application on the session's project.
func (s *managedSession) app() *app.App {
	a := &app.App{Repo: s.Project.Repo, Runner: managedRunner{s.Runner}, Watch: s.Project, Trusted: true, Managed: true, Who: s.who,
		Editor: visualStudio{s.Session}}
	a.Backup, a.Databases, a.Copies = s.backup(a), s.databases(), s.copies()
	if s.history != nil {
		a.Activity, a.RecordFailed = s.history, activityFailed(s.env)
	}
	return a
}

// managedIdentity is the name in the variables that Git itself knows.
func managedIdentity() *gitop.Identity {
	id := &gitop.Identity{Name: os.Getenv("GIT_AUTHOR_NAME"), Email: os.Getenv("GIT_AUTHOR_EMAIL")}
	if !id.Valid() {
		return nil
	}
	return id
}

type managedRunner struct{ r *managed.Runner }

func (m managedRunner) RunGit(ctx context.Context, c app.Call) ([]byte, error) {
	return m.r.Run(ctx, c.Name, c.Request, c.Write, c.Network)
}

// visualStudio is the app's way to the open Visual Studio windows.
type visualStudio struct{ s *managed.Session }

func (v visualStudio) Unsaved(context.Context) app.EditorState {
	return editorState(v.s.Project.Editors(v.s.Copies.Self, vstudio.DoList))
}

func (v visualStudio) Save(ctx context.Context) (app.EditorState, error) {
	e, err := v.s.SaveInEditor(ctx)
	if err != nil {
		return app.EditorState{Name: visualStudioName}, err
	}
	return editorState(e), nil
}

const visualStudioName = "Visual Studio"

func editorState(e *managed.Editors) app.EditorState {
	s := app.EditorState{Name: visualStudioName, Silent: strings.Join(e.Silent, "; ")}
	for _, u := range e.Unsaved {
		s.Unsaved = append(s.Unsaved, app.UnsavedFile{Path: u.Path, Why: u.Why})
	}
	return s
}

func (s *managedSession) view() *uiview.Trusted {
	return &uiview.Trusted{Path: s.Project.Folder, Facts: managedFacts, Managed: true}
}

func (s *managedSession) readHistory(limit int) ([]activity.Entry, int, error) {
	return readManagedActivity(s.Project, limit)
}

func runManagedList(env Env) int {
	root, err := managed.Root()
	var all []*managed.Project
	var bad []string
	if err == nil {
		managed.Tidy(root)
		all, bad, err = managed.List(root)
	}
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitFailure
	}
	if len(all) == 0 {
		sayln(env.Stdout, "No projects on this PC yet.")
	}
	for _, p := range all {
		note := ""
		switch err := p.CheckFolder(); {
		case errors.Is(err, managed.ErrFolderGone):
			note = "  (the folder is gone; its recovery copies are here)"
		case err != nil:
			note = "  (" + textsafe.Line(err.Error(), 200) + ")"
		}
		sayf(env.Stdout, "%s  %s%s\n", p.Repo, textsafe.Line(p.Folder, 0), note)
		if note == "" {
			for _, l := range standing(p) {
				sayf(env.Stdout, "    %s\n", textsafe.Line(l, 600))
			}
		}
	}
	if len(all) > 0 {
		sayln(env.Stdout, "\n'gitbox --destroy OWNER/REPO' takes a project off this PC, once GitHub has all of it.")
	}
	for _, id := range bad {
		sayf(env.Stderr, "gitbox: the record of project %s cannot be read; it is left as it is, in %s.\n", id, filepath.Join(root, id))
	}
	return ExitOK
}

func runManagedActivity(opts *Options, env Env) int {
	p, err := findManaged(opts, opts.Repo, env)
	if err == nil {
		var entries []activity.Entry
		var unread int
		if entries, unread, err = readManagedActivity(p, opts.ActivityLimit); err == nil {
			showActivity(env, p.Repo, entries, unread)
			return ExitOK
		}
	}
	sayf(env.Stderr, "gitbox: %s\n", textsafe.Text(err.Error(), 2000, "  "))
	return ExitFailure
}

// readManagedActivity reads a project's history; with none yet it
// creates nothing.
func readManagedActivity(p *managed.Project, limit int) ([]activity.Entry, int, error) {
	if _, err := os.Lstat(filepath.Join(p.Dir(), "activity")); errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	l, err := activity.Open(p.Dir(), historyKey)
	if err != nil {
		return nil, 0, err
	}
	if limit == 0 {
		limit = 30
	}
	return l.List(limit)
}

// placeOfProject is where p's recovery copies belong.
func placeOfProject(p *managed.Project, env Env) place {
	return place{key: p.Name(), restored: p.Restored(),
		note: func(e activity.Entry) {
			e.Time = time.Now().UTC()
			l, err := activity.Open(p.Dir(), historyKey)
			if err == nil {
				err = l.Add(e)
			}
			if err != nil {
				activityFailed(env)(err)
			}
		},
		lock: func() (func(), error) {
			l, _, err := p.Lock()
			if err != nil {
				return nil, err
			}
			return func() { l.Release() }, nil
		}}
}

// copies brings files back from the recovery copies.
func (s *managedSession) copies() *app.CopyLink {
	return &app.CopyLink{
		Before: s.Copies.Before,
		Look: func(ctx context.Context, id string) ([]app.CopyFile, error) {
			fs, err := s.FromCopy(ctx, id)
			if err != nil {
				return nil, err
			}
			var out []app.CopyFile
			for _, f := range fs {
				out = append(out, app.CopyFile{Path: f.Path, Same: f.Same, Changed: f.Changed, There: f.There, Had: f.Had, Missing: f.Missing})
			}
			return out, nil
		},
		Bring: s.BringFiles,
	}
}

func (s *managedSession) recovery(env Env) *uiRecovery {
	return &uiRecovery{place: placeOfProject(s.Project, env), env: env,
		store:       func() (*recovery.Store, error) { return s.Copies.Store, nil },
		interrupted: s.Project.Interrupted, session: s.Copies.Session}
}

// runManagedRecover is `gitbox recover` for the projects on this PC. It
// needs neither the project's folder nor Git.
func runManagedRecover(opts *Options, env Env) int {
	if err := managedRecover(opts, env); err != nil {
		sayf(env.Stderr, "gitbox: %s\n", textsafe.Text(err.Error(), 2000, "  "))
		return ExitFailure
	}
	return ExitOK
}

func managedRecover(opts *Options, env Env) error {
	r := opts.Recover
	var all []*managed.Project
	if r.Repo != "" || opts.TrustedPath != "" {
		p, err := findManaged(opts, r.Repo, env)
		if err != nil {
			return err
		}
		all = append(all, p)
	} else {
		root, err := managed.Root()
		if err != nil {
			return err
		}
		if all, _, err = managed.List(root); err != nil {
			return err
		}
	}
	stores, projects := map[string]*recovery.Store{}, map[string]*managed.Project{}
	for _, p := range all {
		s, err := recovery.Open(p.Dir(), managed.StoreKey)
		if err != nil {
			return err
		}
		stores[p.ID], projects[p.ID] = s, p
	}
	if r.Action == "list" {
		return managedRecoverList(all, stores, env)
	}
	id, in, err := findSnapshot(stores, r.ID)
	if err != nil {
		return err
	}
	p, st := projects[id], stores[id]
	switch r.Action {
	case "show":
		return recoverShow(p.Name(), in, env.Stdout)
	case "diff":
		return recoverDiff(r, id, in, stores, p.Folder, env.Stdout)
	case "restore":
		abs, err := restoreSnapshot(placeOfProject(p, env), in, st, r.To)
		if err != nil {
			return err
		}
		sayf(env.Stdout, "restored %d files of snapshot %s (%s) to %s\n", len(in.Manifest.Files), in.ID, in.Manifest.Repo, abs)
		sayln(env.Stdout, "Nothing in the project was changed; compare and copy what you need.")
		return nil
	case "discard":
		return recoverDiscard(r, placeOfProject(p, env), in, st, env)
	}
	return fmt.Errorf("unknown recover action %q", r.Action)
}

func managedRecoverList(all []*managed.Project, stores map[string]*recovery.Store, env Env) error {
	shown := 0
	for _, p := range all {
		copies, err := stores[p.ID].List()
		if err != nil {
			return err
		}
		if len(copies) > 0 {
			sayf(env.Stdout, "%s  %s\n", p.Repo, textsafe.Line(p.Folder, 0))
		}
		for i := len(copies) - 1; i >= 0; i-- { // newest first
			sayf(env.Stdout, "  %s\n", snapshotLine(copies[i]))
			shown++
		}
		cut, err := p.Interrupted()
		if err != nil {
			return err
		}
		for _, i := range cut {
			sayf(env.Stdout, "  a session started %s was cut off; it is reviewed when the project is opened next\n", i.Started.Local().Format("2006-01-02 15:04"))
		}
	}
	if shown == 0 {
		sayln(env.Stdout, "no recovery snapshots")
	}
	return nil
}
