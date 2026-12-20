package cli

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/version"
	"github.com/nishant-dd-24/gitbox/internal/web"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// webRuntimeBackend marks a runtime directory that belongs to a web
// interface, not to a sandbox, in its session.json.
const webRuntimeBackend = "web-ui"

// webSettings are the ui settings the web interface presents; only
// ui.go reads them from the configuration (D-024).
type webSettings struct {
	level           string
	chosen, explain bool
	save            func(level string) error
}

// lineSink keeps what is written to it as lines, and once attached
// passes each new line on.
type lineSink struct {
	mu      sync.Mutex
	partial string
	lines   []string
	to      func(string)
}

func (l *lineSink) Write(b []byte) (int, error) {
	l.mu.Lock()
	s := l.partial + string(b)
	parts := strings.Split(s, "\n")
	l.partial = parts[len(parts)-1]
	var out []string
	for _, p := range parts[:len(parts)-1] {
		if p = strings.TrimPrefix(strings.TrimSpace(p), "gitbox: "); p != "" {
			out = append(out, p)
		}
	}
	to := l.to
	if to == nil {
		l.lines = append(l.lines, out...)
	}
	l.mu.Unlock()
	for _, line := range out {
		if to != nil {
			to(line)
		}
	}
	return len(b), nil
}

// take returns the lines kept so far.
func (l *lineSink) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.lines
	if p := strings.TrimSpace(l.partial); p != "" {
		out = append(out, strings.TrimPrefix(p, "gitbox: "))
		l.partial = ""
	}
	l.lines = nil
	return out
}

func (l *lineSink) attach(to func(string)) {
	l.mu.Lock()
	kept := l.lines
	l.lines, l.to = nil, to
	l.mu.Unlock()
	for _, line := range kept {
		to(line)
	}
}

// browserLimit is how long xdg-open has to say that it could not open a
// browser. One still running after it is running the browser itself.
const browserLimit = 15 * time.Second

// openBrowser opens path in the desktop's browser, and returns when
// xdg-open has ended, at browserLimit, or when ctx ends. The browser is
// the user's: it gets a session of its own, so Ctrl-C here does not
// reach it, and it is never stopped. Tests replace openBrowser.
var openBrowser = func(ctx context.Context, path string) error {
	xdg, err := exec.LookPath("xdg-open")
	if err != nil {
		return errors.New("xdg-open is not installed")
	}
	// Only the launch file's path is on the command line, never the
	// token (D-068).
	c := exec.Command(xdg, path)
	// Stdin, Stdout and Stderr stay nil, which is /dev/null: any writer
	// here would be a pipe that the browser inherits and Wait waits on.
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	limit := time.NewTimer(browserLimit)
	defer limit.Stop()
	select {
	case err := <-done:
		return err
	case <-limit.C:
		return nil
	case <-ctx.Done():
		return nil
	}
}

// hasDesktop reports whether a graphical session is there to open a
// browser in.
func hasDesktop() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

// runWeb implements `gitbox ui --web` (PLAN 16.1, D-032, D-049, D-068):
// a server on 127.0.0.1 that only the person at this terminal can sign
// in to. It runs until ctx ends (runUI ends it when the terminal is
// closed) or the process is interrupted.
//
// With ts set it serves that Trusted session instead of a workspace.
func runWeb(ctx context.Context, opts *Options, cfg *config.Config, env Env, set webSettings, ts *trustedSession) int {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	base, _, err := runtimedir.Base()
	if err != nil {
		sayf(env.Stderr, "gitbox: the web interface needs a private directory in memory for its sign-in file, and none is available: %v\n", err)
		return ExitFailure
	}
	// What the sessions write goes to the page as notes; while Gitbox
	// prepares, it is kept for the preflight view.
	notes := &lineSink{}
	senv := env
	senv.Stderr = notes
	wo := web.Options{
		Repo: opts.Repo, Version: version.String(),
		Level: set.level, LevelChosen: set.chosen, SaveLevel: set.save, Explain: set.explain,
		Diagnose: uiDiagnose(ctx, opts, cfg, env),
		End:      stop,
	}
	var p *session.Params
	name := opts.Repo
	if ts != nil {
		// Git runs as the user; only uploads and fetches have a sandbox.
		// Editing is the user's own editor's work, so the page offers no
		// command for it (addendum §6).
		ts.env = senv
		a := ts.app()
		name = a.Repo
		wo.Repo, wo.App, wo.Trusted, wo.Activity = name, a, ts.view(), ts.readHistory
		wo.Watch = func() (string, error) { return a.Seen(ctx) }
		if p = ts.params(); p != nil {
			wo.Sandbox = p.Backend.Name() + ", " + cfg.Profile + " profile, for uploads and fetches"
			wo.Contract = uiContract(ts.sel, cfg, time.Now())
		} else {
			wo.Sandbox = "none: this repository is not uploaded or fetched"
		}
	} else {
		if name == "" {
			name = "default"
		}
		var sel *backend.Selected
		var done func()
		p, sel, done, _ = prepareSandbox(ctx, opts, cfg, senv)
		if p == nil {
			wo.Blocked = notes.take()
			if len(wo.Blocked) == 0 {
				wo.Blocked = []string{"Gitbox could not prepare a sandbox here, and said nothing about why."}
			}
		} else {
			defer done()
			a := &app.App{Repo: opts.Repo, Runner: &sessionRunner{p: p}, Identity: hostIdentity()}
			if l := openActivity(cfg, opts.Repo, senv); l != nil {
				a.Activity, a.RecordFailed = l, activityFailed(senv)
			}
			wo.App = a
			wo.Sandbox = p.Backend.Name() + ", " + cfg.Profile + " profile"
			wo.Contract = uiContract(sel, cfg, time.Now())
			// Copied into another terminal, maybe in another folder.
			eo := *opts
			if eo.ConfigPath != "" {
				if abs, err := filepath.Abs(eo.ConfigPath); err == nil {
					eo.ConfigPath = abs
				}
			}
			wo.EditCommand = "gitbox " + shellWords(editCommand(&eo, name, ""))
		}
		wo.Activity = func(limit int) ([]activity.Entry, int, error) {
			key, err := repoKey(name)
			if err != nil {
				return nil, 0, err
			}
			return readActivity(cfg, key, limit)
		}
		if key, err := repoKey(name); err == nil {
			if mgr, err := workspace.NewManager(cfg.WorkspaceRoot); err == nil {
				wo.Recovery = &uiRecovery{mgr: mgr, key: key, env: senv}
			}
		}
	}
	// Made only now: preparing the sandbox can restart Gitbox, which
	// would leave the directory behind.
	id, err := session.NewID()
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitFailure
	}
	rt, err := runtimedir.Create(base, id)
	if err != nil {
		sayf(env.Stderr, "gitbox: the web interface's private directory: %v\n", err)
		return ExitFailure
	}
	defer rt.Remove()
	// With the supervisor recorded, --cleanup and the next session remove
	// the directory if this process is killed.
	meta, err := runtimedir.NewMeta(id, "", webRuntimeBackend)
	if err == nil {
		err = rt.WriteMeta(meta)
	}
	if err != nil {
		sayf(env.Stderr, "gitbox: the web interface's private directory: %v\n", err)
		return ExitFailure
	}
	// Operations run on their own context: stopping the interface ends
	// them, and waits for their sandboxes to be taken apart.
	opCtx, endOps := context.WithCancel(context.Background())
	api := web.NewAPI(opCtx, wo)
	defer api.Wait()
	defer endOps()
	notes.attach(api.Note)
	if p != nil {
		p.Teardown = func(r session.TeardownReport) { api.Teardown(uiTeardown(r)) }
		p.SignInCode = func(c *auth.Code) {
			if c == nil {
				api.ShowSignIn(nil)
			} else {
				api.ShowSignIn(&web.SignInCode{URI: c.VerificationURI, Code: c.UserCode, Expires: c.Expires})
			}
		}
	}
	var mu sync.Mutex
	code := "" // the first code, printed with the address below
	srv, err := web.Listen(web.Config{
		Port:       opts.UIPort,
		RuntimeDir: rt.Path,
		API:        api,
		NewCode: func(launch, c string) {
			mu.Lock()
			defer mu.Unlock()
			if code == "" {
				code = c
				return
			}
			sayf(env.Stdout, "A new sign-in code: %s (or open %s). It works once, for %d minutes.\n", c, launch, int(web.TokenTTL/time.Minute))
		},
	})
	if err != nil {
		if errors.Is(err, web.ErrPortInUse) {
			sayf(env.Stderr, "gitbox: the web interface cannot use port %d: something else is listening there. Choose another port with --ui-port, or leave it out to let Gitbox pick a free one.\n", opts.UIPort)
			return ExitUsage
		}
		sayf(env.Stderr, "gitbox: the web interface did not start: %v\n", err)
		return ExitFailure
	}
	defer srv.Close()
	served := make(chan error, 1)
	go func() { served <- srv.Serve() }()
	mu.Lock()
	sayf(env.Stdout, "Gitbox for %s is at http://127.0.0.1:%d/ on this computer only.\n", name, srv.Port())
	sayf(env.Stdout, "To sign in, open this file in a browser on this computer:\n  %s\n", srv.LaunchPath())
	sayf(env.Stdout, "or open the address above and type the code %s. Either works once, for %d minutes.\n", code, int(web.TokenTTL/time.Minute))
	sayln(env.Stdout, "A browser installed as a snap or Flatpak (Ubuntu's Firefox is one) may not be allowed to open the file; use the address and the code then.")
	sayln(env.Stdout, "Press Ctrl-C here to stop the web interface.")
	mu.Unlock()
	// The browser opens beside the loop below, so a slow one never keeps
	// Ctrl-C or the end of the session waiting.
	opened := make(chan error, 1)
	if !opts.NoOpen && hasDesktop() {
		go func(open func(context.Context, string) error, path string) { opened <- open(ctx, path) }(openBrowser, srv.LaunchPath())
	}
	for {
		select {
		case err := <-opened:
			if err != nil {
				sayf(env.Stderr, "gitbox: could not open a browser (%v); open the file above yourself.\n", err)
			}
		case <-ctx.Done():
			sayln(env.Stdout, "The web interface has stopped, and its sign-in file is removed.")
			return ExitOK
		case err := <-served:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				sayf(env.Stderr, "gitbox: the web interface stopped: %v\n", err)
				return ExitFailure
			}
			return ExitOK
		}
	}
}
