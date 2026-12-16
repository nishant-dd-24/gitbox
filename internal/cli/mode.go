package cli

import (
	"regexp"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/config"
)

// Modes (D-071). Isolated is the default and takes OWNER/REPO (or
// nothing, for the default workspace); Trusted takes a path to a
// repository on this computer. Nothing infers a mode from the operand.
const (
	ModeIsolated = "isolated"
	ModeTrusted  = "trusted"
)

// Sign-in policies in Trusted Mode (D-078, D-079).
const (
	SignInSession        = "session"
	SignInEveryOperation = "every-operation"
)

// takeMode removes --mode and --sign-in-every-time from the arguments
// before the first "--", so that every command parses them the same way.
// mode is "" when --mode was not given.
func takeMode(args []string) (mode string, every bool, rest []string, err error) {
	rest = make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		name, val, hasVal := strings.Cut(a, "=")
		switch name {
		case "--mode":
			if !hasVal {
				if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
					return "", false, nil, usageErr("--mode needs a value: isolated or trusted")
				}
				i++
				val = args[i]
			}
			if val != ModeIsolated && val != ModeTrusted {
				return "", false, nil, usageErr("unknown mode %q (want isolated or trusted)", val)
			}
			if mode != "" && mode != val {
				return "", false, nil, usageErr("--mode %s conflicts with --mode %s given earlier", val, mode)
			}
			mode = val
		case "--sign-in-every-time":
			if hasVal {
				return "", false, nil, usageErr("--sign-in-every-time does not take a value")
			}
			every = true
		default:
			rest = append(rest, a)
		}
	}
	return mode, every, rest, nil
}

// isPathOperand reports whether s is written as a path: absolute, or
// starting with ".", ".." or "~". Only these forms are paths; anything
// else is a workspace name, so "src/app" is never read as a directory.
func isPathOperand(s string) bool {
	switch s {
	case ".", "..", "~":
		return true
	}
	for _, p := range []string{"/", "./", "../", "~/"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// ownerRepoRE matches the shape of OWNER/REPO, for a clearer refusal.
var ownerRepoRE = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)

// applyMode checks the mode against the parsed command (D-071) and moves a
// Trusted operand into TrustedPath.
func applyMode(o *Options, mode string, every bool) error {
	given := mode != ""
	o.Mode = mode
	if mode == "" {
		mode = ModeIsolated
	}
	if every && mode != ModeTrusted {
		return usageErr("--sign-in-every-time only applies with --mode trusted")
	}
	o.SignInEveryTime = every

	operand := &o.Repo
	switch o.Command {
	case CmdRun, CmdGit, CmdUI, CmdActivity:
	case CmdRecover:
		operand = &o.Recover.Repo
		if mode == ModeTrusted && o.Recover.Action != "list" {
			return usageErr("--mode trusted applies to recover list; snapshots are named by their id")
		}
	default:
		if given {
			return usageErr("--mode applies to a session, gitbox ui, git, activity and recover list")
		}
		return nil
	}

	if mode == ModeIsolated {
		if o.Edit && isPathOperand(*operand) {
			return usageErr("edit needs a workspace first: gitbox edit OWNER/REPO|default %s", *operand)
		}
		if isPathOperand(*operand) {
			return usageErr("%q is a path; Isolated Mode takes OWNER/REPO. To work on a repository on this computer, add --mode trusted: gitbox --mode trusted %s", *operand, *operand)
		}
		return nil
	}

	switch {
	case o.Edit:
		return usageErr("gitbox edit is Isolated Mode only; in Trusted Mode your own editor opens the files directly")
	case len(o.ExecArgs) > 0:
		return usageErr("Trusted Mode has no shell to run a command in; your own tools run outside any sandbox")
	case o.AllowDebugging:
		return usageErr("--allow-debugging only applies to an Isolated session")
	case o.InstallScripts != "":
		return usageErr("--install-scripts and --no-install-scripts only apply to an Isolated session")
	case *operand == "" || *operand == "default":
		return usageErr("Trusted Mode needs the path to a repository on this computer, such as gitbox --mode trusted ~/code/project")
	case !isPathOperand(*operand):
		if ownerRepoRE.MatchString(*operand) {
			return usageErr("%q is OWNER/REPO; Trusted Mode takes a path. Drop --mode trusted for an Isolated session, or write the path as ./%s", *operand, *operand)
		}
		return usageErr("%q is not written as a path; Trusted Mode takes one that starts with /, ./, ../ or ~/", *operand)
	}
	o.TrustedPath, *operand = *operand, ""
	return nil
}

// signInPolicy is the Trusted sign-in policy for this command:
// --sign-in-every-time, else trusted.sign_in, else "session" (D-079).
// A backend that cannot keep a courier forces every-operation later, when
// the session starts (D-078 b).
func signInPolicy(o *Options, cfg *config.Config) string {
	if o.SignInEveryTime {
		return SignInEveryOperation
	}
	return cfg.TrustedSignInPolicy()
}

// ModeName is the mode in force: Mode, or Isolated when none was given.
func (o *Options) ModeName() string {
	if o.Mode == "" {
		return ModeIsolated
	}
	return o.Mode
}
