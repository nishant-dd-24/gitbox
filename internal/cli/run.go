package cli

import (
	"context"
	"github.com/nishant-dd-24/gitbox/internal/apparmor"
	"os"

	"fmt"
	"io"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/backend/container"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/features"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
	"github.com/nishant-dd-24/gitbox/internal/version"
)

// Exit codes (D-050, DESIGN "Exit status"). A session otherwise exits
// with its command's own status.
const (
	ExitOK = 0
	// ExitCheckFailed is a result of --check, not a failure: the
	// configured profile cannot run on this host.
	ExitCheckFailed = 1
	// ExitGitbox means Gitbox refused or failed; the first line it printed
	// says why. The three names below mark where; the code is the same so
	// that a script can tell Gitbox's failures from its command's.
	ExitGitbox      = 125
	ExitFailure     = ExitGitbox // runtime failure, failed security requirement
	ExitUsage       = ExitGitbox // invalid arguments or configuration
	ExitNotBuiltYet = ExitGitbox // command exists in the CLI but not in this build
)

// Env carries process-level dependencies so tests can substitute them.
type Env struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	// quiet leaves out explanations that only say what an operation
	// does (ui.explanations false); warnings are always shown (D-062).
	quiet bool
}

// Main runs the CLI and returns the process exit code.
func Main(args []string, env Env) int {
	opts, err := Parse(args)
	if opts != nil {
		opts.Raw = args
	}
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\nRun 'gitbox --help' for usage.\n", err)
		return ExitUsage
	}
	switch opts.Command {
	case CmdHelp:
		fmt.Fprint(env.Stdout, Usage)
		return ExitOK
	case CmdVersion:
		sayln(env.Stdout, version.String())
		return ExitOK
	case CmdAppArmorProfile:
		return runAppArmorProfile(env)
	case CmdExplain:
		return runExplain(opts, env)
	case CmdPanic:
		// No configuration is read: an emergency stop must work even
		// when the configuration file is broken.
		return runPanic(env)
	}
	cfg, err := loadConfig(opts)
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitUsage
	}
	if opts.ModeName() == ModeTrusted {
		switch opts.Command {
		case CmdGit:
			return runTrustedGit(context.Background(), opts, cfg, env)
		case CmdRecover:
			// Only list takes a path (mode.go); it only reads.
			return runRecover(opts, cfg, env)
		case CmdUI, CmdRun:
			// There is no shell to open in Trusted Mode: a session is the
			// interface ui.interface names (D-071).
			return runUI(context.Background(), opts, cfg, env)
		}
		// Parsed and checked (D-071); the rest of Trusted Mode is not built
		// yet (PLAN 18.10): stop rather than fall back to Isolated Mode.
		sayf(env.Stderr, "gitbox: Trusted Mode (%s, sign-in %s) is not built in this version yet; nothing was started\n", opts.Command, signInPolicy(opts, cfg))
		return ExitNotBuiltYet
	}
	switch opts.Command {
	case CmdCheck:
		return runCheck(context.Background(), opts, cfg, env)
	case CmdRun:
		if opts.Edit {
			args, err := editorArgs(cfg, opts.EditPath, os.Getenv)
			if err != nil {
				sayf(env.Stderr, "gitbox: edit: %v\n", err)
				return ExitUsage
			}
			opts.ExecArgs = args
		}
		return runSession(context.Background(), opts, cfg, env)
	case CmdCleanup:
		return runCleanup(env)
	case CmdRecover:
		return runRecover(opts, cfg, env)
	case CmdList:
		return runList(cfg, env)
	case CmdGit:
		return runGit(context.Background(), opts, cfg, env)
	case CmdDestroy:
		return runDestroy(opts, cfg, env)
	case CmdLevel:
		return runLevel(opts, cfg, env)
	case CmdActivity:
		return runActivity(opts, cfg, env)
	case CmdUI:
		return runUI(context.Background(), opts, cfg, env)
	}
	sayf(env.Stderr, "gitbox: %s is not implemented in this build yet\n", opts.Command)
	return ExitNotBuiltYet
}

func loadConfig(opts *Options) (*config.Config, error) {
	path, explicit := opts.ConfigPath, opts.ConfigPath != ""
	if explicit && opts.Command == CmdLevel {
		// `gitbox level LEVEL --config PATH` may create the file.
		return config.Load(path, false)
	}
	if !explicit {
		p, err := config.DefaultPath()
		if err != nil {
			return nil, err
		}
		path = p
	}
	cfg, err := config.Load(path, explicit)
	if err != nil {
		return nil, err
	}
	if opts.Backend != "" {
		cfg.Backend = opts.Backend
	}
	if opts.Profile != "" {
		cfg.Profile = opts.Profile
	}
	return cfg, cfg.Validate()
}

// Registry builds the backends available in this build.
func Registry(f *hostcheck.Facts, cfg *config.Config) backend.Registry {
	return backend.Registry{
		"bwrap":  bwrap.New(f, features.Supervisor),
		"podman": container.New(container.Podman, cfg.Container.Image, f, features.Supervisor),
		"docker": container.New(container.Docker, cfg.Container.Image, f, features.Supervisor),
	}
}

// StaleRemovers are the backends whose sandbox can outlive a killed
// supervisor, by name (D-034 k). The image plays no part in removal.
func StaleRemovers() map[string]backend.StaleRemover {
	out := map[string]backend.StaleRemover{}
	for _, k := range []string{container.Podman, container.Docker} {
		out[k] = container.New(k, "", nil, nil)
	}
	return out
}

// registryFunc is replaced in tests.
var registryFunc = Registry

// runAppArmorProfile prints the AppArmor profile that lets this host's
// bwrap create user namespaces (D-041). It changes nothing itself.
func runAppArmorProfile(env Env) int {
	path, err := apparmor.ResolveBwrap()
	if err == nil {
		var p string
		if p, err = apparmor.Profile(path); err == nil {
			fmt.Fprint(env.Stdout, p)
			return ExitOK
		}
	}
	sayf(env.Stderr, "gitbox: %v\n", err)
	return ExitFailure
}
