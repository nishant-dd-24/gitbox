package cli

import (
	"regexp"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/config"
)

// Modes (D-071, D-086). Isolated is the default and takes OWNER/REPO (or
// nothing, for the default workspace); Trusted takes a path to a
// repository on this computer. Managed is Windows' only mode and the
// default there; it takes OWNER/REPO or the project's folder. Nothing
// infers a mode from the operand.
const (
	ModeIsolated = "isolated"
	ModeTrusted  = "trusted"
	ModeManaged  = "managed"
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
					return "", false, nil, usageErr("--mode needs a value: isolated or trusted, or managed on Windows")
				}
				i++
				val = args[i]
			}
			if val != ModeIsolated && val != ModeTrusted && val != ModeManaged {
				return "", false, nil, usageErr("unknown mode %q (want isolated or trusted, or managed on Windows)", val)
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
		mode = defaultMode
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
	case CmdDestroy:
		if defaultMode != ModeManaged { // on Linux it is about Isolated workspaces
			if given {
				return usageErr("--mode applies to a session, gitbox ui, git, activity and recover list")
			}
			return nil
		}
	default:
		if given {
			return usageErr("--mode applies to a session, gitbox ui, git, activity and recover list")
		}
		return nil
	}

	if mode == ModeManaged {
		return applyManaged(o, operand)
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

// applyManaged is applyMode for Managed Mode. A folder goes into
// TrustedPath; OWNER/REPO stays where it is.
func applyManaged(o *Options, operand *string) error {
	switch {
	case o.Edit:
		return usageErr("gitbox edit has no place in Managed Mode; Visual Studio and your other editors open the files directly")
	case len(o.ExecArgs) > 0:
		return usageErr("Managed Mode has no shell to run a command in; your own tools run as they always do")
	case o.AllowDebugging, o.InstallScripts != "", o.Backend != "", o.Profile != "":
		return usageErr("Managed Mode has no sandbox, so the options for one do not apply")
	case *operand == "" && (o.Command == CmdRecover || o.Command == CmdRun || o.Command == CmdUI && o.Web):
		return nil // of all projects, or of the one that the user is asked for
	case *operand == "" || *operand == "default":
		return usageErr("Managed Mode needs a project: OWNER/REPO, or the folder it is in. 'gitbox --list' shows those on this PC")
	case isPathOperand(*operand) || strings.Contains(*operand, `\`) || len(*operand) > 1 && (*operand)[1] == ':':
		o.TrustedPath, *operand = *operand, ""
	case !ownerRepoRE.MatchString(*operand):
		return usageErr("%q is neither OWNER/REPO nor a folder such as C:\\Users\\you\\source\\repos\\project", *operand)
	}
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

// ModeName is the mode in force: Mode, or this system's default when
// none was given.
func (o *Options) ModeName() string {
	if o.Mode == "" {
		return defaultMode
	}
	return o.Mode
}
