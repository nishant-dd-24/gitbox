package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
	"github.com/nishant-dd-24/gitbox/internal/logx"
	"github.com/nishant-dd-24/gitbox/internal/profile"
	"github.com/nishant-dd-24/gitbox/internal/session"
)

// runSession implements `gitbox [OWNER/REPO]`: it starts a session only if
// the selected backend satisfies the configured profile (SRS §5.3, §6.1).
func runSession(ctx context.Context, opts *Options, cfg *config.Config, env Env) int {
	f := hostcheck.Gather()
	if f.IsRoot {
		fmt.Fprintln(env.Stderr, "gitbox: refusing to run as root; run Gitbox as your normal user.")
		return ExitFailure
	}
	if f.RuntimeErr != nil {
		fmt.Fprintf(env.Stderr, "gitbox: no private memory-backed runtime directory: %v\n", f.RuntimeErr)
		return ExitFailure
	}
	p, err := profile.Get(profile.Name(cfg.Profile))
	if err != nil {
		fmt.Fprintf(env.Stderr, "gitbox: %v\n", err)
		return ExitUsage
	}
	sel, err := backend.Select(ctx, registryFunc(f), cfg.Backend, p)
	if err != nil {
		fmt.Fprintf(env.Stderr, "gitbox: cannot start a %s session:\n  %s\nRun 'gitbox --check' for details.\n",
			cfg.Profile, strings.ReplaceAll(err.Error(), "\n", "\n  "))
		return ExitFailure
	}
	bw, ok := sel.Backend.(*bwrap.Backend)
	if !ok {
		fmt.Fprintf(env.Stderr, "gitbox: backend %s cannot run sessions in this build\n", sel.Backend.Name())
		return ExitNotBuiltYet
	}
	level := logx.LevelError
	if opts.Verbose {
		level = logx.LevelDebug
	}
	stdin, _ := env.Stdin.(*os.File)
	stdout, _ := env.Stdout.(*os.File)
	if stdin == nil || stdout == nil {
		fmt.Fprintln(env.Stderr, "gitbox: a session needs real standard input and output")
		return ExitFailure
	}
	// The supervisor must survive terminal signals so cleanup always runs.
	// They are caught (not ignored: SIG_IGN would be inherited by bwrap)
	// and dropped; Phase 3 forwards them through the sandbox pty.
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTSTP)
	defer signal.Stop(sigs)
	go func() {
		for range sigs {
		}
	}()
	code, err := session.Run(ctx, session.Params{
		Bwrap: bw.Path(), Self: bw.Self(), Config: cfg, Repo: opts.Repo, Command: opts.ExecArgs,
		RuntimeBase: f.RuntimeBase, Stdin: stdin, Stdout: stdout, Stderr: env.Stderr,
		Log: logx.New(env.Stderr, level),
	})
	if err != nil {
		if !errors.Is(err, session.ErrCleanup) && !errors.Is(err, bwrap.ErrVerification) {
			fmt.Fprintf(env.Stderr, "gitbox: %v\n", err)
		}
		return ExitFailure
	}
	return code
}
