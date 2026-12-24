// Package cli implements Gitbox's command line (SRS §9).
package cli

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/config"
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
	CmdRecover
	CmdList
	CmdGit
	CmdLevel
	CmdExplain
	CmdActivity
	CmdUI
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
	case CmdRecover:
		return "recover"
	case CmdList:
		return "list"
	case CmdGit:
		return "git"
	case CmdLevel:
		return "level"
	case CmdExplain:
		return "explain"
	case CmdActivity:
		return "activity"
	case CmdUI:
		return "ui"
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
	// Recover holds `gitbox recover`'s arguments.
	Recover RecoverArgs
	// Git holds `gitbox git`'s arguments.
	Git GitArgs
	// Level is `gitbox level`'s level, or "" to show it (and, on a
	// terminal, ask).
	Level string
	// Explain is `gitbox explain`'s word, or "" for the list.
	Explain string
	// ActivityLimit is `gitbox activity --limit` (0 is 30).
	ActivityLimit int
	// Web, UIPort and NoOpen are `gitbox ui --web [--ui-port N]
	// [--no-open]`: the web interface instead of ui.interface, on a
	// fixed port (0 is a free one), without opening a browser.
	Web    bool
	UIPort int
	NoOpen bool
	// Edit is `gitbox edit OWNER/REPO|default [PATH]`: a session that
	// runs the terminal editor on PATH (D-070); EditPath is "" for the
	// workspace itself.
	Edit     bool
	EditPath string
	// Mode is --mode: ModeIsolated, ModeTrusted, or "" when not given,
	// which is Isolated (D-071); ModeName gives the mode in force.
	Mode string
	// TrustedPath is the repository path in Trusted Mode, as given; Repo
	// is then "".
	TrustedPath string
	// SignInEveryTime is --sign-in-every-time (D-079): sign in for each
	// fetch and upload instead of once for the session.
	SignInEveryTime bool
}

// GitArgs are the arguments of `gitbox git` (PLAN 13.2): read-only Git
// operations on a workspace, each run in its own sandbox.
type GitArgs struct {
	Action string // one of the actions in the usage text
	Keep   string // resolve: "mine", "theirs" or "edited"
	Parent int    // revert: the side of a merge commit to keep
	Mode   string // reset: "soft", "mixed" or "hard" ("" is mixed)
	// Replace: upload replaces GitHub's copy of the branch (a force push
	// with a lease), after a review and the branch name typed.
	Replace bool
	Branch  string   // new-branch, switch, delete-branch: the branch
	From    string   // new-branch: where it starts ("" is the current checkpoint)
	Rev     string   // log: where to start ("" is the current commit); combine: what comes in; revert, reset: the checkpoint
	Limit   int      // log: how many commits (0 is 20)
	Staged  bool     // diff: what the next checkpoint would hold
	Paths   []string // diff: the files to show; save: the files to save; conflicts, resolve: the files
	// Message is save's description (-m); without it the user is asked,
	// with a suggestion.
	Message string
	// Steps: rearrange's new arrangement, one token per checkpoint as
	// listed (1 is the oldest): "N" or "keep:N", "drop:N", "fold:N",
	// "join:N". Empty lists the checkpoints.
	Steps []string
	// Bring-back, delete-backup: the number from the list of backups.
	// Forget-kept: the numbers from the kept list, or every one older
	// than OlderThan, or All.
	Which     []int
	OlderThan time.Duration
	All       bool
}

// parseAge reads an age such as 30d, 12h or 90m: at least a minute, at
// most ten years.
func parseAge(v string) (time.Duration, error) {
	var d time.Duration
	var err error
	if n, found := strings.CutSuffix(v, "d"); found {
		var days int
		if days, err = strconv.Atoi(n); err == nil {
			d = time.Duration(days) * 24 * time.Hour
		}
	} else {
		d, err = time.ParseDuration(v)
	}
	if err != nil || d < time.Minute || d > 3650*24*time.Hour {
		return 0, usageErr("--older-than takes an age such as 30d, 12h or 90m")
	}
	return d, nil
}

// stepRE is one rearrange step.
var stepRE = regexp.MustCompile(`^((keep|drop|fold|join):)?[1-9][0-9]{0,3}$`)

// RecoverArgs are the arguments of `gitbox recover` (PLAN 9.12).
type RecoverArgs struct {
	Action    string // "list", "show", "diff", "restore", "discard" or "upload"
	Repo      string // list: OWNER/REPO, "default", or "" for every workspace
	ID        string // show, diff, restore, discard: the snapshot
	With      string // diff: another snapshot instead of the workspace
	Files     bool   // diff: list files only
	Sensitive bool   // diff: also show the contents of sensitive files
	To        string // restore: the new directory
	Yes       bool   // discard: do not ask
}

// ErrUsage marks errors caused by invalid arguments.
var ErrUsage = errors.New("usage")

func usageErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUsage, fmt.Sprintf(format, args...))
}

// Parse parses args (without the program name).
func Parse(args []string) (*Options, error) {
	mode, every, rest, err := takeMode(args)
	if err != nil {
		return nil, err
	}
	o, err := parse(rest)
	if err != nil {
		return nil, err
	}
	if err := applyMode(o, mode, every); err != nil {
		return nil, err
	}
	return o, nil
}

func parse(args []string) (*Options, error) {
	if len(args) > 0 && args[0] == "recover" {
		return parseRecover(args[1:])
	}
	if len(args) > 0 && args[0] == "git" {
		return parseGit(args[1:])
	}
	if len(args) > 0 && args[0] == "level" {
		return parseLevel(args[1:])
	}
	if len(args) > 0 && args[0] == "activity" {
		return parseActivity(args[1:])
	}
	if len(args) > 0 && args[0] == "ui" {
		return parseUI(args[1:])
	}
	if len(args) > 0 && args[0] == "explain" {
		for _, a := range args[1:] {
			if strings.HasPrefix(a, "-") {
				return nil, usageErr("explain: unknown option %q", a)
			}
		}
		w := strings.Join(args[1:], " ")
		if len(w) > 100 {
			return nil, usageErr("explain: too long")
		}
		return &Options{Command: CmdExplain, Explain: w}, nil
	}
	edit := len(args) > 0 && args[0] == "edit"
	if edit {
		args = args[1:]
	}
	o := &Options{Command: CmdRun, Edit: edit}
	pathSet := false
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
		if a == "--" && edit {
			// Only a path can follow: one that starts with "-".
			if len(args) != i+2 || pathSet || o.Repo == "" {
				return nil, usageErr("edit: -- must come after OWNER/REPO and be followed by one path")
			}
			o.EditPath, pathSet = args[i+1], true
			break
		}
		if a == "--" {
			o.ExecArgs = append([]string(nil), args[i+1:]...)
			if len(o.ExecArgs) == 0 {
				return nil, usageErr("-- must be followed by a command")
			}
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			if edit && o.Repo != "" && !pathSet {
				o.EditPath, pathSet = a, true
				continue
			}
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
		case "--list":
			if err = noVal(); err == nil {
				err = setCmd(name, CmdList)
			}
		case "--panic":
			if err = noVal(); err == nil {
				err = setCmd(name, CmdPanic)
			}
		case "--apparmor-profile":
			if err = noVal(); err == nil {
				err = setCmd(name, CmdAppArmorProfile)
			}
		case "--no-open": // Windows, where opening a project is a page
			if err = noVal(); err == nil && defaultMode != ModeManaged {
				err = usageErr("unknown option %q", a)
			}
			o.NoOpen, o.Web = true, true
		default:
			return nil, usageErr("unknown option %q", a)
		}
		if err != nil {
			return nil, err
		}
	}
	if o.NoOpen && o.Command != CmdRun {
		return nil, usageErr("--no-open goes with a project to open")
	}

	if edit {
		if o.Command != CmdRun {
			return nil, usageErr("edit cannot be combined with %s", cmdSet)
		}
		if o.Repo == "" {
			return nil, usageErr("edit needs a workspace: OWNER/REPO or default, then the file")
		}
		if o.Repo == "default" {
			o.Repo = ""
		}
		if pathSet {
			if _, err := editPath(o.EditPath); err != nil {
				return nil, usageErr("edit: %v", err)
			}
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
	case CmdCheck, CmdVersion, CmdHelp, CmdCleanup, CmdPanic, CmdAppArmorProfile, CmdList:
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

// parseRecover parses `gitbox recover [ACTION] [ARGS] [OPTIONS]`.
// parseLevel parses `gitbox level [LEVEL] [--config PATH]`.
func parseLevel(args []string) (*Options, error) {
	o := &Options{Command: CmdLevel}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, val, hasVal := strings.Cut(a, "=")
		switch {
		case name == "--config":
			if !hasVal {
				if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
					return nil, usageErr("--config needs a value")
				}
				i++
				val = args[i]
			}
			if val == "" {
				return nil, usageErr("--config needs a value")
			}
			o.ConfigPath = val
		case strings.HasPrefix(a, "-"):
			return nil, usageErr("level: unknown option %q", a)
		case o.Level != "":
			return nil, usageErr("level takes one level, got %q and %q", o.Level, a)
		case !config.ValidLevel(a):
			return nil, usageErr("unknown experience level %q (want beginner, advanced or expert)", a)
		default:
			o.Level = a
		}
	}
	return o, nil
}

// parseActivity parses `gitbox activity [OWNER/REPO|default] [--limit N]`.
func parseActivity(args []string) (*Options, error) {
	o := &Options{Command: CmdActivity}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, val, hasVal := strings.Cut(a, "=")
		value := func() (string, error) {
			if !hasVal {
				if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
					return "", usageErr("%s needs a value", name)
				}
				i++
				val = args[i]
			}
			if val == "" {
				return "", usageErr("%s needs a value", name)
			}
			return val, nil
		}
		var err error
		switch {
		case name == "--config":
			o.ConfigPath, err = value()
		case name == "--limit":
			var v string
			if v, err = value(); err == nil {
				n, cerr := strconv.Atoi(v)
				if cerr != nil || n < 1 || n > activityMaxLimit {
					err = usageErr("--limit needs a number from 1 to %d", activityMaxLimit)
				}
				o.ActivityLimit = n
			}
		case strings.HasPrefix(a, "-"):
			err = usageErr("activity: unknown option %q", a)
		case o.Repo != "":
			err = usageErr("activity takes one workspace, got %q and %q", o.Repo, a)
		default:
			o.Repo = a
		}
		if err != nil {
			return nil, err
		}
	}
	if o.Repo == "" {
		return nil, usageErr("activity needs a workspace: OWNER/REPO or default")
	}
	return o, nil
}

// activityMaxLimit bounds `gitbox activity --limit`.
const activityMaxLimit = 2000

func parseRecover(args []string) (*Options, error) {
	o := &Options{Command: CmdRecover}
	r := &o.Recover
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, val, hasVal := strings.Cut(a, "=")
		value := func() (string, error) {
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
		var err error
		switch {
		case name == "--config":
			o.ConfigPath, err = value()
		case name == "--to":
			r.To, err = value()
		case name == "--with":
			r.With, err = value()
		case a == "--files":
			r.Files = true
		case a == "--sensitive":
			r.Sensitive = true
		case a == "--yes":
			r.Yes = true
		case name == "--profile":
			if o.Profile, err = value(); err == nil && o.Profile != "strict" && o.Profile != "standard" {
				err = usageErr("unknown profile %q (want strict or standard)", o.Profile)
			}
		case name == "--log-file":
			o.LogFile, err = value()
		case a == "-v" || a == "--verbose":
			o.Verbose = true
		case strings.HasPrefix(a, "-"):
			err = usageErr("unknown option %q for recover", a)
		default:
			pos = append(pos, a)
		}
		if err != nil {
			return nil, err
		}
	}
	if len(pos) == 0 {
		pos = []string{"list"}
	}
	r.Action, pos = pos[0], pos[1:]
	switch r.Action {
	case "list":
		if len(pos) > 1 {
			return nil, usageErr("recover list takes at most one workspace")
		}
		if len(pos) == 1 {
			r.Repo = pos[0]
		}
	case "show", "diff", "restore", "discard", "upload":
		if len(pos) != 1 {
			return nil, usageErr("recover %s needs one snapshot id", r.Action)
		}
		r.ID = pos[0]
	default:
		return nil, usageErr("unknown recover action %q (want list, show, diff, restore, discard or upload)", r.Action)
	}
	if r.To != "" && r.Action != "restore" {
		return nil, usageErr("--to only applies to recover restore")
	}
	if r.Yes && r.Action != "discard" {
		return nil, usageErr("--yes only applies to recover discard")
	}
	if (r.With != "" || r.Files || r.Sensitive) && r.Action != "diff" {
		return nil, usageErr("--with, --files and --sensitive only apply to recover diff")
	}
	if (o.Profile != "" || o.LogFile != "") && r.Action != "upload" {
		return nil, usageErr("--profile and --log-file only apply to recover upload")
	}
	return o, nil
}

// Usage is the --help text.
const Usage = `gitbox - disposable, isolated development environment

Usage:
  gitbox [options] [OWNER/REPO] [-- COMMAND [ARGS...]]
  gitbox --mode trusted [options] PATH

Modes (nothing guesses a mode from what you type):
  --mode isolated       the default: a GitHub repository, OWNER/REPO, in a
                        sandbox on this computer
  --mode trusted        a repository on this computer, given as a path that
                        starts with /, ./, ../ or ~/; your own editor and
                        tools work on it, outside any sandbox, and Gitbox
                        handles Git and sign-in. Takes the same place as
                        OWNER/REPO in ui, git, activity and recover list;
                        not in edit. See docs/USER-GUIDE.md, Trusted Mode
  --sign-in-every-time  with --mode trusted: sign in for each fetch and
                        upload instead of once for the session (also
                        trusted.sign_in: "every-operation" in the config)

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
  --list                list workspaces, with running sessions and snapshots
  --destroy OWNER/REPO  delete a workspace (asks for confirmation); its
                        recovery snapshots are kept
  --cleanup             remove state left by crashed sessions
  --panic               kill every running Gitbox session and wipe its state
                        (workspaces are kept)
  ui OWNER/REPO|default [--web [--ui-port N] [--no-open]]
                        open the interface ui.interface names: the terminal
                        interface unless set otherwise (needs 80x24 or more);
                        --web opens the web interface on 127.0.0.1 instead,
                        on port N if given (and nowhere else if it is taken),
                        and --no-open only prints how to sign in
  edit OWNER/REPO|default [PATH]
                        open a terminal editor on PATH inside a sandboxed
                        session: the editor key in the configuration, or
                        the first of $VISUAL, $EDITOR, nvim, vim, vi and
                        nano the sandbox has
  level [beginner|advanced|expert]
                        show the experience level, or change it; it decides
                        what Gitbox shows and explains, never what is allowed
  explain [WORD]        explain a Git word or a Gitbox operation in plain
                        words, with the technical detail
  activity OWNER/REPO|default [--limit N]
                        what Gitbox changed in a workspace, newest first:
                        where it happened and how far it can be undone
  --apparmor-profile    print an AppArmor profile that lets this host's bwrap
                        use user namespaces (for an administrator to load)
  recover [list [OWNER/REPO|default]]
                        list recovery snapshots and interrupted sessions
  recover show ID       what a snapshot holds
  recover diff ID [--with ID2] [--files] [--sensitive]
                        compare a snapshot with the workspace (or with
                        snapshot ID2); contents of sensitive files are
                        shown only with --sensitive
  recover restore ID [--to DIR]
                        write a verified snapshot into a new directory
                        (default ~/gitbox/restored/REPO-ID); nothing is
                        overwritten
  recover discard ID [--yes]
                        delete a snapshot (asks for confirmation)
  recover upload ID [--profile P] [--log-file F]
                        after review, push a snapshot to a new branch
                        gitbox/recovery/SESSION/ID (sensitive files stay out)
  git OWNER/REPO|default status
                        changed files, the branch and what is not uploaded
  git OWNER/REPO|default log [REV] [--limit N]
                        the latest checkpoints (commits), newest first
  git OWNER/REPO|default branches
                        local and remote branches
  git OWNER/REPO|default diff [--staged] [-- PATH...]
                        the changes not yet in a checkpoint (or, --staged,
                        what the next checkpoint would hold)
  git OWNER/REPO|default save [-m TEXT] [-- PATH...]
                        review and save a checkpoint (commit) of the
                        chosen files, or of every changed file; asks first,
                        and takes a recovery snapshot before saving
  git OWNER/REPO|default new-branch NAME [--from REV]
                        start a separate work area (branch) and switch to it
  git OWNER/REPO|default switch NAME
                        switch branches; warns first about unsaved changes
  git OWNER/REPO|default delete-branch NAME
                        delete a branch on this computer after a yes; one
                        with work no other branch has needs its name typed,
                        and its last checkpoint is kept
  git OWNER/REPO|default combine REV
                        review and combine (merge) another branch into this
                        one; asks first; stops at conflicts for you to settle
  git OWNER/REPO|default conflicts [PATH]
                        list the files still to settle, or show both
                        versions of one
  git OWNER/REPO|default resolve --keep mine|theirs|both|edited -- PATH...
                        settle files: keep one side, or both with yours
                        first where both changed something, or the file as
                        you edited it (refused while conflict markers
                        remain)
  git OWNER/REPO|default finish | abort
                        record the combination, or go back to before it
  git OWNER/REPO|default discard [-- PATH...]
                        put changed files back as at the last checkpoint
                        (new files are deleted); asks first, after a
                        recovery snapshot
  git OWNER/REPO|default revert REV [--parent N]
                        record a new checkpoint that undoes REV; history
                        is kept; a merge needs the side to keep
  git OWNER/REPO|default reset REV [--soft|--mixed|--hard]
                        move this branch back to REV (mixed keeps your
                        changes); asks first and keeps the checkpoint it
                        leaves; --hard throws unsaved changes away and
                        needs the branch name typed
  git OWNER/REPO|default amend [-m TEXT] [-- PATH...]
                        change the last checkpoint's description, add
                        changed files to it, or both; asks first, keeps
                        the checkpoint it replaces, says if it is on GitHub
  git OWNER/REPO|default copy REV [--parent N]
                        make REV's changes again on this branch, as a new
                        checkpoint by the same author (cherry-pick); a
                        merge needs the side to copy; conflicts as combine
  git OWNER/REPO|default rearrange REV [STEP...]
                        change the order of the checkpoints after REV,
                        leave some out (drop:N) or fold one into the one
                        before (fold:N, join:N) (rebase); without steps,
                        lists them numbered; asks first, keeps the branch
                        as it was; conflicts as combine
  git OWNER/REPO|default kept
                        list the old checkpoints Gitbox kept when a reset,
                        delete, amend, rearrange or replace moved past them
  git OWNER/REPO|default forget-kept N...|--older-than AGE|--all
                        stop keeping the kept checkpoints chosen by their
                        number in that list, by age (30d, 12h) or all;
                        lists them and needs their count typed
  git OWNER/REPO upload  review and upload the current branch's checkpoints
                        to GitHub; asks first, never overwrites newer work
  git OWNER/REPO upload --replace
                        replace GitHub's copy of the branch with yours
                        (a force push with a lease): checks GitHub, lists
                        what leaves it, keeps that here, needs the branch
                        name typed; nothing changes if GitHub moved since
  git OWNER/REPO get     get the latest checkpoints from GitHub into the
                        current branch; only when nothing would be combined
                        or overwritten, after a recovery snapshot
                        git also takes --profile, --log-file and --config;
                        Git runs in a sandbox; only upload and get reach
                        GitHub, through the broker, after sign-in
  --version             print version
  -h, --help            this help

With no OWNER/REPO, the "default" workspace is used. Closing the terminal
or exiting the shell destroys the session; the workspace is kept.
`

// parseGit parses `gitbox git OWNER/REPO|default ACTION [ARGS] [OPTIONS]`.
func parseGit(args []string) (*Options, error) {
	o := &Options{Command: CmdGit}
	g := &o.Git
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			g.Paths = append([]string{}, args[i+1:]...)
			break
		}
		name, val, hasVal := strings.Cut(a, "=")
		value := func() (string, error) {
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
		var err error
		switch {
		case name == "--config":
			o.ConfigPath, err = value()
		case name == "--profile":
			if o.Profile, err = value(); err == nil && o.Profile != "strict" && o.Profile != "standard" {
				err = usageErr("unknown profile %q (want strict or standard)", o.Profile)
			}
		case name == "--log-file":
			o.LogFile, err = value()
		case name == "-m" || name == "--message":
			g.Message, err = value()
		case name == "--from":
			g.From, err = value()
		case name == "--parent":
			var v string
			if v, err = value(); err == nil {
				if n, cerr := strconv.Atoi(v); cerr != nil || n < 1 || n > 64 {
					err = usageErr("--parent must be a number from 1 to 64")
				} else {
					g.Parent = n
				}
			}
		case a == "--soft" || a == "--mixed" || a == "--hard":
			if g.Mode != "" {
				err = usageErr("choose one of --soft, --mixed and --hard")
			}
			g.Mode = a[2:]
		case name == "--keep":
			if g.Keep, err = value(); err == nil && keepTake[g.Keep] == "" {
				err = usageErr("unknown --keep %q (want mine, theirs, both or edited)", g.Keep)
			}
		case name == "--limit":
			var v string
			if v, err = value(); err == nil {
				if n, cerr := strconv.Atoi(v); cerr != nil || n < 1 || n > 500 {
					err = usageErr("--limit must be a number from 1 to 500")
				} else {
					g.Limit = n
				}
			}
		case a == "--staged":
			g.Staged = true
		case a == "--all":
			g.All = true
		case name == "--older-than":
			var v string
			if v, err = value(); err == nil {
				g.OlderThan, err = parseAge(v)
			}
		case a == "--replace":
			g.Replace = true
		case a == "-v" || a == "--verbose":
			o.Verbose = true
		case strings.HasPrefix(a, "-"):
			err = usageErr("unknown option %q for git", a)
		default:
			pos = append(pos, a)
		}
		if err != nil {
			return nil, err
		}
	}
	if len(pos) < 2 {
		return nil, usageErr("git needs a workspace (OWNER/REPO or default) and an action (status, log, branches, diff, save, upload, get, new-branch, switch, delete-branch, combine, conflicts, resolve, finish, abort, discard, revert, reset, amend, copy, rearrange, kept or forget-kept)")
	}
	o.Repo, g.Action, pos = pos[0], pos[1], pos[2:]
	if o.Repo == "default" {
		o.Repo = ""
	}
	switch g.Action {
	case "status", "branches", "upload", "get", "finish", "abort", "kept":
		if len(pos) > 0 {
			return nil, usageErr("git %s takes no arguments", g.Action)
		}
	case "log":
		if len(pos) > 1 {
			return nil, usageErr("git log takes at most one revision")
		}
		if len(pos) == 1 {
			g.Rev = pos[0]
		}
	case "new-branch", "switch", "delete-branch":
		if len(pos) != 1 {
			return nil, usageErr("git %s takes one branch name", g.Action)
		}
		g.Branch = pos[0]
	case "combine", "revert", "reset", "copy":
		if len(pos) != 1 {
			return nil, usageErr("git %s takes one branch or checkpoint", g.Action)
		}
		g.Rev = pos[0]
	case "rearrange":
		if len(pos) < 1 {
			return nil, usageErr("git rearrange takes the checkpoint to start after, then the new order: git %s rearrange REV [STEP...]", workspaceName(o.Repo))
		}
		g.Rev, g.Steps = pos[0], pos[1:]
		for _, st := range g.Steps {
			if !stepRE.MatchString(st) {
				return nil, usageErr("unknown step %q (want N, keep:N, drop:N, fold:N or join:N, with N from the list)", st)
			}
		}
	case "conflicts", "resolve":
		if len(pos) > 0 {
			g.Paths = append(pos, g.Paths...)
		}
		if g.Action == "conflicts" && len(g.Paths) > 1 {
			return nil, usageErr("git conflicts shows one file at a time")
		}
		if g.Action == "resolve" && (len(g.Paths) == 0 || g.Keep == "") {
			return nil, usageErr("git resolve needs --keep mine|theirs|both|edited and the files: git %s resolve --keep mine -- PATH...", workspaceName(o.Repo))
		}
	case "forget-kept":
		for _, p := range pos {
			n, cerr := strconv.Atoi(p)
			if cerr != nil || n < 1 || n > 500 {
				return nil, usageErr("git forget-kept takes numbers from the kept list (git %s kept)", workspaceName(o.Repo))
			}
			g.Which = append(g.Which, n)
		}
		modes := 0
		for _, m := range []bool{len(g.Which) > 0, g.OlderThan > 0, g.All} {
			if m {
				modes++
			}
		}
		if modes != 1 {
			return nil, usageErr("git forget-kept takes numbers from the kept list, --older-than AGE or --all (one of them)")
		}
	case "diff", "save", "discard", "amend":
		if g.Action == "amend" && g.Message == "" && len(g.Paths) == 0 {
			return nil, usageErr("git amend needs -m TEXT, files after --, or both")
		}
		if len(pos) > 0 {
			return nil, usageErr("put the files after --: git %s %s -- PATH...", o.Repo, g.Action)
		}
	case "backups", "bring-back", "delete-backup", "databases", "copy-database", "make-database":
		if defaultMode != ModeManaged {
			return nil, usageErr("git %s is for Managed Mode, on Windows", g.Action)
		}
		if g.Action == "backups" || g.Action == "databases" {
			if len(pos) > 0 {
				return nil, usageErr("git %s takes no arguments", g.Action)
			}
			break
		}
		n := 0
		if len(pos) == 1 {
			n, _ = strconv.Atoi(pos[0])
		}
		if n < 1 {
			list := "backups"
			if strings.HasSuffix(g.Action, "database") {
				list = "databases"
			}
			return nil, usageErr("git %s takes a number from the list (git %s %s)", g.Action, workspaceName(o.Repo), list)
		}
		g.Which = []int{n}
	default:
		return nil, usageErr("unknown git action %q (want status, log, branches, diff, save, upload, get, new-branch, switch, delete-branch, combine, conflicts, resolve, finish, abort, discard, revert, reset, amend, copy, rearrange, kept or forget-kept)", g.Action)
	}
	if g.Message != "" && g.Action != "save" && g.Action != "amend" {
		return nil, usageErr("-m only applies to git save and git amend")
	}
	if g.From != "" && g.Action != "new-branch" {
		return nil, usageErr("--from only applies to git new-branch")
	}
	if g.Parent != 0 && g.Action != "revert" && g.Action != "copy" {
		return nil, usageErr("--parent only applies to git revert and git copy")
	}
	if g.Mode != "" && g.Action != "reset" {
		return nil, usageErr("--soft, --mixed and --hard only apply to git reset")
	}
	if g.Keep != "" && g.Action != "resolve" {
		return nil, usageErr("--keep only applies to git resolve")
	}
	if g.Replace && g.Action != "upload" {
		return nil, usageErr("--replace only applies to git upload")
	}
	if g.Limit != 0 && g.Action != "log" {
		return nil, usageErr("--limit only applies to git log")
	}
	if (g.All || g.OlderThan != 0) && g.Action != "forget-kept" {
		return nil, usageErr("--all and --older-than only apply to git forget-kept")
	}
	if g.Staged && g.Action != "diff" {
		return nil, usageErr("--staged only applies to git diff")
	}
	if len(g.Paths) > 0 && g.Action != "diff" && g.Action != "save" && g.Action != "conflicts" && g.Action != "resolve" && g.Action != "discard" && g.Action != "amend" {
		return nil, usageErr("files only apply to git diff, save, amend, discard, conflicts and resolve")
	}
	return o, nil
}
