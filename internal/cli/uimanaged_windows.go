package cli

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/managed"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/tui"
	"github.com/nishant-dd-24/gitbox/internal/uistate"
	"github.com/nishant-dd-24/gitbox/internal/version"
	"github.com/nishant-dd-24/gitbox/internal/web"
)

// stopSignals are Ctrl-C and the closing of the window, which Go
// delivers as SIGTERM. Windows then gives Gitbox about five seconds.
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

// homeOnPage is whether Home is a page: unless somebody wants another
// interface, or cannot see one.
func homeOnPage(opts *Options, cfg *config.Config) bool {
	return opts.Web || (cfg.UI.Interface == "web" || cfg.UI.Interface == "auto") && (hasPage() || opts.NoOpen)
}

// runManagedUI opens the project's interface: the web page, unless
// ui.interface names another one (D-086).
func runManagedUI(ctx context.Context, opts *Options, cfg *config.Config, env Env) (code int) {
	if !opts.Web && cfg.UI.Interface == "cli" {
		sayln(env.Stdout, "ui.interface is cli: the commands are the interface. 'gitbox --help' lists them; set ui.interface to web, tui or auto for the others.")
		return ExitOK
	}
	path, err := settingsPath(opts)
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitGitbox
	}
	ctx, stop := signal.NotifyContext(ctx, stopSignals...)
	defer stop()
	s, code := openManaged(ctx, opts, cfg, env, stop)
	if s == nil {
		return code
	}
	return s.during(ctx, env, func() int {
		if !opts.Web && cfg.UI.Interface == "tui" {
			return s.terminal(ctx, cfg, path, env)
		}
		return s.web(ctx, stop, opts, webSettingsOf(cfg, path), env)
	})
}

// during runs the session's interface, and ends the session after it.
func (s *managedSession) during(ctx context.Context, env Env, interfaceOf func() int) (code int) {
	s.open = true
	closed := make(chan os.Signal, 1)
	signal.Notify(closed, syscall.SIGTERM)
	defer signal.Stop(closed)
	go func() {
		<-closed // or never, as Gitbox ends
		s.hurry()
	}()
	defer func() {
		// The interface ends when it is stopped; the session's last
		// recovery copy is made all the same.
		close(s.closed)
		s.says.to(env.Stderr)
		if c := s.end(context.WithoutCancel(ctx)); c >= 0 && code == ExitOK {
			env.notSaid() // what went wrong last is only in the window
			code = c
		}
	}()
	return interfaceOf()
}

func (s *managedSession) web(ctx context.Context, stop func(), opts *Options, set webSettings, env Env) int {
	base, code := pageBase(env)
	if base == "" {
		return code
	}
	notes := &lineSink{}
	wo, started := s.page(ctx, stop, set, notes)
	return serveWeb(ctx, opts, env, s.Project.Repo, base, s.Project.ID, wo, notes, func(api *web.API) { started(api) })
}

// pageBase is where the pages' private folders are, "" if there is none.
func pageBase(env Env) (base string, code int) {
	base, _, err := runtimedir.Base()
	if err != nil {
		sayf(env.Stderr, "gitbox: the web interface needs a private folder for its sign-in file, and none is available: %v\n", err)
		return "", ExitFailure
	}
	// A Gitbox that was killed leaves its folder behind.
	if _, err := runtimedir.Sweep(base, false); err != nil {
		sayf(env.Stderr, "gitbox: what an earlier web interface left could not be removed: %v\n", err)
	}
	return base, ExitOK
}

// pageIdle is how long a page lasts that nobody uses: it stays open while
// somebody uses this PC, as the sign-in does.
func pageIdle(set webSettings) (time.Duration, func() (time.Duration, error)) {
	if hasPeople() {
		return set.idle, sinceInput
	}
	return 0, nil
}

// page is what the project's page needs of the session. started has to be
// called with its API.
func (s *managedSession) page(ctx context.Context, stop func(), set webSettings, notes *lineSink) (_ web.Options, started func(*web.API)) {
	s.says.to(notes)
	a := s.app()
	idle, since := pageIdle(set)
	var prefs func() (string, uistate.Prefs, bool)
	var savePrefs func(uistate.Prefs) error
	if root, err := managed.Root(); err == nil {
		prefs, savePrefs = prefsIn(root, s.whoIsHere, s.env)
	}
	wo := web.Options{
		Idle: idle, SinceInput: since,
		Repo: s.Project.Repo, Version: version.String(), App: a,
		// The level is each student's own, not the Windows account's (D-087).
		Level: set.level, LevelChosen: set.chosen, Prefs: prefs, SavePrefs: savePrefs, Explain: set.explain,
		Trusted: s.view(), Watch: func() (string, error) {
			seen, err := a.Seen(ctx)
			return s.Project.SecondNear() + "\x00" + seen, err
		}, Editor: editorOf(a), Open: s.opens(),
		Activity: s.readHistory, Recovery: s.recovery(s.env),
		Sandbox: noSandbox, End: s.env.byPage(stop), Browse: openGitHub, Backup: a.Backup, Removal: s.removal(), Databases: a.Databases,
		Before: s.before, Repair: s.repairs(), Size: s.sizeOf, Arrived: s.arrived,
		Last: func(ctx context.Context) ([]string, bool) {
			w := s.finish(ctx)
			lines := w.lines
			// The page is what a student looks at when they leave.
			if out := s.signOff(); out != "" && s.canSign {
				lines = append(lines[:len(lines):len(lines)], out)
			}
			return lines, w.safe
		},
	}
	started = func(api *web.API) {
		s.onBackup(api.ShowBackup)
		s.showOn(func(c *courier.Code) {
			api.ShowSignIn(codeOf(c))
		})
		// The page itself offers the sign-in first (W-06): a code that
		// nobody asked for would run out unseen.
	}
	return wo, started
}

func codeOf(c *courier.Code) *web.SignInCode {
	if c == nil {
		return nil
	}
	return &web.SignInCode{URI: c.Address, Code: c.UserCode, Expires: c.Expires}
}

// whoIsHere is the number of the GitHub account that is signed in, "" for
// nobody: a name on the checkpoints alone may be from the last time.
func (s *managedSession) whoIsHere() string {
	if s.github == nil {
		return ""
	}
	g := s.github.Grant()
	if g == nil || g.Who.ID <= 0 {
		return ""
	}
	return strconv.FormatInt(g.Who.ID, 10)
}

// repairs is how the page takes another program's history out of the folder.
func (s *managedSession) repairs() *app.RepairLink {
	return &app.RepairLink{Look: func() *app.SecondHistory {
		all, err := s.Project.Seconds()
		if err != nil || len(all) == 0 {
			return nil
		}
		h := &app.SecondHistory{Folder: filepath.Dir(filepath.Join(s.Project.Folder, all[0].Path))}
		for _, one := range all {
			if one.Steps < 0 || h.Steps < 0 {
				h.Steps = -1
			} else {
				h.Steps += one.Steps
			}
			if one.Newest.After(h.Newest) {
				h.Newest = one.Newest
			}
		}
		return h
	}, Do: s.Repair, Aside: s.Project.Aside}
}

// sizeOf is how large a file of the project is; 0 when that is not known.
func (s *managedSession) sizeOf(path string) int64 {
	fi, err := os.Lstat(filepath.Join(s.Project.Folder, filepath.FromSlash(path)))
	if err != nil {
		return 0
	}
	return fi.Size()
}

// editorOf is what the interfaces show of Visual Studio.
func editorOf(a *app.App) *app.EditorLink {
	return &app.EditorLink{Name: visualStudioName, State: a.EditorState, Save: a.SaveInEditor}
}

// opens is how the page opens the project.
func (s *managedSession) opens() *app.OpenLink {
	p := s.Project
	l := &app.OpenLink{Solutions: p.Solutions, Folder: p.OpenFolder,
		Open: func(solution string) error { return p.OpenInEditor(s.Copies.Self, solution) },
		Show: func(solution string) bool { return p.ShowEditor(s.Copies.Self, solution) }}
	if managed.HasEditor() {
		l.Name = visualStudioName
	}
	return l
}

const noSandbox = "none: Managed Mode has no sandbox"

func (s *managedSession) terminal(ctx context.Context, cfg *config.Config, path string, env Env) int {
	in, out := terminalOf(env)
	if in == nil {
		sayln(env.Stderr, needsTerminal)
		return ExitUsage
	}
	notes := &tui.Notes{}
	defer replayNotes(notes, env)
	s.says.to(notes)
	a := s.app()
	o := tuiOptions(cfg, path, s.Project.Repo, notes, in, out)
	o.App, o.Trusted, o.Activity, o.Recovery = a, s.view(), s.readHistory, s.recovery(s.env)
	o.Watch = func() (string, error) { return a.Seen(ctx) }
	o.Editor, o.Backup, o.Databases = editorOf(a), a.Backup, a.Databases
	o.LevelChosen = true // a student is asked nothing before the work (UX-18)
	o.SignIn, o.Ledger, o.Sandbox = &tui.SignIn{}, &tui.Ledger{}, noSandbox
	s.showOn(func(c *courier.Code) {
		if c == nil {
			o.SignIn.Ended()
		} else {
			o.SignIn.Show(c.Address, c.UserCode, c.Expires)
		}
	})
	defer s.showOn(s.showInTerminal)
	s.hints = true
	go s.askForSignIn(ctx)
	if err := tui.Run(ctx, o); err != nil {
		sayf(notes, "gitbox: the terminal interface stopped: %v\n", err)
		return ExitFailure
	}
	return ExitOK
}

// runManagedGit is `gitbox git OWNER/REPO|FOLDER OP`: one operation in a
// session of its own.
func runManagedGit(ctx context.Context, opts *Options, cfg *config.Config, env Env) int {
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, stopSignals...)
	defer signal.Stop(sig)
	s, code := openManaged(ctx, opts, cfg, env, nil)
	if s == nil {
		return code
	}
	env.quiet = !cfg.UI.Explanations
	name := s.Project.Repo
	if opts.TrustedPath != "" {
		name = quoteArg(s.Project.Folder)
	}
	code = untilSignal(sig, env, func(env Env) int { return gitActions(ctx, s.app(), name, opts.Git, env) })
	if c := s.end(ctx); c >= 0 && code == ExitOK {
		code = c
	}
	return code
}

// quoteArg writes a path so that PowerShell and cmd both take it as one
// argument; a path has no quotation mark, and $ and ` are special to
// PowerShell.
func quoteArg(p string) string {
	if strings.ContainsAny(p, "$`") {
		return "'" + strings.ReplaceAll(p, "'", "''") + "'"
	}
	if strings.ContainsAny(p, " &()[]{}^=;!'+,~%@#") {
		return `"` + p + `"`
	}
	return p
}
