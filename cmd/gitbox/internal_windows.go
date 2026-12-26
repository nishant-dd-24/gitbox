package main

import (
	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/vstudio"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// internalCommand runs the subcommands that Gitbox starts itself with for
// each step in a managed project. They are not part of the public CLI.
func internalCommand(name string, args []string) (code int, ours bool) {
	switch name {
	case courier.Command:
		return courier.Main(), true
	case "__gitop":
		return gitop.Main(args), true
	case "__snaplist":
		return recovery.ListMain(args), true
	case "__vs":
		return vstudio.Main(args), true
	case "__folder":
		return winsys.FolderMain(), true
	}
	// Not a helper: this one asks the courier. It works as well without.
	_ = winsys.CloseThisProcess()
	return 0, false
}
