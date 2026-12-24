package app

import (
	"fmt"
	"regexp"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// Recorder keeps the activity history (PLAN 14.4, D-063).
type Recorder interface {
	Add(activity.Entry) error
}

var commitID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

func id(s string) string {
	if commitID.MatchString(s) {
		return s
	}
	return ""
}

// record adds what a successful change did to the history. A failure to
// record is reported to RecordFailed and never undoes or fails the
// change, which has already happened.
func (a *App) record(req gitop.Request, r *gitop.Result) {
	if a.Activity == nil || r == nil {
		return
	}
	if e, ok := entryFor(req, r); ok {
		a.add(e)
	}
}

// add keeps an entry, with the time and the copy made before it.
func (a *App) add(e activity.Entry) {
	if a.Activity == nil {
		return
	}
	if a.Copies != nil {
		e.Copy = a.Copies.Before()
	}
	now := time.Now
	if a.Now != nil {
		now = a.Now
	}
	e.Time = now().UTC()
	if err := a.Activity.Add(e); err != nil && a.RecordFailed != nil {
		a.RecordFailed(err)
	}
}

// entryFor describes a change. Reversibility is stated conservatively
// (addendum §8: never imply that every operation is reversible).
func entryFor(req gitop.Request, r *gitop.Result) (activity.Entry, bool) {
	e := activity.Entry{Where: activity.Local, Reversible: activity.Reversible, Files: append([]string(nil), req.Paths...)}
	short := shortID
	moved := func() {
		if m := r.Moved; m != nil {
			e.Branch, e.Before, e.After = m.Branch, id(m.Old), id(m.New)
		}
	}
	combined := func(what, done string) {
		c := r.Combined
		if c == nil {
			return
		}
		e.Branch, e.Before, e.After = c.Branch, id(c.Old), id(c.New)
		if len(c.Conflicts) > 0 {
			e.Stopped = true
			e.Files = append([]string(nil), c.Conflicts...)
			e.Summary = what + " stopped at conflicts in " + count(len(c.Conflicts), "file") + "."
			e.Undo = "Settle them and finish, or abort to go back to before."
			return
		}
		e.Summary = done
		e.Undo = "Go back with reset to " + short(c.Old) + "; Gitbox keeps the checkpoint you leave."
	}
	switch req.Op {
	case gitop.OpCommit:
		e.Op, e.Summary = "save", "Saved a checkpoint."
		if c := r.Commit; c != nil {
			e.Branch, e.After = c.Branch, id(c.ID)
		}
		e.Undo = "Undo its changes with revert, or, before uploading, go back with reset."
	case gitop.OpSwitch:
		moved()
		if req.Create {
			e.Op, e.Summary = "new-branch", fmt.Sprintf("Started the work area %s.", e.Branch)
			e.Undo = "Switch back; the work area can be deleted."
		} else {
			e.Op, e.Summary = "switch", fmt.Sprintf("Switched to %s.", e.Branch)
			e.Undo = "Switch back. Unsaved changes came along."
		}
	case gitop.OpDeleteBranch:
		moved()
		e.Op, e.Summary = "delete-branch", fmt.Sprintf("Deleted the work area %s on this computer.", req.Branch)
		e.Branch = req.Branch
		e.Undo = fmt.Sprintf("Its last checkpoint %s is kept: new-branch %s --from %s brings it back.", short(e.Before), req.Branch, short(e.Before))
		if e.Before == "" {
			e.Reversible, e.Undo = activity.Partly, "Its last checkpoint is kept on this computer."
		}
	case gitop.OpMerge:
		e.Op = "combine"
		from := rev(req.Rev)
		if req.Message != "" {
			from = "GitHub's work"
		}
		combined("Combining "+from, fmt.Sprintf("Combined %s into this branch.", from))
	case gitop.OpResolve:
		e.Op, e.Summary = "resolve", fmt.Sprintf("Settled %s by keeping %s.", count(len(req.Paths), "file"), takeName(req.Take))
		e.Reversible = activity.Partly
		e.Undo = "Abort goes back to before; the recovery snapshot taken first holds the files as they were."
		if s := r.Status; s != nil {
			e.Branch = s.Branch
		}
	case gitop.OpFinish:
		e.Op, e.Summary = "finish", "Finished after settling conflicts."
		if c := r.Commit; c != nil {
			e.Branch, e.After = c.Branch, id(c.ID)
		}
		e.Undo = "Go back with reset to the checkpoint before; Gitbox keeps the one you leave."
	case gitop.OpAbort:
		e.Op, e.Summary = "abort", "Went back to before the operation that stopped at conflicts."
		if c := r.Commit; c != nil {
			e.Branch = c.Branch
		}
		e.Reversible = activity.Partly
		e.Undo = "Files settled before are in the recovery snapshot taken first (gitbox recover)."
	case gitop.OpDiscard:
		e.Op, e.Summary = "discard", "Discarded changes since the last checkpoint."
		if len(req.Paths) == 0 {
			e.Summary = "Discarded the changes to every tracked file since the last checkpoint."
		}
		if s := r.Status; s != nil {
			e.Branch = s.Branch
		}
		e.Reversible = activity.Partly
		e.Undo = "The recovery snapshot taken first holds the changes; gitbox recover restore writes them to a new folder."
	case gitop.OpRevert:
		e.Op = "revert"
		combined("Undoing "+rev(req.Rev), fmt.Sprintf("Recorded a checkpoint that undoes %s.", rev(req.Rev)))
		if !e.Stopped {
			e.Undo = "Revert the new checkpoint, or, before uploading, go back with reset."
		}
	case gitop.OpReset:
		moved()
		mode := req.Mode
		if mode == "" {
			mode = gitop.ResetMixed
		}
		e.Op, e.Summary = "reset", fmt.Sprintf("Moved %s back to %s (%s).", e.Branch, short(e.After), mode)
		e.Undo = fmt.Sprintf("reset %s brings the branch back; Gitbox kept it.", short(e.Before))
		if mode == gitop.ResetKeep {
			e.Summary = "Went back to how it was before."
		}
		if mode == gitop.ResetHard {
			e.Reversible = activity.Partly
			e.Undo += " Unsaved changes it threw away are only in the recovery snapshot taken first."
		}
	case gitop.OpAmend:
		moved()
		e.Op, e.Summary = "amend", "Changed the last checkpoint."
		e.Undo = fmt.Sprintf("reset %s brings the old one back; Gitbox kept it.", short(e.Before))
	case gitop.OpCopy:
		e.Op = "copy"
		combined("Copying "+rev(req.Rev), fmt.Sprintf("Copied %s here.", rev(req.Rev)))
	case gitop.OpRebase:
		e.Op = "rearrange"
		combined("Rearranging", "Rearranged checkpoints.")
		if !e.Stopped {
			e.Undo = fmt.Sprintf("reset %s --hard brings the branch back as it was; Gitbox kept it.", short(e.Before))
		}
	case gitop.OpPull:
		moved()
		e.Op, e.Summary = "get", "Got the latest checkpoints from GitHub."
		if e.Before == e.After {
			return e, false // nothing new
		}
		e.Undo = fmt.Sprintf("reset %s goes back to before.", short(e.Before))
	case gitop.OpPush:
		moved()
		if r.Moved != nil && r.Moved.Old == r.Moved.New {
			return e, false // GitHub already had it
		}
		e.Where, e.Reversible = activity.GitHub, activity.No
		if req.Lease != "" {
			e.Op, e.Summary = "replace", fmt.Sprintf("Replaced GitHub's copy of %s.", e.Branch)
			e.Undo = "Others may already have the old version. GitHub's old checkpoint is kept on this computer, but putting it back means replacing again."
		} else {
			e.Op, e.Summary = "upload", fmt.Sprintf("Uploaded %s to GitHub.", e.Branch)
			e.Undo = "Others may already have it. Revert and upload again to undo its changes; the checkpoints stay in GitHub's history."
		}
	case gitop.OpBringBack:
		moved()
		e.Op, e.Summary = "bring-back", "Brought back a backup from GitHub."
		e.Reversible = activity.Partly
		e.Undo = "The recovery copy taken first holds the files as they were."
	case gitop.OpForgetKept:
		n := 0
		if r.Kept != nil {
			n = len(r.Kept.Commits)
		}
		e.Op, e.Summary = "forget-kept", fmt.Sprintf("Stopped keeping %s Gitbox had kept.", count(n, "checkpoint"))
		e.Reversible = activity.No
		e.Undo = "Git may hold them for a while, but Gitbox no longer keeps them and cannot bring them back."
	default:
		return e, false // reads, and fetching, change nothing the user made
	}
	return e, true
}

// rev is a revision as the user would read it: a commit id shortened.
func rev(r string) string {
	if id(r) != "" {
		return shortID(r)
	}
	return r
}

func takeName(t string) string {
	switch t {
	case gitop.TakeOurs:
		return "your version"
	case gitop.TakeTheirs:
		return "theirs"
	case gitop.TakeBoth:
		return "both"
	}
	return "the edited file"
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// ActivityFacts says where an entry of the history happened and how far
// it can be undone, in words, for every interface to show alike.
func ActivityFacts(e activity.Entry) []string {
	var facts []string
	if e.Branch != "" {
		facts = append(facts, "branch "+e.Branch)
	}
	if e.Where == activity.GitHub {
		facts = append(facts, "reached GitHub")
	} else {
		facts = append(facts, "on this computer only")
	}
	switch {
	case e.Stopped:
		facts = append(facts, "stopped part-way, still in progress")
	case e.Reversible == activity.Reversible:
		facts = append(facts, "can be undone")
	case e.Reversible == activity.Partly:
		facts = append(facts, "can be partly undone")
	default:
		facts = append(facts, "cannot be fully undone")
	}
	return facts
}
