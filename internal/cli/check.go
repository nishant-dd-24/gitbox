package cli

import (
	"context"
	"fmt"
	"io"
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
	fmt.Fprintf(out, "%s\n\nHost\n", version.String())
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
	fmt.Fprintf(out, "  [%s] architecture   %s\n", mark(f.ArchSupported), archDetail)
	fmt.Fprintf(out, "  [info] kernel        %s\n", f.Kernel)
	fmt.Fprintf(out, "  [%s] non-root user  uid %d\n", mark(!f.IsRoot), f.UID)
	if h := f.UserNSHint(); h != "" {
		fmt.Fprintf(out, "  [warn] user namespaces %s\n", h)
	}
	if f.RuntimeErr == nil {
		fmt.Fprintf(out, "  [ok  ] runtime dir    %s\n", f.RuntimeBase)
	} else {
		fmt.Fprintf(out, "  [FAIL] runtime dir    %v\n", f.RuntimeErr)
		for _, c := range f.RuntimeCandidates {
			fmt.Fprintf(out, "                         %s: %s\n", c.Path, c.Reason)
		}
	}

	reg := registryFunc(f, cfg)
	selected := map[string]backend.Capabilities{}
	for _, name := range backend.AutoOrder {
		fmt.Fprintf(out, "\nBackend %s\n", name)
		b, ok := reg[name]
		if !ok {
			fmt.Fprintf(out, "  [----] not available in this build\n")
			continue
		}
		if err := b.Detect(ctx); err != nil {
			fmt.Fprintf(out, "  [FAIL] %v\n", err)
			continue
		}
		caps, err := b.Capabilities(ctx)
		printFindings(out, caps.Findings)
		if err != nil {
			fmt.Fprintf(out, "  [FAIL] %v\n", err)
			continue
		}
		selected[name] = caps
	}

	fmt.Fprintf(out, "\nVerdicts\n")
	for _, name := range backend.AutoOrder {
		caps, ok := selected[name]
		for _, pn := range []profile.Name{profile.Strict, profile.Standard} {
			p, _ := profile.Get(pn)
			if !ok {
				fmt.Fprintf(out, "  %-6s %-8s unavailable\n", name, pn)
				continue
			}
			fmt.Fprintf(out, "  %-6s %s\n", name, p.Evaluate(caps.Set))
		}
	}

	p, err := profile.Get(profile.Name(cfg.Profile))
	if err != nil {
		fmt.Fprintf(env.Stderr, "gitbox: %v\n", err)
		return ExitUsage
	}
	if f.IsRoot {
		fmt.Fprintf(out, "\nResult: Gitbox must not run as root.\n")
		return ExitFailure
	}
	s, err := backend.Select(ctx, reg, cfg.Backend, p)
	if err != nil {
		fmt.Fprintf(out, "\nResult: configured backend %q with profile %s cannot start:\n  %s\n",
			cfg.Backend, cfg.Profile, strings.ReplaceAll(err.Error(), "\n", "\n  "))
		return ExitFailure
	}
	fmt.Fprintf(out, "\nResult: a session would use backend %s, %s\n", s.Backend.Name(), s.Verdict)
	return ExitOK
}

func printFindings(out io.Writer, fs []backend.Finding) {
	for _, f := range fs {
		m := "ok  "
		if !f.OK {
			m = "FAIL"
		}
		fmt.Fprintf(out, "  [%s] %-20s %s\n", m, f.Capability, f.Detail)
	}
}
