//go:build !windows

package cli

import (
	"context"
	"github.com/nishant-dd-24/gitbox/internal/apparmor"
	"os"

	"fmt"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/backend/container"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/features"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
)

// usage is the help text.
func usage() string { return Usage }

// defaultMode is the mode when --mode is not given.
var defaultMode = ModeIsolated

// runWithoutConfig runs the commands that read no configuration.
func runWithoutConfig(opts *Options, env Env) (code int, done bool) {
	if opts.Mode == ModeManaged {
		sayln(env.Stderr, "gitbox: Managed Mode is only on Windows; use Isolated Mode, or --mode trusted with a path, here. Nothing was started.")
		return ExitUsage, true
	}
	switch opts.Command {
	case CmdAppArmorProfile:
		return runAppArmorProfile(env), true
	case CmdPanic:
		// No configuration is read: an emergency stop must work even
		// when the configuration file is broken.
		return runPanic(env), true
	}
	return 0, false
}

func dispatch(opts *Options, cfg *config.Config, env Env) int {
	if opts.ModeName() == ModeTrusted {
		switch opts.Command {
		case CmdGit:
			return runTrustedGit(context.Background(), opts, cfg, env)
		case CmdRecover:
			// Only list takes a path (mode.go); it only reads.
			return runRecover(opts, cfg, env)
		case CmdActivity:
			return runActivity(opts, cfg, env)
		case CmdUI, CmdRun:
			// There is no shell to open in Trusted Mode: a session is the
			// interface ui.interface names (D-071).
			return runUI(context.Background(), opts, cfg, env)
		}
		// mode.go lets no other command take --mode trusted; should one
		// reach here, stop rather than fall back to Isolated Mode (D-071).
		sayf(env.Stderr, "gitbox: %s has no Trusted Mode; nothing was started\n", opts.Command)
		return ExitUsage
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
