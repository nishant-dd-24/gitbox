package cli

import (
	"fmt"
	"io"
	"sync/atomic"

	"github.com/nishant-dd-24/gitbox/internal/config"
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
	// told, if not nil, is whether a page has said all there is to say, so
	// that nobody has to read the window that Gitbox runs in.
	told *atomic.Bool
}

// byPage is stop for a page's own button.
func (e Env) byPage(stop func()) func() {
	return func() {
		if e.told != nil {
			e.told.Store(true)
		}
		stop()
	}
}

// seen is that the user looks at a page now, and not at this window.
func (e Env) seen() {
	if e.told != nil {
		e.told.Store(true)
	}
}

// notSaid takes back what byPage said.
func (e Env) notSaid() {
	if e.told != nil {
		e.told.Store(false)
	}
}

// Main runs the CLI and returns the process exit code.
func Main(args []string, env Env) int {
	env.told = &atomic.Bool{}
	defer keepWindow(env)()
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
		fmt.Fprint(env.Stdout, usage())
		return ExitOK
	case CmdVersion:
		sayln(env.Stdout, version.String())
		return ExitOK
	case CmdExplain:
		return runExplain(opts, env)
	}
	if code, done := runWithoutConfig(opts, env); done {
		return code
	}
	cfg, err := loadConfig(opts)
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitUsage
	}
	return dispatch(opts, cfg, env)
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
