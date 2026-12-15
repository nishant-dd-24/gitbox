package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/backend"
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
	sel, err := backend.Select(ctx, registryFunc(f, cfg), cfg.Backend, p)
	if err != nil {
		fmt.Fprintf(env.Stderr, "gitbox: cannot start a %s session:\n  %s\nRun 'gitbox --check' for details.\n",
			cfg.Profile, strings.ReplaceAll(err.Error(), "\n", "\n  "))
		return ExitFailure
	}
	sb, ok := sel.Backend.(backend.SessionBackend)
	if !ok {
		fmt.Fprintf(env.Stderr, "gitbox: backend %s cannot run sessions in this build\n", sel.Backend.Name())
		return ExitNotBuiltYet
	}
	plan := cgroupNone
	if sb.Identity().LimitsBy == backend.LimitsBySupervisor {
		var err error
		if plan, err = cgroupPlanFor(sel.Capabilities.Set, f, p, env); err != nil {
			return ExitFailure
		}
		if plan == cgroupReexec {
			err := reexecInScope(sb.Identity().Self, opts.Raw)
			fmt.Fprintf(env.Stderr, "gitbox: cannot apply resource limits: %v\n", err)
			return ExitFailure
		}
	}
	if u := sel.Verdict.Unenforced; len(u) > 0 {
		names := make([]string, len(u))
		for i, c := range u {
			names[i] = string(c)
		}
		fmt.Fprintf(env.Stderr, "gitbox: NOT ENFORCED in this session: %s\n", strings.Join(names, ", "))
	}
	level := logx.LevelError
	if opts.Verbose {
		level = logx.LevelDebug
	}
	log := logx.New(env.Stderr, level)
	if opts.LogFile != "" {
		// Persistent logs only on explicit request (SRS §11).
		lf, err := logx.OpenFile(opts.LogFile)
		if err != nil {
			fmt.Fprintf(env.Stderr, "gitbox: log file: %v\n", err)
			return ExitFailure
		}
		defer lf.Close()
		log.AddSink(lf, logx.LevelDebug)
	}
	stdin, _ := env.Stdin.(*os.File)
	stdout, _ := env.Stdout.(*os.File)
	if stdin == nil || stdout == nil {
		fmt.Fprintln(env.Stderr, "gitbox: a session needs real standard input and output")
		return ExitFailure
	}
	// session.Run owns signal handling (SRS §8.2).
	code, err := session.Run(ctx, session.Params{
		Backend: sb, Limits: session.BackendLimits(cfg.Limits, sel.Capabilities.Set),
		Config: cfg, Repo: opts.Repo, Command: opts.ExecArgs,
		RuntimeBase: f.RuntimeBase, Stdin: stdin, Stdout: stdout, Stderr: env.Stderr,
		Log: log, Cgroups: plan == cgroupUse, AllowDebugging: opts.AllowDebugging,
	})
	if err != nil {
		var t *session.Terminated
		if errors.As(err, &t) {
			fmt.Fprintf(env.Stderr, "gitbox: %v before the command started\n", err)
			return t.Code
		}
		if !errors.Is(err, session.ErrCleanup) && !errors.Is(err, backend.ErrVerification) {
			fmt.Fprintf(env.Stderr, "gitbox: %v\n", err)
		}
		return ExitFailure
	}
	return code
}

// cgroupPlanFor decides how a session whose limits the supervisor applies
// gets them.
// A non-nil error has been reported to the user.
func cgroupPlanFor(set profile.Set, f *hostcheck.Facts, p profile.Profile, env Env) (cgroupPlan, error) {
	plan, err := planCgroups(set, f.Cgroup, os.Getenv(scopeEnv) != "")
	if err != nil {
		if p.Required.Has(profile.MemoryLimit) {
			fmt.Fprintf(env.Stderr, "gitbox: cannot apply resource limits: %v\n", err)
			return plan, err
		}
		// Best effort (standard profile): run without, and say so.
		fmt.Fprintf(env.Stderr, "gitbox: NOT ENFORCED in this session: memory, process and CPU limits (%v)\n", err)
	}
	return plan, nil
}
