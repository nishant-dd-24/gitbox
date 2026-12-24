//go:build !windows

package main

import (
	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/gitprep"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/sandboxinit"
	"github.com/nishant-dd-24/gitbox/internal/shim"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

// internalCommand runs the subcommands that Gitbox starts itself with,
// inside the sandbox. They are not part of the public CLI and take no
// user input beyond their fixed arguments.
func internalCommand(name string, args []string) (code int, ours bool) {
	switch name {
	case "__noop":
		return 0, true
	case "__init":
		return sandboxinit.Main(args), true
	case "__gitprep":
		return gitprep.Main(args), true
	case "__shim":
		return shim.Main(args), true
	case "__snaplist":
		return recovery.ListMain(args), true
	case "__recoverpush":
		return recovery.PushMain(args), true
	case "__gitop":
		return gitop.Main(args), true
	case "__courier":
		return gitop.CourierMain(args), true
	case "__probe":
		return verify.ProbeMain(args, bwrap.InsideBinary), true
	}
	return 0, false
}
