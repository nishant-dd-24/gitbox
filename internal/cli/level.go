package cli

import (
	"bufio"
	"os"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/pty"
)

// levelSummary says, in a line, what each experience level shows
// (addendum §2). The level is presentation only (D-024).
var levelSummary = map[string]string{
	config.Beginner: "save, upload, get the latest, undo and recover, each guided",
	config.Advanced: "adds amend, rearrange, reset and replacing GitHub's copy",
	config.Expert:   "everything, with Git's own names and the sandbox's settings",
}

// runLevel shows the experience level, or changes it (PLAN 14.1). With
// no level given on a terminal it asks, which is how the level is first
// chosen; the TUI asks the same at its first start.
func runLevel(opts *Options, cfg *config.Config, env Env) int {
	path := opts.ConfigPath
	if path == "" {
		p, err := config.DefaultPath()
		if err != nil {
			sayf(env.Stderr, "gitbox: %v\n", err)
			return ExitGitbox
		}
		path = p
	}
	level := opts.Level
	if level == "" {
		sayf(env.Stdout, "Experience level: %s\n\n", cfg.UI.String())
		for i, l := range config.Levels {
			sayf(env.Stdout, "  %d  %-9s %s\n", i+1, l, levelSummary[l])
		}
		sayln(env.Stdout, "\nThe level changes what Gitbox shows and how it explains it. It never changes")
		sayln(env.Stdout, "what the sandbox allows, what is checked, or what needs your yes.")
		f, ok := env.Stdin.(*os.File)
		if !ok || !pty.IsTerminal(f.Fd()) {
			sayln(env.Stdout, "Change it with: gitbox level beginner|advanced|expert")
			return ExitOK
		}
		sayf(env.Stdout, "\nChoose 1, 2 or 3, or press Enter to keep %s: ", cfg.UI.Level())
		line, _ := bufio.NewReader(env.Stdin).ReadString('\n')
		switch a := strings.ToLower(strings.TrimSpace(line)); a {
		case "":
			if cfg.UI.Experience != "" {
				sayln(env.Stdout, "Unchanged.")
				return ExitOK
			}
			level = config.Beginner
		case "1", "2", "3":
			level = config.Levels[a[0]-'1']
		default:
			if !config.ValidLevel(a) {
				sayf(env.Stderr, "gitbox: %q is not 1, 2 or 3; nothing changed\n", a)
				return ExitUsage
			}
			level = a
		}
	}
	if level == cfg.UI.Experience {
		sayf(env.Stdout, "The experience level is already %s.\n", level)
		return ExitOK
	}
	if err := config.SetExperience(path, level); err != nil {
		sayf(env.Stderr, "gitbox: the level was not changed: %v\n", err)
		return ExitGitbox
	}
	sayf(env.Stdout, "Experience level: %s (saved in %s)\n", level, path)
	return ExitOK
}
