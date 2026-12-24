//go:build !windows

package cli

import (
	"context"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"io"
	"os"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
	"github.com/nishant-dd-24/gitbox/internal/profile"
	"github.com/nishant-dd-24/gitbox/internal/version"
)

// runCheck implements `gitbox --check` (SRS §9.2): inspect the host and
// every backend, then report whether the configured backend satisfies the
// configured profile. It creates no session and contacts no network.
func runCheck(ctx context.Context, opts *Options, cfg *config.Config, env Env) int {
	out := env.Stdout
	f := hostcheck.Gather()
	sayf(out, "%s\n\nHost\n", version.String())
	mark := func(ok bool) string {
		if ok {
			return "ok  "
		}
		return "FAIL"
	}
	archDetail := f.Arch
	if f.ArchNote != "" {
		archDetail += " (" + f.ArchNote + ")"
	}
	sayf(out, "  [%s] architecture   %s\n", mark(f.ArchSupported), archDetail)
	sayf(out, "  [info] kernel        %s\n", f.Kernel)
	sayf(out, "  [%s] non-root user  uid %d\n", mark(!f.IsRoot), f.UID)
	if h := f.UserNSHint(); h != "" {
		sayf(out, "  [warn] user namespaces %s\n", h)
	}
	if f.RuntimeErr == nil {
		sayf(out, "  [ok  ] runtime dir    %s\n", f.RuntimeBase)
	} else {
		sayf(out, "  [FAIL] runtime dir    %v\n", f.RuntimeErr)
		for _, c := range f.RuntimeCandidates {
			sayf(out, "                         %s: %s\n", c.Path, c.Reason)
		}
	}
	lvl, txt := upstreamProxyLine(cfg.Network.UpstreamProxy, os.Getenv)
	sayf(out, "  [%-4s] upstream proxy %s\n", lvl, txt)

	reg := registryFunc(f, cfg)
	selected := map[string]backend.Capabilities{}
	for _, name := range backend.AutoOrder {
		sayf(out, "\nBackend %s\n", name)
		b, ok := reg[name]
		if !ok {
			sayf(out, "  [----] not available in this build\n")
			continue
		}
		if err := b.Detect(ctx); err != nil {
			sayf(out, "  [FAIL] %v\n", err)
			continue
		}
		caps, err := b.Capabilities(ctx)
		printFindings(out, caps.Findings)
		if err != nil {
			sayf(out, "  [FAIL] %v\n", err)
			continue
		}
		selected[name] = caps
	}

	sayf(out, "\nVerdicts\n")
	for _, name := range backend.AutoOrder {
		caps, ok := selected[name]
		for _, pn := range []profile.Name{profile.Strict, profile.Standard} {
			p, _ := profile.Get(pn)
			if !ok {
				sayf(out, "  %-6s %-8s unavailable\n", name, pn)
				continue
			}
			sayf(out, "  %-6s %s\n", name, p.Evaluate(caps.Set))
		}
	}

	p, err := profile.Get(profile.Name(cfg.Profile))
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitUsage
	}
	if f.IsRoot {
		sayf(out, "\nResult: Gitbox must not run as root.\n")
		return ExitCheckFailed
	}
	s, err := backend.Select(ctx, reg, cfg.Backend, p)
	if err != nil {
		sayf(out, "\nResult: configured backend %q with profile %s cannot start:\n  %s\n",
			cfg.Backend, cfg.Profile, strings.ReplaceAll(err.Error(), "\n", "\n  "))
		return ExitCheckFailed
	}
	sayf(out, "\nResult: a session would use backend %s, %s\n", s.Backend.Name(), s.Verdict)
	if e := s.Explain(); e != "" {
		sayf(out, "%s\n", e)
	}
	return ExitOK
}

func printFindings(out io.Writer, fs []backend.Finding) {
	for _, f := range fs {
		m := "ok  "
		if !f.OK {
			m = "FAIL"
		}
		sayf(out, "  [%s] %-20s %s\n", m, f.Capability, textsafe.Line(f.Detail, 0))
	}
}
