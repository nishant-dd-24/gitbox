package app

import (
	"sort"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/config"
)

// Screens group operations the way the TUI and the web UI lay them out
// (docs/ui/DESIGN.md views C, D and the recovery notices).
const (
	ScreenWork     = "work"     // changes, checkpoints, upload, get the latest
	ScreenBranches = "branches" // work areas and combining
	ScreenHistory  = "history"  // checkpoints and changing them
	ScreenRecovery = "recovery" // snapshots
)

// Screens lists the screens in their usual order.
var Screens = []string{ScreenWork, ScreenBranches, ScreenHistory, ScreenRecovery}

// Operation is one action a user interface offers (addendum §2, §7.1;
// D-048, D-061). The experience level decides only whether it is shown
// without "More options" and how it is presented; what it checks, what
// it asks and what it keeps are the same at every level (D-024).
type Operation struct {
	ID      string // the CLI's name for it: `gitbox git R ID`, or recover-ID
	Name    string // in plain words, as a beginner sees it
	GitName string // Git's own word for it
	// Command is the Git command it corresponds to, shown to experts
	// (addendum §7.4). Gitbox never runs it on the host (D-022).
	Command string
	Screen  string
	// From is the lowest level that shows it without "More options".
	From string
	// GuidedUpTo is the highest level that gets the guided version:
	// each step explained and the consequences spelled out. Above it,
	// the same steps are shown with less explanation.
	GuidedUpTo string
	// Rewrites is set for operations that change or set aside history
	// or published work (addendum §7). They are never shown as an
	// ordinary undo.
	Rewrites bool
}

var catalog = []Operation{
	{ID: "status", Name: "See what changed", GitName: "status", Command: "git status", Screen: ScreenWork, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "diff", Name: "Compare changes", GitName: "diff", Command: "git diff", Screen: ScreenWork, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "save", Name: "Save a checkpoint", GitName: "commit", Command: "git commit", Screen: ScreenWork, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "upload", Name: "Upload changes", GitName: "push", Command: "git push", Screen: ScreenWork, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "get", Name: "Get the latest changes", GitName: "fetch and fast-forward", Command: "git pull --ff-only", Screen: ScreenWork, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "discard", Name: "Undo changes since the last checkpoint", GitName: "restore", Command: "git restore --staged --worktree", Screen: ScreenWork, From: config.Beginner, GuidedUpTo: config.Beginner},

	{ID: "branches", Name: "See work areas", GitName: "branch list", Command: "git branch --all", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "new-branch", Name: "Start a separate work area", GitName: "branch", Command: "git switch -c", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "switch", Name: "Switch work area", GitName: "switch", Command: "git switch", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "combine", Name: "Combine work", GitName: "merge", Command: "git merge --no-ff", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "conflicts", Name: "See conflicts", GitName: "conflicts", Command: "git diff --name-only --diff-filter=U", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "resolve", Name: "Settle a conflict", GitName: "resolve", Command: "git checkout --ours|--theirs; git add", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "finish", Name: "Finish combining", GitName: "commit / continue", Command: "git merge --continue", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "abort", Name: "Go back to before combining", GitName: "abort", Command: "git merge --abort", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "delete-branch", Name: "Delete a work area", GitName: "branch -d", Command: "git branch -D", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner, Rewrites: true},

	{ID: "log", Name: "See recent checkpoints", GitName: "log", Command: "git log", Screen: ScreenHistory, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "revert", Name: "Undo an earlier checkpoint", GitName: "revert", Command: "git revert", Screen: ScreenHistory, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "reset", Name: "Go back to an earlier checkpoint", GitName: "reset", Command: "git reset --soft|--mixed|--hard", Screen: ScreenHistory, From: config.Advanced, GuidedUpTo: config.Beginner, Rewrites: true},
	{ID: "amend", Name: "Change the last checkpoint", GitName: "commit --amend", Command: "git commit --amend", Screen: ScreenHistory, From: config.Advanced, GuidedUpTo: config.Beginner, Rewrites: true},
	{ID: "copy", Name: "Copy a checkpoint here", GitName: "cherry-pick", Command: "git cherry-pick", Screen: ScreenHistory, From: config.Advanced, GuidedUpTo: config.Beginner},
	{ID: "rearrange", Name: "Rearrange checkpoints", GitName: "interactive rebase", Command: "git rebase --interactive", Screen: ScreenHistory, From: config.Advanced, GuidedUpTo: config.Beginner, Rewrites: true},
	{ID: "replace", Name: "Replace GitHub's copy of this branch", GitName: "force push with lease", Command: "git push --force-with-lease", Screen: ScreenHistory, From: config.Advanced, GuidedUpTo: config.Advanced, Rewrites: true},

	{ID: "recover-list", Name: "See recovery snapshots", Screen: ScreenRecovery, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "recover-show", Name: "See what a snapshot holds", Screen: ScreenRecovery, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "recover-diff", Name: "Compare a snapshot with your files", Screen: ScreenRecovery, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "recover-restore", Name: "Restore a snapshot into a new folder", Screen: ScreenRecovery, From: config.Beginner, GuidedUpTo: config.Beginner},
	{ID: "recover-upload", Name: "Upload a snapshot to a recovery branch", GitName: "push to a new branch", Command: "git push origin HEAD:refs/heads/gitbox/recovery/...", Screen: ScreenRecovery, From: config.Advanced, GuidedUpTo: config.Beginner},
	{ID: "recover-discard", Name: "Delete a snapshot", Screen: ScreenRecovery, From: config.Advanced, GuidedUpTo: config.Beginner, Rewrites: true},
}

// Operations returns every operation, in catalogue order.
func Operations() []Operation { return append([]Operation(nil), catalog...) }

// Lookup returns the operation with this ID.
func Lookup(id string) (Operation, bool) {
	for _, o := range catalog {
		if o.ID == id {
			return o, true
		}
	}
	return Operation{}, false
}

func rank(level string) int {
	for i, l := range config.Levels {
		if l == level {
			return i
		}
	}
	return 0 // an unknown or unchosen level is beginner
}

// ShownAt reports whether level shows the operation without "More
// options".
func (o Operation) ShownAt(level string) bool { return rank(level) >= rank(o.From) }

// GuidedAt reports whether level gets the guided version.
func (o Operation) GuidedAt(level string) bool { return rank(level) <= rank(o.GuidedUpTo) }

// CommandShownAt reports whether level shows the Git command alongside
// (expert, addendum §7.4).
func (o Operation) CommandShownAt(level string) bool {
	return o.Command != "" && level == config.Expert
}

// Visible lists a screen's operations for a level: those it shows, or,
// with more set ("More options" open), all of them.
func Visible(level, screen string, more bool) []Operation {
	var out []Operation
	for _, o := range catalog {
		if o.Screen == screen && (more || o.ShownAt(level)) {
			out = append(out, o)
		}
	}
	return out
}

// Hidden counts the operations "More options" would add to a screen.
func Hidden(level, screen string) int {
	return len(Visible(level, screen, true)) - len(Visible(level, screen, false))
}

// Palette finds operations by any of their words, at every level: the
// command palette reaches everything (D-048). Every word of query must
// appear in the operation's name, Git name or ID; an empty query lists
// all. Matches whose name starts with the query come first.
func Palette(query string) []Operation {
	words := strings.Fields(strings.ToLower(query))
	var out []Operation
	for _, o := range catalog {
		hay := strings.ToLower(o.Name + " " + o.GitName + " " + o.ID)
		ok := true
		for _, w := range words {
			if !strings.Contains(hay, w) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, o)
		}
	}
	q := strings.ToLower(strings.TrimSpace(query))
	sort.SliceStable(out, func(i, j int) bool {
		pi := q != "" && strings.HasPrefix(strings.ToLower(out[i].Name), q)
		pj := q != "" && strings.HasPrefix(strings.ToLower(out[j].Name), q)
		return pi && !pj
	})
	return out
}
