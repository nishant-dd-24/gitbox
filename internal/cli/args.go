// Package cli implements Gitbox's command line (SRS §9).
package cli

import (
	"errors"
	"fmt"
	"strings"
)

// Command is the top-level action selected on the command line.
type Command int

const (
	CmdRun Command = iota
	CmdCheck
	CmdVersion
	CmdHelp
	CmdDestroy
	CmdCleanup
	CmdPanic
	CmdAppArmorProfile
)

func (c Command) String() string {
	switch c {
	case CmdRun:
		return "run"
	case CmdCheck:
		return "check"
	case CmdVersion:
		return "version"
	case CmdHelp:
		return "help"
	case CmdDestroy:
		return "destroy"
	case CmdCleanup:
		return "cleanup"
	case CmdPanic:
		return "panic"
	case CmdAppArmorProfile:
		return "apparmor-profile"
	}
	return "unknown"
}

// Options is the parsed command line. Empty strings mean "not given".
type Options struct {
	Command    Command
	Backend    string // "bwrap", "docker", "podman", "auto" or "" (use config)
	Repo       string // raw OWNER/REPO; validated by the workspace package
	Profile    string // "strict", "standard" or "" (use config)
	ConfigPath string
	LogFile    string
	Verbose    bool
	// AllowDebugging lets debuggers attach inside this session (D-038);
	// there is deliberately no configuration key for it.
	AllowDebugging bool
	// InstallScripts is "on" or "off" for --install-scripts and
	// --no-install-scripts, or "" for the profile's default (D-044).
	InstallScripts string
	ExecArgs       []string // command to run instead of the interactive shell
	Raw            []string // the arguments as given, for re-execution
}

// ErrUsage marks errors caused by invalid arguments.
var ErrUsage = errors.New("usage")

func usageErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUsage, fmt.Sprintf(format, args...))
}

// Parse parses args (without the program name).
func Parse(args []string) (*Options, error) {
	o := &Options{Command: CmdRun}
	cmdSet := ""
	setCmd := func(flag string, c Command) error {
		if cmdSet != "" && cmdSet != flag {
			return usageErr("%s cannot be combined with %s", flag, cmdSet)
		}
		cmdSet, o.Command = flag, c
		return nil
	}
	setBackend := func(flag, name string) error {
		if o.Backend != "" && o.Backend != name {
			return usageErr("%s conflicts with backend %q chosen earlier", flag, o.Backend)
		}
		o.Backend = name
		return nil
	}

	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			o.ExecArgs = append([]string(nil), args[i+1:]...)
			if len(o.ExecArgs) == 0 {
				return nil, usageErr("-- must be followed by a command")
			}
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			if o.Repo != "" {
				return nil, usageErr("unexpected argument %q (repository already given as %q)", a, o.Repo)
			}
			o.Repo = a
			continue
		}
		name, val, hasVal := strings.Cut(a, "=")
		needVal := func() (string, error) {
			if hasVal {
				if val == "" {
					return "", usageErr("%s needs a value", name)
				}
				return val, nil
			}
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return "", usageErr("%s needs a value", name)
			}
			i++
			return args[i], nil
		}
		noVal := func() error {
			if hasVal {
				return usageErr("%s does not take a value", name)
			}
			return nil
		}
		var err error
		switch name {
		case "--docker", "--podman":
			if err = noVal(); err == nil {
				err = setBackend(name, strings.TrimPrefix(name, "--"))
			}
		case "--backend":
			var v string
			if v, err = needVal(); err == nil {
				switch v {
				case "bwrap", "bubblewrap":
					v = "bwrap"
				case "docker", "podman", "auto":
				default:
					return nil, usageErr("unknown backend %q (want bwrap, docker, podman or auto)", v)
				}
				err = setBackend(name, v)
			}
		case "--profile":
			var v string
			if v, err = needVal(); err == nil {
				if v != "strict" && v != "standard" {
					return nil, usageErr("unknown profile %q (want strict or standard)", v)
				}
				o.Profile = v
			}
		case "--config":
			o.ConfigPath, err = needVal()
		case "--log-file":
			o.LogFile, err = needVal()
		case "--verbose", "-v":
			if err = noVal(); err == nil {
				o.Verbose = true
			}
		case "--allow-debugging":
			if err = noVal(); err == nil {
				o.AllowDebugging = true
			}
		case "--install-scripts", "--no-install-scripts":
			if err = noVal(); err == nil {
				v := "on"
				if name == "--no-install-scripts" {
					v = "off"
				}
				if o.InstallScripts != "" && o.InstallScripts != v {
					err = usageErr("--install-scripts and --no-install-scripts conflict")
				}
				o.InstallScripts = v
			}
		case "--check":
			if err = noVal(); err == nil {
				err = setCmd(name, CmdCheck)
			}
		case "--version":
			if err = noVal(); err == nil {
				err = setCmd(name, CmdVersion)
			}
		case "--help", "-h":
			if err = noVal(); err == nil {
				err = setCmd(name, CmdHelp)
			}
		case "--destroy":
			if err = noVal(); err == nil {
				err = setCmd(name, CmdDestroy)
			}
		case "--cleanup":
			if err = noVal(); err == nil {
				err = setCmd(name, CmdCleanup)
			}
		case "--panic":
			if err = noVal(); err == nil {
				err = setCmd(name, CmdPanic)
			}
		case "--apparmor-profile":
			if err = noVal(); err == nil {
				err = setCmd(name, CmdAppArmorProfile)
			}
		default:
			return nil, usageErr("unknown option %q", a)
		}
		if err != nil {
			return nil, err
		}
	}

	switch o.Command {
	case CmdDestroy:
		if o.Repo == "" {
			return nil, usageErr("--destroy needs OWNER/REPO")
		}
		if len(o.ExecArgs) > 0 {
			return nil, usageErr("--destroy does not run a command")
		}
	case CmdCheck, CmdVersion, CmdHelp, CmdCleanup, CmdPanic, CmdAppArmorProfile:
		if o.Repo != "" || len(o.ExecArgs) > 0 {
			return nil, usageErr("%s does not take a repository or command", cmdSet)
		}
	}
	if o.AllowDebugging && o.Command != CmdRun {
		return nil, usageErr("--allow-debugging only applies to a session")
	}
	if o.InstallScripts != "" && o.Command != CmdRun {
		return nil, usageErr("--install-scripts and --no-install-scripts only apply to a session")
	}
	return o, nil
}

// Usage is the --help text.
const Usage = `gitbox - disposable, isolated development environment

Usage:
  gitbox [options] [OWNER/REPO] [-- COMMAND [ARGS...]]

Backends (default from config, normally bwrap):
  --docker              use rootless Docker
  --podman              use rootless Podman
  --backend NAME        bwrap | docker | podman | auto

Options:
  --profile NAME        strict (default) | standard
  --config PATH         config file (default ~/.config/gitbox/config.json)
  --log-file PATH       also write the session log to PATH (off by default)
  -v, --verbose         debug output
  --allow-debugging     let debuggers (gdb, strace) attach inside this session;
                        off by default, and never set by the config file
  --install-scripts     let package managers run install scripts in this session
  --no-install-scripts  stop them (the default in the strict profile)

Commands:
  --check               inspect host capabilities; no session is created
  --destroy OWNER/REPO  delete a workspace (asks for confirmation)
  --cleanup             remove state left by crashed sessions
  --panic               kill every running Gitbox session and wipe its state
                        (workspaces are kept)
  --apparmor-profile    print an AppArmor profile that lets this host's bwrap
                        use user namespaces (for an administrator to load)
  --version             print version
  -h, --help            this help

With no OWNER/REPO, the "default" workspace is used. Closing the terminal
or exiting the shell destroys the session; the workspace is kept.
`
