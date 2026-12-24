package app

import (
	"context"
	"fmt"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// Plain descriptions of the ways to undo (addendum §7).
const (
	ExplainDiscard = "Discarding puts files back as they were at the last checkpoint. Files that are new since then are deleted. A recovery snapshot is taken first, so this can be undone with gitbox recover."
	ExplainRevert  = "Reverting records a new checkpoint that undoes the changes of an earlier one. History is kept: the earlier checkpoint stays, and the new one can be uploaded like any other."
	ExplainReset   = "Resetting moves this branch back to an earlier checkpoint, so the checkpoints after it leave the branch. Gitbox keeps the one you leave, so they can be brought back."
	// ExplainHardReset is shown for a hard reset, which is never offered
	// as an ordinary undo (addendum §7.3).
	ExplainHardReset = "A hard reset also puts every file back as it was at that checkpoint: changes you have not saved are thrown away. Only the recovery snapshot taken first keeps them."
)

// busy refuses an operation while a combination or a revert is in
// progress.
func busy(st *gitop.Status) error {
	switch {
	case st.Merging != "":
		return inProgressProblem("A combination")
	case st.Reverting != "":
		return inProgressProblem("An undo (revert)")
	case st.Copying != "":
		return inProgressProblem("Copying a checkpoint")
	case st.Rearranging != "":
		return inProgressProblem("Rearranging checkpoints")
	}
	return nil
}

// DiscardPlan is what discarding would change.
type DiscardPlan struct {
	Reviewed // the state the review read (Trusted Mode)
	Files    []gitop.File
	// Untouched counts new files Git does not track that are left alone
	// because they were not named.
	Untouched int
}

// PlanDiscard reviews discarding paths or, when none are given, the
// changes to every file Git tracks. New files Git does not track yet
// (a .env, say) are deleted only when named. Only files with changes can
// be named.
func (a *App) PlanDiscard(ctx context.Context, paths []string) (*DiscardPlan, error) {
	rv, err := a.review(ctx)
	if err != nil {
		return nil, err
	}
	p, err := a.planDiscard(ctx, paths)
	return withReview(p, rv, err)
}

func (a *App) planDiscard(ctx context.Context, paths []string) (*DiscardPlan, error) {
	st, err := a.Status(ctx)
	if err != nil {
		return nil, err
	}
	if err := busy(st); err != nil {
		return nil, err
	}
	byPath := map[string]gitop.File{}
	for _, f := range st.Files {
		byPath[f.Path] = f
	}
	p := &DiscardPlan{}
	if len(paths) == 0 {
		for _, f := range st.Files {
			if f.Kind == gitop.KindUntracked {
				p.Untouched++
			} else {
				p.Files = append(p.Files, f)
			}
		}
	} else {
		seen := map[string]bool{}
		for _, name := range paths {
			f, ok := byPath[name]
			if !ok {
				return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("%s has no changes to discard.", name)}
			}
			if !seen[name] {
				seen[name] = true
				p.Files = append(p.Files, f)
			}
		}
	}
	if len(p.Files) == 0 {
		pr := &Problem{Kind: ProblemInput, What: "There are no changes to discard."}
		if p.Untouched > 0 {
			pr.What = "Only new files that Git does not track have changed."
			pr.Next = "Name the ones to delete: discard -- FILE..."
		}
		return nil, pr
	}
	var conflicts []string
	for _, f := range p.Files {
		if f.Kind == gitop.KindConflict {
			conflicts = append(conflicts, f.Path)
		}
	}
	if len(conflicts) > 0 {
		return nil, conflictProblem(conflicts)
	}
	return p, nil
}

// Discard discards the plan's files. A rename is undone at both names.
func (a *App) Discard(ctx context.Context, p *DiscardPlan) (*gitop.Status, error) {
	if err := a.unchanged(ctx, p.Reviewed); err != nil {
		return nil, err
	}
	var paths []string
	for _, f := range p.Files {
		paths = append(paths, f.Path)
		if f.Orig != "" {
			paths = append(paths, f.Orig)
		}
	}
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpDiscard, Paths: paths}, true)
	if err != nil {
		return nil, err
	}
	return r.Status, nil
}

// RevertPlan is a checkpoint to undo and what it changed.
type RevertPlan struct {
	Reviewed // the state the review read (Trusted Mode)
	Branch   string
	Commit   gitop.Commit
	Parent   int            // for a merge commit: the parent kept (from 1)
	Parents  []gitop.Commit // a merge commit's parents, to choose from
	Changes  *gitop.Diff    // what the checkpoint changed, which will be undone; nil for the first checkpoint
	Unsaved  int
}

// NeedsParent says whether the plan is for a merge commit with no parent
// chosen yet.
func (p *RevertPlan) NeedsParent() bool { return len(p.Commit.Parents) > 1 && p.Parent == 0 }

// PlanRevert reviews undoing rev with a new checkpoint. For a merge
// commit, parent chooses which side is kept (0 lists them, with
// NeedsParent).
func (a *App) PlanRevert(ctx context.Context, rev string, parent int) (*RevertPlan, error) {
	rv, err := a.review(ctx)
	if err != nil {
		return nil, err
	}
	p, err := a.planRevert(ctx, rev, parent)
	return withReview(p, rv, err)
}

func (a *App) planRevert(ctx context.Context, rev string, parent int) (*RevertPlan, error) {
	return a.planApply(ctx, rev, parent, "Switch to the branch where the undo should be recorded first.")
}

// planApply reviews recording rev's changes, undone or repeated, on the
// current branch.
func (a *App) planApply(ctx context.Context, rev string, parent int, offBranch string) (*RevertPlan, error) {
	if !gitop.ValidRev(rev) {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("%q is not a checkpoint.", rev)}
	}
	st, err := a.Status(ctx)
	if err != nil {
		return nil, err
	}
	if err := busy(st); err != nil {
		return nil, err
	}
	if st.Branch == "" {
		return nil, &Problem{Kind: ProblemInput, What: "You are looking at an old checkpoint, not a branch.",
			Next: offBranch}
	}
	l, err := a.History(ctx, rev, 1)
	if err != nil {
		return nil, err
	}
	if len(l.Commits) != 1 {
		return nil, &Problem{Kind: ProblemInput, What: "There is no checkpoint with that name."}
	}
	c := l.Commits[0]
	p := &RevertPlan{Branch: st.Branch, Commit: c, Parent: parent, Unsaved: unsaved(st)}
	if parent < 0 || parent > len(c.Parents) || (parent > 0 && len(c.Parents) < 2) {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("That checkpoint has no line of work %d to keep.", parent)}
	}
	if len(c.Parents) > 1 {
		for _, id := range c.Parents {
			pl, err := a.History(ctx, id, 1)
			if err != nil {
				return nil, err
			}
			p.Parents = append(p.Parents, pl.Commits...)
		}
		if parent == 0 {
			return p, nil
		}
	}
	if len(c.Parents) > 0 {
		base := c.Parents[0]
		if parent > 0 {
			base = c.Parents[parent-1]
		}
		r, err := a.call(ctx, gitop.Request{Op: gitop.OpDiff, Since: base, Rev: c.ID}, false)
		if err != nil {
			return nil, err
		}
		p.Changes = r.Diff
	}
	return p, nil
}

// Revert records the undo. When files conflict it stops with them
// listed, as combining does, and is finished or aborted the same way.
func (a *App) Revert(ctx context.Context, p *RevertPlan) (*gitop.Combined, error) {
	if err := a.unchanged(ctx, p.Reviewed); err != nil {
		return nil, err
	}
	if p.NeedsParent() {
		return nil, &Problem{Kind: ProblemInput, What: "That checkpoint combined two lines of work; choose which one to keep."}
	}
	req := gitop.Request{Op: gitop.OpRevert, Rev: p.Commit.ID, Parent: p.Parent}
	if who := a.identity(); who != nil && who.Valid() {
		req.Identity = who
	}
	r, err := a.call(ctx, req, true)
	if err != nil {
		return nil, err
	}
	return r.Combined, nil
}

// ResetPlan is what resetting the current branch would do.
type ResetPlan struct {
	Reviewed // the state the review read (Trusted Mode)
	Branch   string
	From, To string // commit ids
	Target   gitop.Commit
	Mode     string
	Leaving  []gitop.Commit // checkpoints that leave the branch, newest first
	More     bool
	OnGitHub bool         // some of them are on GitHub (as last checked)
	Lost     []gitop.File // hard: unsaved changes that would be thrown away
	Upstream string
}

// PlanReset reviews moving the current branch to rev with mode.
func (a *App) PlanReset(ctx context.Context, rev, mode string) (*ResetPlan, error) {
	rv, err := a.review(ctx)
	if err != nil {
		return nil, err
	}
	p, err := a.planReset(ctx, rev, mode)
	return withReview(p, rv, err)
}

func (a *App) planReset(ctx context.Context, rev, mode string) (*ResetPlan, error) {
	if !gitop.ValidRev(rev) {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("%q is not a checkpoint.", rev)}
	}
	if mode != gitop.ResetSoft && mode != gitop.ResetMixed && mode != gitop.ResetHard && mode != gitop.ResetKeep {
		return nil, &Problem{Kind: ProblemInput, What: "Choose soft, mixed or hard."}
	}
	st, err := a.Status(ctx)
	if err != nil {
		return nil, err
	}
	if err := busy(st); err != nil {
		return nil, err
	}
	if st.Branch == "" || st.Head == "" {
		return nil, &Problem{Kind: ProblemInput, What: "You are not on a branch with checkpoints.",
			Next: "Switch to the branch to move first."}
	}
	for _, f := range st.Files {
		if f.Kind == gitop.KindConflict {
			return nil, conflictProblem([]string{f.Path})
		}
	}
	l, err := a.History(ctx, rev, 1)
	if err != nil {
		return nil, err
	}
	if len(l.Commits) != 1 {
		return nil, &Problem{Kind: ProblemInput, What: "There is no checkpoint with that name."}
	}
	p := &ResetPlan{Branch: st.Branch, From: st.Head, Target: l.Commits[0], To: l.Commits[0].ID, Mode: mode, Upstream: st.Upstream}
	leaving, err := a.between(ctx, st.Head, p.To)
	if err != nil {
		return nil, err
	}
	p.Leaving, p.More = leaving.Commits, leaving.More
	if st.Upstream != "" && len(p.Leaving) > 0 {
		up, err := a.between(ctx, st.Upstream, p.To)
		if err != nil {
			return nil, err
		}
		on := map[string]bool{}
		for _, c := range up.Commits {
			on[c.ID] = true
		}
		for _, c := range p.Leaving {
			p.OnGitHub = p.OnGitHub || on[c.ID]
		}
		p.OnGitHub = p.OnGitHub || (up.More && p.More)
	}
	if mode == gitop.ResetHard {
		for _, f := range st.Files {
			if f.Kind != gitop.KindUntracked {
				p.Lost = append(p.Lost, f)
			}
		}
	}
	if len(p.Leaving) == 0 && (mode != gitop.ResetHard || len(p.Lost) == 0) {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("%s is already at that checkpoint; nothing would change.", st.Branch)}
	}
	return p, nil
}

// Reset moves the branch. The checkpoint it leaves is kept, and the
// session takes a recovery snapshot of the files first; with no snapshot
// it does not run.
func (a *App) Reset(ctx context.Context, p *ResetPlan) (*gitop.Moved, error) {
	if err := a.unchanged(ctx, p.Reviewed); err != nil {
		return nil, err
	}
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpReset, Rev: p.To, Mode: p.Mode}, true)
	if err != nil {
		return nil, err
	}
	return r.Moved, nil
}

// UndoCheckpoint takes back the newest checkpoint, id, while nobody else has
// it: its changes are among the files again, as before it. It returns its
// message, which the user may want to keep.
func (a *App) UndoCheckpoint(ctx context.Context, id string) (message string, err error) {
	st, err := a.Status(ctx)
	if err != nil {
		return "", err
	}
	gone := &Problem{Kind: ProblemInput, What: "That checkpoint is not the newest one any more, so it stays.", Next: "To change something, change the files and save another checkpoint."}
	if st.Head != id || !gitop.ValidID(id) {
		return "", gone
	}
	if OnGitHub(st) && st.Ahead == 0 {
		return "", &Problem{Kind: ProblemInput, What: "That checkpoint is on GitHub already, so it stays.", Next: "To change something, change the files and save another checkpoint."}
	}
	l, err := a.History(ctx, id, 1)
	if err != nil {
		return "", err
	}
	if len(l.Commits) != 1 || len(l.Commits[0].Parents) != 1 {
		return "", &Problem{Kind: ProblemInput, What: "Gitbox cannot take this checkpoint back.", Safe: "Nothing was changed."}
	}
	c := l.Commits[0]
	p, err := a.PlanReset(ctx, c.Parents[0], gitop.ResetMixed)
	if err != nil {
		return "", err
	}
	if p.From != id { // another program was faster
		return "", gone
	}
	if _, err := a.Reset(ctx, p); err != nil {
		return "", err
	}
	return c.Subject, nil
}

// GoBack takes the branch from the checkpoint now, which is its newest, back
// to the checkpoint to, as it was before getting the latest or combining.
// Files with changes of the user's stay as they are, or stop it. What has
// been uploaded since is not taken back.
func (a *App) GoBack(ctx context.Context, now, to string) error {
	st, err := a.Status(ctx)
	if err != nil {
		return err
	}
	if st.Head != now || !gitop.ValidID(now) || !gitop.ValidID(to) {
		return &Problem{Kind: ProblemInput, What: "There is newer work here by now, so this cannot be undone any more.", Safe: "Nothing was changed."}
	}
	l, err := a.History(ctx, now, 1)
	if err != nil {
		return err
	}
	// One that was combined here has the checkpoint before it as its first
	// parent; one that came from GitHub so is only got again.
	if len(l.Commits) == 1 && len(l.Commits[0].Parents) > 1 && l.Commits[0].Parents[0] == to && OnGitHub(st) && st.Ahead == 0 {
		return &Problem{Kind: ProblemInput, What: "This is on GitHub already, so it stays.", Safe: "Nothing was changed.", Next: "To change something, change the files and save another checkpoint."}
	}
	p, err := a.PlanReset(ctx, to, gitop.ResetKeep)
	if err != nil {
		return err
	}
	if p.From != now { // another program was faster
		return &Problem{Kind: ProblemInput, What: "There is newer work here by now, so this cannot be undone any more.", Safe: "Nothing was changed."}
	}
	_, err = a.Reset(ctx, p)
	return err
}

// UndoWithNew undoes the checkpoint id with a new one, as others may have it
// already. It is all or nothing: where later checkpoints changed the same
// lines it does nothing.
func (a *App) UndoWithNew(ctx context.Context, id string) (*gitop.Commit, error) {
	p, err := a.PlanRevert(ctx, id, 0)
	if err != nil {
		return nil, err
	}
	if p.NeedsParent() {
		return nil, &Problem{Kind: ProblemInput, What: "That checkpoint put two versions together, so Gitbox cannot undo it.", Safe: "Nothing was changed."}
	}
	if err := a.unchanged(ctx, p.Reviewed); err != nil {
		return nil, err
	}
	req := gitop.Request{Op: gitop.OpRevert, Rev: p.Commit.ID, Message: "Undo \u201c" + p.Commit.Subject + "\u201d"}
	if who := a.identity(); who != nil && who.Valid() {
		req.Identity = who
	}
	if _, err := a.call(ctx, req, true); err != nil {
		return nil, err
	}
	return &p.Commit, nil
}
