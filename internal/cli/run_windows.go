package cli

import (
	"context"

	"github.com/nishant-dd-24/gitbox/internal/config"
)

// usage is the help text. The one for Linux describes commands and modes
// that Windows does not have.
func usage() string { return windowsUsage }

const windowsUsage = `Gitbox saves the versions of a project and keeps it on GitHub, beside
Visual Studio. Most people open it from the Start menu and need nothing below.

Usage:
  gitbox                            choose a project to open
  gitbox OWNER/REPO | FOLDER        open a project; one that is not on this PC is
                                    downloaded first. It opens in your browser.
  gitbox --list                     the projects on this PC, and whether GitHub has them
  gitbox --destroy OWNER/REPO | FOLDER
                                    take a project off this PC, once GitHub has all of it

If something went wrong:
  gitbox recover list | show | diff | restore | discard
                                    the copies that Gitbox keeps on this PC
  gitbox git OWNER/REPO backups     your earlier backups on GitHub; bring-back N and
                                    delete-backup N take a number from that list
  gitbox activity OWNER/REPO        what Gitbox changed, and how to undo it

For people who know Git:
  gitbox git OWNER/REPO | FOLDER OPERATION
                                    one Git operation; 'gitbox explain' names them all
  gitbox git OWNER/REPO databases   the databases in App_Data; copy-database N makes a
                                    copy that goes to GitHub, make-database N the reverse
  gitbox explain [WORD]             what a word or an operation means
  gitbox level [beginner|advanced|expert]
                                    how much Gitbox shows

Options for opening a project:
  --no-open                         print the way to the page and open no browser
  --config PATH                     another configuration file
  --help, --version

Ctrl-C stops Gitbox. Your files stay as they are.
`

// defaultMode is the mode when --mode is not given: Windows has only this.
var defaultMode = ModeManaged

// runWithoutConfig refuses every command that Windows does not have,
// before anything is read or written. There is no weaker way that such a
// command falls back to.
func runWithoutConfig(opts *Options, env Env) (code int, done bool) {
	refuse := func(what string) (int, bool) {
		sayf(env.Stderr, "gitbox: %s is not available on Windows yet; nothing was started or changed\n", what)
		return ExitNotBuiltYet, true
	}
	if m := opts.ModeName(); m != ModeManaged {
		sayf(env.Stderr, "gitbox: %s Mode is only on Linux; Windows has Managed Mode. Nothing was started.\n", map[string]string{ModeIsolated: "Isolated", ModeTrusted: "Trusted"}[m])
		return ExitUsage, true
	}
	switch opts.Command {
	case CmdLevel, CmdRun, CmdUI, CmdGit, CmdActivity, CmdList, CmdDestroy:
		return 0, false
	case CmdRecover:
		if opts.Recover.Action == "upload" {
			return refuse("recover upload")
		}
		return 0, false
	}
	return refuse(opts.Command.String())
}

func dispatch(opts *Options, cfg *config.Config, env Env) int {
	ctx := context.Background()
	switch opts.Command {
	case CmdLevel:
		return runLevel(opts, cfg, env)
	case CmdRun, CmdUI:
		if opts.Repo == "" && opts.TrustedPath == "" {
			return runManagedHome(ctx, opts, cfg, env)
		}
		return runManagedUI(ctx, opts, cfg, env)
	case CmdGit:
		return runManagedGit(ctx, opts, cfg, env)
	case CmdActivity:
		return runManagedActivity(opts, env)
	case CmdList:
		return runManagedList(env)
	case CmdRecover:
		return runManagedRecover(opts, env)
	case CmdDestroy:
		return runManagedDestroy(ctx, opts, cfg, env)
	}
	sayf(env.Stderr, "gitbox: %s is not implemented in this build yet\n", opts.Command)
	return ExitNotBuiltYet
}
