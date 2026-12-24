//go:build !windows

package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/session"
)

// sessionRunner runs each Git operation as its own session (D-053).
type sessionRunner struct {
	p *session.Params
}

func (r *sessionRunner) RunGit(ctx context.Context, c app.Call) ([]byte, error) {
	var out []byte
	p := *r.p
	p.GitOp = &session.GitOp{Name: c.Name, Request: c.Request, Write: c.Write, Network: c.Network, Result: &out}
	code, err := session.Run(ctx, p)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("the Git helper exited with status %d", code)
	}
	return out, nil
}

// runGit implements `gitbox git` (PLAN 13.2).
func runGit(ctx context.Context, opts *Options, cfg *config.Config, env Env) int {
	p, done, code := prepareSession(ctx, opts, cfg, env)
	if p == nil {
		return code
	}
	defer done()
	a := &app.App{Repo: opts.Repo, Runner: &sessionRunner{p: p}, Identity: hostIdentity()}
	if l := openActivity(cfg, opts.Repo, env); l != nil {
		a.Activity, a.RecordFailed = l, activityFailed(env)
	}
	env.quiet = !cfg.UI.Explanations
	return gitActions(ctx, a, opts.Repo, opts.Git, env)
}

// runTrustedGit is `gitbox git --mode trusted PATH OP` (D-071): one
// operation in its own Trusted session.
func runTrustedGit(ctx context.Context, opts *Options, cfg *config.Config, env Env) int {
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, append(hangup(), os.Interrupt, syscall.SIGTERM)...)
	defer signal.Stop(sig)
	s, code := openTrusted(ctx, opts, cfg, env)
	if s == nil {
		return code
	}
	env.quiet = !cfg.UI.Explanations
	code = untilSignal(sig, env, func(env Env) int { return gitActions(ctx, s.app(), s.target(), opts.Git, env) })
	if c := s.close(ctx, true); c >= 0 && code == ExitOK {
		code = c
	}
	return code
}

// hostIdentity is the user's name and email from the host's global Git
// configuration: the user's own file, never the workspace (D-022), read
// with no repository in reach. Nil when either is unset or unusable.
func hostIdentity() *gitop.Identity {
	get := func(key string) string {
		c := exec.Command("git", "config", "--global", "--get", key)
		c.Dir = "/"
		c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
		out, err := c.Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	id := &gitop.Identity{Name: get("user.name"), Email: get("user.email")}
	if !id.Valid() {
		return nil
	}
	return id
}

// hangup is SIGHUP, which a closed terminal sends, unless Gitbox was
// started with it ignored (nohup), which then stays so.
func hangup() []os.Signal {
	if signal.Ignored(syscall.SIGHUP) {
		return nil
	}
	return []os.Signal{syscall.SIGHUP}
}
