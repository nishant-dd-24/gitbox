package cli

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/pty"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/tui"
	"github.com/nishant-dd-24/gitbox/internal/tui/theme"
	"github.com/nishant-dd-24/gitbox/internal/version"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// parseUI parses `gitbox ui OWNER/REPO|default [--config P] [--profile P]
// [--log-file F] [--web [--ui-port N] [--no-open]]`.
func parseUI(args []string) (*Options, error) {
	o := &Options{Command: CmdUI}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, val, hasVal := strings.Cut(a, "=")
		value := func() (string, error) {
			if !hasVal {
				if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
					return "", usageErr("%s needs a value", name)
				}
				i++
				val = args[i]
			}
			if val == "" {
				return "", usageErr("%s needs a value", name)
			}
			return val, nil
		}
		var err error
		switch {
		case name == "--config":
			o.ConfigPath, err = value()
		case name == "--profile":
			if o.Profile, err = value(); err == nil && o.Profile != "strict" && o.Profile != "standard" {
				err = usageErr("unknown profile %q (want strict or standard)", o.Profile)
			}
		case name == "--log-file":
			o.LogFile, err = value()
		case a == "--web":
			o.Web = true
		case a == "--no-open":
			o.NoOpen = true
		case name == "--ui-port":
			var v string
			if v, err = value(); err == nil {
				n, perr := strconv.Atoi(v)
				if perr != nil || n < 1 || n > 65535 {
					err = usageErr("--ui-port wants a port from 1 to 65535, got %q", v)
				}
				o.UIPort = n
			}
		case strings.HasPrefix(a, "-"):
			err = usageErr("ui: unknown option %q", a)
		case o.Repo != "":
			err = usageErr("ui takes one workspace, got %q and %q", o.Repo, a)
		default:
			o.Repo = a
		}
		if err != nil {
			return nil, err
		}
	}
	if (o.UIPort != 0 || o.NoOpen) && !o.Web {
		return nil, usageErr("--ui-port and --no-open go with --web")
	}
	switch o.Repo {
	case "":
		return nil, usageErr("ui needs a workspace: OWNER/REPO or default")
	case "default":
		o.Repo = ""
	}
	return o, nil
}

// runUI implements `gitbox ui` (PLAN 15.1, D-066): it opens the interface
// that ui.interface names. In Trusted Mode (`gitbox ui --mode trusted
// PATH`, and `gitbox --mode trusted PATH`, which has no shell to open)
// the repository is opened first, at the terminal, where its question is
// asked, and closed when the interface ends.
//
// A closed terminal (SIGHUP) ends the interface as quitting does, and
// cannot cut the cleanup short, also when the shell sends it again.
func runUI(ctx context.Context, opts *Options, cfg *config.Config, env Env) (code int) {
	if sigs := hangup(); len(sigs) > 0 {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, sigs...)
		defer stop() // last, after the session's own cleanup
	}
	if opts.ModeName() == ModeTrusted {
		if !opts.Web && cfg.UI.Interface == "cli" {
			sayf(env.Stdout, "ui.interface is cli: the commands are the interface. 'gitbox git --mode trusted %s status' shows where the repository stands; set ui.interface to tui or auto to use the terminal interface.\n", textsafe.ShellQuote(opts.TrustedPath))
			return ExitOK
		}
		s, c := openTrusted(ctx, opts, cfg, env)
		if s == nil {
			return c
		}
		defer func() {
			// The interface ends when it is stopped; the session's last
			// recovery copy is taken all the same.
			s.env = env
			if c := s.close(context.WithoutCancel(ctx), true); c >= 0 && code == ExitOK {
				code = c
			}
		}()
		return runInterface(ctx, opts, cfg, env, s)
	}
	return runInterface(ctx, opts, cfg, env, nil)
}

// runInterface runs the interface for an Isolated workspace, or for the
// Trusted session ts.
func runInterface(ctx context.Context, opts *Options, cfg *config.Config, env Env, ts *trustedSession) int {
	path := opts.ConfigPath
	if path == "" {
		p, err := config.DefaultPath()
		if err != nil {
			sayf(env.Stderr, "gitbox: %v\n", err)
			return ExitGitbox
		}
		path = p
	}
	if opts.Web || cfg.UI.Interface == "web" {
		return runWeb(ctx, opts, cfg, env, webSettings{
			level: cfg.UI.Level(), chosen: cfg.UI.Experience != "", explain: cfg.UI.Explanations,
			save: func(level string) error { return config.SetExperience(path, level) },
		}, ts)
	}
	switch cfg.UI.Interface {
	case "cli":
		sayln(env.Stdout, "ui.interface is cli: the commands are the interface. 'gitbox --help' lists them; set ui.interface to tui or auto to use the terminal interface.")
		return ExitOK
	}
	in, _ := env.Stdin.(*os.File)
	out, _ := env.Stdout.(*os.File)
	if in == nil || out == nil || !pty.IsTerminal(in.Fd()) || !pty.IsTerminal(out.Fd()) {
		sayln(env.Stderr, "gitbox: the terminal interface needs a terminal; the commands in 'gitbox --help' work without one")
		return ExitUsage
	}
	// While the TUI has the terminal, what the sessions report goes on
	// its screen, and is printed again when it closes.
	notes := &tui.Notes{}
	defer replayNotes(notes, env)
	senv := env
	senv.Stderr = notes
	name := opts.Repo
	if name == "" {
		name = "default"
	}
	if ts != nil {
		ts.env = senv
		name = ts.app().Repo
	}
	envv := os.Environ()
	o := tui.Options{
		Repo:  name,
		Level: cfg.UI.Level(), LevelChosen: cfg.UI.Experience != "",
		SaveLevel: func(level string) error { return config.SetExperience(path, level) },
		Explain:   cfg.UI.Explanations,
		Profile:   theme.Detect(envv, true),
		Version:   version.String(),
		Notes:     notes,
		In:        in, Out: out, Env: envv,
	}
	o.Diagnose = uiDiagnose(ctx, opts, cfg, env)
	if ts != nil {
		return runTrustedTUI(ctx, cfg, o, ts, notes)
	}
	p, sel, done, code := prepareSessionSel(ctx, opts, cfg, senv)
	if p == nil {
		// The preflight gate: the TUI shows why, and starts nothing.
		o.Blocked = notes.All()
		if err := tui.Run(ctx, o); err != nil {
			sayf(notes, "gitbox: the terminal interface stopped: %v\n", err)
		}
		return code
	}
	defer done()
	a := &app.App{Repo: opts.Repo, Runner: &sessionRunner{p: p}, Identity: hostIdentity()}
	if l := openActivity(cfg, opts.Repo, senv); l != nil {
		a.Activity, a.RecordFailed = l, activityFailed(senv)
	}
	o.App = a
	// Each operation that reaches GitHub signs in again (D-053); its code
	// goes on the screen while the session waits.
	o.SignIn = &tui.SignIn{}
	p.SignInCode = func(c *auth.Code) {
		if c == nil {
			o.SignIn.Ended()
		} else {
			o.SignIn.Show(c.VerificationURI, c.UserCode, c.Expires)
		}
	}
	o.Activity = func(limit int) ([]activity.Entry, int, error) {
		key, err := repoKey(name)
		if err != nil {
			return nil, 0, err
		}
		return readActivity(cfg, key, limit)
	}
	if key, err := repoKey(name); err == nil {
		if mgr, err := workspace.NewManager(cfg.WorkspaceRoot); err == nil {
			o.Recovery = &uiRecovery{mgr: mgr, key: key, env: senv}
		}
	}
	o.Sandbox = p.Backend.Name() + ", " + cfg.Profile + " profile"
	o.Contract = uiContract(sel, cfg, time.Now())
	// Each sandbox's teardown reaches the Inspector as it happens.
	o.Ledger = &tui.Ledger{}
	p.Teardown = func(r session.TeardownReport) { o.Ledger.Add(uiTeardown(r)) }
	// e hands the terminal to an editor in its own sandboxed session; what
	// that session reports joins the notes (D-070).
	if self, err := os.Executable(); err == nil {
		o.Edit = func(path string) *exec.Cmd {
			cmd := exec.Command(self, editCommand(opts, name, path)...)
			// The terminal itself, not the TUI's reader: through a pipe the
			// editor would have no terminal, and Wait would hold on until
			// the next key press.
			cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, notes
			return cmd
		}
	}
	if err := tui.Run(ctx, o); err != nil {
		sayf(notes, "gitbox: the terminal interface stopped: %v\n", err)
		return ExitFailure
	}
	return ExitOK
}

// runTrustedTUI runs the terminal interface on a Trusted session: Git
// runs as the user on their own folder, uploads and fetches in the
// session's network step. Editing is the user's own editor's work, so
// the interface offers none (addendum §6).
func runTrustedTUI(ctx context.Context, cfg *config.Config, o tui.Options, ts *trustedSession, notes *tui.Notes) int {
	a := ts.app()
	o.App = a
	o.Trusted = ts.view()
	o.Watch = func() (string, error) { return a.Seen(ctx) }
	o.Activity = ts.readHistory
	o.SignIn = &tui.SignIn{}
	o.Ledger = &tui.Ledger{}
	if p := ts.params(); p != nil {
		p.SignInCode = func(c *auth.Code) {
			if c == nil {
				o.SignIn.Ended()
			} else {
				o.SignIn.Show(c.VerificationURI, c.UserCode, c.Expires)
			}
		}
		p.Teardown = func(r session.TeardownReport) { o.Ledger.Add(uiTeardown(r)) }
		o.Sandbox = p.Backend.Name() + ", " + cfg.Profile + " profile, for uploads and fetches"
		o.Contract = uiContract(ts.sel, cfg, time.Now())
	} else {
		o.Sandbox = "none: this repository is not uploaded or fetched"
	}
	if err := tui.Run(ctx, o); err != nil {
		sayf(notes, "gitbox: the terminal interface stopped: %v\n", err)
		return ExitFailure
	}
	return ExitOK
}

func replayNotes(n *tui.Notes, env Env) {
	for _, l := range n.All() {
		sayf(env.Stderr, "gitbox: %s\n", l)
	}
}
