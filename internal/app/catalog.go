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

// LevelSummary says, in a line, what each experience level shows
// (addendum §2). The level is presentation only (D-024).
var LevelSummary = map[string]string{
	config.Beginner: "save, upload, get the latest, undo and recover, each guided",
	config.Advanced: "adds amend, rearrange, reset and replacing GitHub's copy",
	config.Expert:   "everything, with Git's own names and the sandbox's settings",
}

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
	// Explain says in plain words what it does (addendum §9). Warns
	// marks an explanation that states what is lost or set aside; it
	// is shown even with ui.explanations off (D-062).
	Explain string
	Warns   bool
	// Technical is the optional detail: what Git does, and what Gitbox
	// adds around it.
	Technical string
}

// recoveryTechnical is the detail shared by the snapshot operations.
const recoveryTechnical = "Recovery snapshots are copies of the workspace's files, not Git commits. They are kept outside the sandbox in Gitbox's state directory, stored by content, and checked when read."

var catalog = []Operation{
	{ID: "status", Name: "See what changed", GitName: "status", Command: "git status", Screen: ScreenWork, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: "Shows the files you changed, added or deleted since the last checkpoint, and how this branch compares with GitHub's copy as last checked.",
		Technical: "git status in the sandbox. Ignored files are not listed. GitHub's copy is as of the last upload or get latest; nothing is fetched."},
	{ID: "diff", Name: "Compare changes", GitName: "diff", Command: "git diff", Screen: ScreenWork, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: "Shows the lines you changed since the last checkpoint, or, for staged files, what the next checkpoint would hold.",
		Technical: "git diff (or git diff --cached) in the sandbox, read-only. Lines are escaped before they are shown."},
	{ID: "save", Name: "Save a checkpoint", GitName: "commit", Command: "git commit", Screen: ScreenWork, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: ExplainCheckpoint,
		Technical: "git add of the chosen files, then git commit, in the sandbox, after a recovery snapshot. The name and email are the project's own, or else yours from this computer's git config --global. The project's own hooks run inside the sandbox."},
	{ID: "upload", Name: "Upload changes", GitName: "push", Command: "git push", Screen: ScreenWork, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: ExplainUpload,
		Technical: "git push of this branch through Gitbox's broker, never forced. The broker refuses deleting branches, tags and Gitbox's own refs."},
	{ID: "get", Name: "Get the latest changes", GitName: "fetch and fast-forward", Command: "git pull --ff-only", Screen: ScreenWork, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: ExplainGetLatest,
		Technical: "git fetch through the broker, then a fast-forward only. When both sides have new work it stops and changes nothing."},
	{ID: "discard", Name: "Undo changes since the last checkpoint", GitName: "restore", Command: "git restore --staged --worktree", Screen: ScreenWork, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: ExplainDiscard, Warns: true,
		Technical: "git restore of tracked files (index too); new files named are taken out of the index and deleted. A recovery snapshot comes first. Ignored and conflicted files are refused."},

	{ID: "branches", Name: "See work areas", GitName: "branch list", Command: "git branch --all", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: "Lists the work areas (branches) on this computer and on GitHub, as last checked.",
		Technical: "Reads the local and remote-tracking branches in the sandbox (git for-each-ref), read-only."},
	{ID: "new-branch", Name: "Start a separate work area", GitName: "branch", Command: "git switch -c", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: ExplainBranch,
		Technical: "git switch -c NAME, from the current checkpoint or the one given. Unsaved changes come along."},
	{ID: "switch", Name: "Switch work area", GitName: "switch", Command: "git switch", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: "Moves you to another work area. Changes you have not saved come along when they can; when they would be overwritten, Gitbox stops and says so.",
		Technical: "git switch NAME in the sandbox, after a recovery snapshot."},
	{ID: "combine", Name: "Combine work", GitName: "merge", Command: "git merge --no-edit", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: ExplainCombine,
		Technical: "git merge --no-edit in the sandbox, after a recovery snapshot. A fast-forward stays a fast-forward. Conflicts leave the merge in progress until finish or abort."},
	{ID: "conflicts", Name: "See conflicts", GitName: "conflicts", Command: "git diff --name-only --diff-filter=U", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: "Lists the files both sides changed in the same place, and shows both versions of one.",
		Technical: "Reads each side from Git's index (stages 2 and 3), at most 1 MiB each; lines are escaped."},
	{ID: "resolve", Name: "Settle a conflict", GitName: "resolve", Command: "git checkout --ours|--theirs; git add", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: "Settles a conflicting file: keep your version, theirs, or the file as you edited it. A file still holding conflict markers is refused.",
		Technical: "Writes the chosen side from Git's index, or keeps the edited file, then marks it settled (git add), after a recovery snapshot. Every file is checked before any is settled."},
	{ID: "finish", Name: "Finish combining", GitName: "commit / continue", Command: "git merge --continue", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: "Records the combination once every file is settled.",
		Technical: "git commit (or git rebase --continue, git cherry-pick --continue), refused while any file conflicts."},
	{ID: "abort", Name: "Go back to before combining", GitName: "abort", Command: "git merge --abort", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: "Goes back to before the combination. Files you already settled go back too; the recovery snapshot taken first keeps them.", Warns: true,
		Technical: "git merge --abort (or the rebase, revert or cherry-pick equivalent)."},
	{ID: "delete-branch", Name: "Delete a work area", GitName: "branch -d", Command: "git branch -D", Screen: ScreenBranches, From: config.Beginner, GuidedUpTo: config.Beginner, Rewrites: true, Explain: "Deletes a work area on this computer. Its last checkpoint is kept, so its work can be brought back; GitHub's copy is not touched.", Warns: true,
		Technical: "git branch -D after keeping the branch's commit at refs/gitbox/deleted/ on this computer. Never uploaded."},

	{ID: "log", Name: "See recent checkpoints", GitName: "log", Command: "git log", Screen: ScreenHistory, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: "Lists the latest checkpoints on this branch, newest first.",
		Technical: "git log in the sandbox, read-only."},
	{ID: "revert", Name: "Undo an earlier checkpoint", GitName: "revert", Command: "git revert", Screen: ScreenHistory, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: ExplainRevert,
		Technical: "git revert in the sandbox, after a recovery snapshot. For a combination, -m N keeps side N."},
	{ID: "reset", Name: "Go back to an earlier checkpoint", GitName: "reset", Command: "git reset --soft|--mixed|--hard", Screen: ScreenHistory, From: config.Advanced, GuidedUpTo: config.Beginner, Rewrites: true, Explain: ExplainReset, Warns: true,
		Technical: "git reset --soft, --mixed (the default) or --hard, after keeping the commit left at refs/gitbox/reset/ on this computer. Untracked files are not touched."},
	{ID: "amend", Name: "Change the last checkpoint", GitName: "commit --amend", Command: "git commit --amend", Screen: ScreenHistory, From: config.Advanced, GuidedUpTo: config.Beginner, Rewrites: true, Explain: ExplainAmend, Warns: true,
		Technical: "git commit --amend, after keeping the old commit at refs/gitbox/rewritten/ on this computer."},
	{ID: "copy", Name: "Copy a checkpoint here", GitName: "cherry-pick", Command: "git cherry-pick", Screen: ScreenHistory, From: config.Advanced, GuidedUpTo: config.Beginner, Explain: ExplainCopy,
		Technical: "git cherry-pick, keeping the author. For a combination, -m N keeps side N."},
	{ID: "rearrange", Name: "Rearrange checkpoints", GitName: "interactive rebase", Command: "git rebase --interactive", Screen: ScreenHistory, From: config.Advanced, GuidedUpTo: config.Beginner, Rewrites: true, Explain: ExplainRearrange, Warns: true,
		Technical: "git rebase --interactive with the steps written for Git's sequence editor, after keeping the branch at refs/gitbox/rewritten/ on this computer. A checkpoint that ends up empty is dropped."},
	{ID: "replace", Name: "Replace GitHub's copy of this branch", GitName: "force push with lease", Command: "git push --force-with-lease", Screen: ScreenHistory, From: config.Advanced, GuidedUpTo: config.Advanced, Rewrites: true, Explain: ExplainReplace, Warns: true,
		Technical: "git push --force-with-lease through the broker, leased on GitHub's commit as you reviewed it. GitHub's old commit is kept at refs/gitbox/replaced/ on this computer. Branch protection on GitHub still applies."},

	{ID: "recover-list", Name: "See recovery snapshots", Screen: ScreenRecovery, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: "Lists the copies of your files Gitbox kept, newest first, and sessions that were interrupted.",
		Technical: recoveryTechnical},
	{ID: "recover-show", Name: "See what a snapshot holds", Screen: ScreenRecovery, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: "Shows which files a snapshot holds and which it left out.",
		Technical: recoveryTechnical},
	{ID: "recover-diff", Name: "Compare a snapshot with your files", Screen: ScreenRecovery, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: "Compares a snapshot with your files now, or with another snapshot. Files that look like secrets are named but not shown unless you ask.",
		Technical: recoveryTechnical},
	{ID: "recover-restore", Name: "Restore a snapshot into a new folder", Screen: ScreenRecovery, From: config.Beginner, GuidedUpTo: config.Beginner, Explain: "Writes a snapshot's files into a new folder. Nothing existing is overwritten.",
		Technical: recoveryTechnical},
	{ID: "recover-upload", Name: "Upload a snapshot to a recovery branch", GitName: "push to a new branch", Command: "git push origin HEAD:refs/heads/gitbox/recovery/...", Screen: ScreenRecovery, From: config.Advanced, GuidedUpTo: config.Beginner, Explain: "Uploads a snapshot to a new branch on GitHub after you review it. Files that look like secrets stay out.",
		Technical: "A new commit of the snapshot's files pushed through the broker to gitbox/recovery/SESSION/ID, which must not exist yet."},
	{ID: "recover-discard", Name: "Delete a snapshot", Screen: ScreenRecovery, From: config.Advanced, GuidedUpTo: config.Beginner, Rewrites: true, Explain: "Deletes a snapshot. It cannot be brought back.", Warns: true,
		Technical: recoveryTechnical},

	{ID: "kept", Name: "See kept checkpoints", GitName: "for-each-ref refs/gitbox/", Command: "git for-each-ref refs/gitbox/", Screen: ScreenRecovery, From: config.Beginner, GuidedUpTo: config.Beginner,
		Explain:   "Lists the checkpoints Gitbox kept when a branch moved away from them: after going back, deleting a work area, changing or rearranging checkpoints, or replacing GitHub's copy.",
		Technical: "git for-each-ref over refs/gitbox/reset/, deleted/, rewritten/ and replaced/ in the sandbox, read-only, with git rev-list to count what only each one holds."},
	{ID: "forget-kept", Name: "Forget kept checkpoints", GitName: "update-ref -d", Command: "git update-ref -d", Screen: ScreenRecovery, From: config.Advanced, GuidedUpTo: config.Beginner, Rewrites: true, Warns: true,
		Explain:   "Stops keeping checkpoints you choose. One that no branch and not GitHub holds can then be cleaned away by Git, and Gitbox cannot bring it back.",
		Technical: "git update-ref -d for each chosen ref under refs/gitbox/, only while it still points at the commit listed, after a recovery snapshot. Gitbox never runs git gc itself."},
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

// Glossary explains Git's words in plain ones (addendum §2.1: "Git
// terminology must remain accessible through optional explanations").
var Glossary = map[string]string{
	"commit":            "A checkpoint: a saved version of the project you can always come back to.",
	"branch":            "A separate work area: a line of checkpoints that does not change the others until you combine them.",
	"merge":             "Combining: bringing the checkpoints of one branch into another.",
	"conflict":          "Both sides changed the same place in a file, so Git cannot combine them by itself. Nothing is lost; you choose what to keep.",
	"push":              "Uploading: sending your checkpoints to GitHub.",
	"fetch":             "Looking at GitHub for checkpoints others uploaded, without changing your files.",
	"pull":              "Getting the latest: fetching, then bringing the new checkpoints into your branch.",
	"fast-forward":      "Moving your branch ahead to the newer checkpoints when you have none of your own in between, so nothing needs combining.",
	"remote":            "The copy of the project on GitHub.",
	"head":              "The checkpoint you are on now.",
	"staging":           "Choosing which changes go into the next checkpoint.",
	"revert":            "Undoing an earlier checkpoint by recording a new one that reverses it. History is kept.",
	"reset":             "Moving a branch back to an earlier checkpoint. The checkpoints after it leave the branch.",
	"amend":             "Changing the last checkpoint. Git records a new one in its place.",
	"cherry-pick":       "Copying one checkpoint's changes onto another branch as a new checkpoint.",
	"rebase":            "Recording a branch's checkpoints again, in a new order or on a new starting point. They become new checkpoints.",
	"force push":        "Replacing GitHub's copy of a branch with yours, even when GitHub's has checkpoints yours does not. Those checkpoints leave the branch there.",
	"force-with-lease":  "A force push that is refused if GitHub's copy changed since you last looked. It narrows the risk; it does not remove it.",
	"recovery snapshot": "A copy of your files Gitbox keeps outside the sandbox, so work survives a crash. It is not a Git commit.",
}

// Explain returns the plain explanation of an operation for a user who
// chose whether to see explanations, and whether it must be shown
// anyway because it says what is lost or set aside (D-062).
func Explain(id string, explanations bool) string {
	o, ok := Lookup(id)
	if !ok || (!explanations && !o.Warns) {
		return ""
	}
	return o.Explain
}
