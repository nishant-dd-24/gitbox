//go:build !windows

package cli

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/uistate"
	"github.com/nishant-dd-24/gitbox/internal/version"
	"github.com/nishant-dd-24/gitbox/internal/web"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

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
	if mgr, err := workspace.NewManager(cfg.WorkspaceRoot); err == nil {
		wo.Prefs, wo.SavePrefs = prefsIn(mgr.StateDir, func() string { return uistate.Here }, senv)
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
				wo.Recovery = uiRecoveryOf(mgr, key, senv)
			}
		}
	}
	// Preparing the sandbox can restart Gitbox, which would leave a
	// directory made earlier behind; serveWeb makes it only now.
	return serveWeb(ctx, opts, env, name, base, "", wo, notes, func(api *web.API) {
		if p == nil {
			return
		}
		p.Teardown = func(r session.TeardownReport) { api.Teardown(uiTeardown(r)) }
		p.SignInCode = func(c *auth.Code) {
			if c == nil {
				api.ShowSignIn(nil)
			} else {
				api.ShowSignIn(&web.SignInCode{URI: c.VerificationURI, Code: c.UserCode, Expires: c.Expires})
			}
		}
	})
}
