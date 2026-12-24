package cli

import (
	"os"

	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/pty"
	"github.com/nishant-dd-24/gitbox/internal/tui"
	"github.com/nishant-dd-24/gitbox/internal/tui/theme"
	"github.com/nishant-dd-24/gitbox/internal/version"
)

// settingsPath is the configuration file that the interfaces save the
// chosen level in.
func settingsPath(opts *Options) (string, error) {
	if opts.ConfigPath != "" {
		return opts.ConfigPath, nil
	}
	return config.DefaultPath()
}

func webSettingsOf(cfg *config.Config, path string) webSettings {
	return webSettings{
		level: cfg.UI.Level(), chosen: cfg.UI.Experience != "", explain: cfg.UI.Explanations,
		idle: cfg.Auth.Idle(),
		save: func(level string) error { return config.SetExperience(path, level) },
	}
}

const needsTerminal = "gitbox: the terminal interface needs a terminal; the commands in 'gitbox --help' work without one"

// terminalOf is the terminal that Gitbox runs in, or nil, nil when its
// input or output is something else.
func terminalOf(env Env) (in, out *os.File) {
	in, _ = env.Stdin.(*os.File)
	out, _ = env.Stdout.(*os.File)
	if in == nil || out == nil || !pty.IsTerminal(in.Fd()) || !pty.IsTerminal(out.Fd()) {
		return nil, nil
	}
	return in, out
}

// tuiOptions is what the terminal interface needs in every mode.
func tuiOptions(cfg *config.Config, path, name string, notes *tui.Notes, in, out *os.File) tui.Options {
	envv := os.Environ()
	return tui.Options{
		Repo:  name,
		Level: cfg.UI.Level(), LevelChosen: cfg.UI.Experience != "",
		SaveLevel: func(level string) error { return config.SetExperience(path, level) },
		Explain:   cfg.UI.Explanations,
		Profile:   theme.Detect(envv, true),
		Version:   version.String(),
		Notes:     notes,
		In:        in, Out: out, Env: envv,
	}
}

func replayNotes(n *tui.Notes, env Env) {
	for _, l := range n.All() {
		sayf(env.Stderr, "gitbox: %s\n", l)
	}
}
