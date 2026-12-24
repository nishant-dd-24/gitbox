//go:build !windows

package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
	"github.com/nishant-dd-24/gitbox/internal/profile"
)

func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Main(args, Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb})
	return code, out.String(), errb.String()
}

func emptyConfig(t *testing.T) string {
	p := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(p, []byte("{}"), 0o600)
	return p
}

func TestHelpVersionUsage(t *testing.T) {
	// Trusted Mode is built (Phase 18); the help must not say otherwise.
	if _, out, _ := run(t, "--help"); strings.Contains(out, "Not built") || !strings.Contains(out, "outside any sandbox") {
		t.Errorf("--help describes Trusted Mode wrongly:\n%s", out)
	}
	if c, out, _ := run(t, "--help"); c != ExitOK || !strings.Contains(out, "Usage:") {
		t.Fatalf("help: %d %q", c, out)
	}
	if c, out, _ := run(t, "--version"); c != ExitOK || !strings.HasPrefix(out, "gitbox ") {
		t.Fatalf("version: %d %q", c, out)
	}
	if c, _, e := run(t, "--bogus"); c != ExitUsage || !strings.Contains(e, "unknown option") {
		t.Fatalf("usage: %d %q", c, e)
	}
	if c, _, _ := run(t, "--config", "/nonexistent/x.json", "--check"); c != ExitUsage {
		t.Fatalf("missing explicit config: %d", c)
	}
}

type stub struct {
	name string
	caps profile.Set
}

func (s stub) Name() string                 { return s.name }
func (s stub) Detect(context.Context) error { return nil }
func (s stub) Capabilities(context.Context) (backend.Capabilities, error) {
	return backend.Capabilities{Set: s.caps}, nil
}

func TestCheckVerdicts(t *testing.T) {
	saved := registryFunc
	defer func() { registryFunc = saved }()
	if os.Geteuid() == 0 {
		t.Skip("--check refuses root by design; run as an unprivileged user")
	}
	strict, _ := profile.Get(profile.Strict)
	all := profile.Set{}
	for c := range strict.Required {
		all[c] = true
	}
	registryFunc = func(*hostcheck.Facts, *config.Config) backend.Registry {
		return backend.Registry{"bwrap": stub{"bwrap", all}}
	}
	cfg := emptyConfig(t)
	if c, out, _ := run(t, "--check", "--config", cfg); c != ExitOK || !strings.Contains(out, "would use backend bwrap") {
		t.Fatalf("satisfied check: %d\n%s", c, out)
	}
	partial := profile.Set{}
	for c := range all {
		if c != profile.MemoryLimit {
			partial[c] = true
		}
	}
	registryFunc = func(*hostcheck.Facts, *config.Config) backend.Registry {
		return backend.Registry{"bwrap": stub{"bwrap", partial}}
	}
	if c, out, _ := run(t, "--check", "--config", cfg); c != ExitCheckFailed || !strings.Contains(out, "cgroup-memory") {
		t.Fatalf("strict without memory limit must fail: %d\n%s", c, out)
	}
	if c, out, _ := run(t, "--check", "--config", cfg, "--profile", "standard"); c != ExitOK || !strings.Contains(out, "NOT ENFORCED") {
		t.Fatalf("standard must pass and announce: %d\n%s", c, out)
	}
	if c, _, _ := run(t, "--check", "--config", cfg, "--docker"); c != ExitCheckFailed {
		t.Fatalf("docker not in build must fail, not fall back: %d", c)
	}
}

func TestRunRefusesUnsatisfiedProfile(t *testing.T) {
	saved := registryFunc
	defer func() { registryFunc = saved }()
	if os.Geteuid() == 0 {
		if c, _, errOut := run(t, "--config", emptyConfig(t)); c != ExitFailure || !strings.Contains(errOut, "root") {
			t.Fatalf("root must be refused: %d %s", c, errOut)
		}
		return
	}
	registryFunc = func(*hostcheck.Facts, *config.Config) backend.Registry {
		return backend.Registry{"bwrap": stub{"bwrap", profile.Set{}}}
	}
	c, _, errOut := run(t, "--config", emptyConfig(t), "octo/hello")
	if c != ExitFailure || !strings.Contains(errOut, "cannot start a strict session") {
		t.Fatalf("unsatisfied profile must refuse to start: %d\n%s", c, errOut)
	}
	// A backend that satisfies the profile but cannot run sessions in this
	// build is refused rather than substituted.
	strict, _ := profile.Get(profile.Strict)
	registryFunc = func(*hostcheck.Facts, *config.Config) backend.Registry {
		return backend.Registry{"bwrap": stub{"bwrap", strict.Required}}
	}
	if c, _, errOut := run(t, "--config", emptyConfig(t)); c != ExitNotBuiltYet {
		t.Fatalf("stub backend: %d\n%s", c, errOut)
	}
}

// D-050: these numbers are a promise to scripts; changing one is a
// breaking change that needs a decision entry.
func TestExitCodesStable(t *testing.T) {
	if ExitOK != 0 || ExitCheckFailed != 1 || ExitGitbox != 125 ||
		ExitFailure != 125 || ExitUsage != 125 || ExitNotBuiltYet != 125 {
		t.Fatal("exit codes changed")
	}
}

func TestInstallScriptsChoice(t *testing.T) {
	for _, c := range []struct {
		flag, profile string
		want          bool
	}{
		{"", "strict", false}, {"", "standard", true},
		{"on", "strict", true}, {"off", "standard", false},
	} {
		if got := installScripts(c.flag, c.profile); got != c.want {
			t.Errorf("installScripts(%q, %q) = %v, want %v", c.flag, c.profile, got, c.want)
		}
	}
}
