package app

import (
	"context"
	"fmt"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// Plain descriptions (addendum §7, PLAN 13.9).
const (
	ExplainCopy  = "Copying a checkpoint makes the same changes again on this branch, as a new checkpoint by the same author. The original stays where it is."
	ExplainAmend = "Amending changes the last checkpoint: its description, the files in it, or both. Git records it as a new checkpoint in its place; Gitbox keeps the old one, so nothing is lost."
)

// uploaded says whether commit id is on GitHub's copy of the branch, as
// last checked.
func (a *App) uploaded(ctx context.Context, st *gitop.Status, id string) (bool, error) {
	if st.Upstream == "" {
		return false, nil
	}
	l, err := a.between(ctx, id, st.Upstream)
	if err != nil {
		return false, err
	}
	// id is on GitHub exactly when nothing it has is missing there.
	return len(l.Commits) == 0, nil
}

// AmendPlan is what amending the last checkpoint would do.
type AmendPlan struct {
	Reviewed // the state the review read (Trusted Mode)
	Branch   string
	Commit   gitop.Commit // the checkpoint that is replaced
	Message  string       // the new description; "" keeps it
	Files    []gitop.File // changed files that are added to it
	OnGitHub bool         // the checkpoint is on GitHub (as last checked)
	paths    []string
}

// PlanAmend reviews amending the last checkpoint with a new message, the
// named changed files, or both.
func (a *App) PlanAmend(ctx context.Context, message string, paths []string) (*AmendPlan, error) {
	rv, err := a.review(ctx)
	if err != nil {
		return nil, err
	}
	p, err := a.planAmend(ctx, message, paths)
	return withReview(p, rv, err)
}

func (a *App) planAmend(ctx context.Context, message string, paths []string) (*AmendPlan, error) {
	if message == "" && len(paths) == 0 {
		return nil, &Problem{Kind: ProblemInput, What: "Give a new description, files to add, or both."}
	}
	st, err := a.Status(ctx)
	if err != nil {
		return nil, err
	}
	if err := busy(st); err != nil {
		return nil, err
	}
	for _, f := range st.Files {
		if f.Kind == gitop.KindConflict {
			return nil, conflictProblem([]string{f.Path})
		}
	}
	if st.Branch == "" || st.Head == "" {
		return nil, &Problem{Kind: ProblemInput, What: "You are not on a branch with checkpoints.",
			Next: "Switch to the branch to change first."}
	}
	l, err := a.History(ctx, st.Head, 1)
	if err != nil {
		return nil, err
	}
	if len(l.Commits) != 1 {
		return nil, &Problem{Kind: ProblemInput, What: "There is no checkpoint to amend."}
	}
	p := &AmendPlan{Branch: st.Branch, Commit: l.Commits[0], Message: message}
	byPath := map[string]gitop.File{}
	for _, f := range st.Files {
		byPath[f.Path] = f
	}
	seen := map[string]bool{}
	for _, name := range paths {
		f, ok := byPath[name]
		if !ok {
			return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("%s has no changes to add.", name),
				Next: "Choose from the changed files."}
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		p.Files = append(p.Files, f)
		p.paths = append(p.paths, f.Path)
		if f.Orig != "" {
			p.paths = append(p.paths, f.Orig)
		}
	}
	if p.OnGitHub, err = a.uploaded(ctx, st, st.Head); err != nil {
		return nil, err
	}
	return p, nil
}

// Amend rewrites the last checkpoint as planned. The one it replaces is
// kept, and the session takes a recovery snapshot first.
func (a *App) Amend(ctx context.Context, p *AmendPlan) (*gitop.Moved, error) {
	if err := a.unchanged(ctx, p.Reviewed); err != nil {
		return nil, err
	}
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpAmend, Message: p.Message, Paths: p.paths, Identity: a.identity()}, true)
	if err != nil {
		return nil, err
	}
	return r.Moved, nil
}

// CopyPlan is what copying a checkpoint onto the current branch would
// do: Changes are the changes it repeats. For a merge commit the user
// chooses the side whose changes are copied (Parent, from Parents).
type CopyPlan struct{ RevertPlan }

// PlanCopy reviews copying rev onto the current branch (cherry-pick).
func (a *App) PlanCopy(ctx context.Context, rev string, parent int) (*CopyPlan, error) {
	rv, err := a.review(ctx)
	if err != nil {
		return nil, err
	}
	p, err := a.planCopy(ctx, rev, parent)
	return withReview(p, rv, err)
}

func (a *App) planCopy(ctx context.Context, rev string, parent int) (*CopyPlan, error) {
	p, err := a.planApply(ctx, rev, parent, "Switch to the branch that should get the copy first.")
	if err != nil {
		return nil, err
	}
	return &CopyPlan{*p}, nil
}

// Copy records the copy. Conflicts stop it as they stop a combination,
// and it is finished or aborted the same way.
func (a *App) Copy(ctx context.Context, p *CopyPlan) (*gitop.Combined, error) {
	if err := a.unchanged(ctx, p.Reviewed); err != nil {
		return nil, err
	}
	if p.NeedsParent() {
		return nil, &Problem{Kind: ProblemInput, What: "That checkpoint combined two lines of work; choose the one whose changes to copy."}
	}
	req := gitop.Request{Op: gitop.OpCopy, Rev: p.Commit.ID, Parent: p.Parent}
	if who := a.identity(); who != nil && who.Valid() {
		req.Identity = who
	}
	r, err := a.call(ctx, req, true)
	if err != nil {
		return nil, err
	}
	return r.Combined, nil
}

// ExplainRearrange is the plain description of rearranging (rebase).
const ExplainRearrange = "Rearranging changes the order of this branch's recent checkpoints, leaves some out, or folds one into the one before it. Git records them again as new checkpoints; Gitbox keeps the branch as it was, so nothing is lost."

// MaxRearrange is how many checkpoints one rearrangement covers.
const MaxRearrange = 100

// RearrangePlan is what rearranging the checkpoints after Base would
// work on: Commits, oldest first.
type RearrangePlan struct {
	Reviewed // the state the review read (Trusted Mode)
	Branch   string
	Base     gitop.Commit
	Commits  []gitop.Commit
	OnGitHub bool // some of them are on GitHub (as last checked)
}

// PlanRearrange reviews rearranging the checkpoints after base on the
// current branch.
func (a *App) PlanRearrange(ctx context.Context, base string) (*RearrangePlan, error) {
	rv, err := a.review(ctx)
	if err != nil {
		return nil, err
	}
	p, err := a.planRearrange(ctx, base)
	return withReview(p, rv, err)
}

func (a *App) planRearrange(ctx context.Context, base string) (*RearrangePlan, error) {
	if !gitop.ValidRev(base) {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("%q is not a branch or checkpoint.", base)}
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
			Next: "Switch to the branch to rearrange first."}
	}
	l, err := a.History(ctx, base, 1)
	if err != nil {
		return nil, err
	}
	if len(l.Commits) != 1 {
		return nil, &Problem{Kind: ProblemInput, What: "There is no checkpoint with that name."}
	}
	p := &RearrangePlan{Branch: st.Branch, Base: l.Commits[0]}
	// The base must be an earlier checkpoint of this branch.
	if extra, err := a.call(ctx, gitop.Request{Op: gitop.OpLog, Rev: p.Base.ID, Since: st.Head, Limit: 1}, false); err != nil {
		return nil, err
	} else if len(extra.Log.Commits) > 0 || p.Base.ID == st.Head {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("%s is not an earlier checkpoint of %s.", shortID(p.Base.ID), st.Branch),
			Next: "Choose a checkpoint from this branch's history; the ones after it are rearranged."}
	}
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpLog, Rev: st.Head, Since: p.Base.ID, Limit: MaxRearrange}, false)
	if err != nil {
		return nil, err
	}
	if r.Log.More {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("More than %d checkpoints come after that one.", MaxRearrange),
			Next: "Choose a later starting point."}
	}
	for i := len(r.Log.Commits) - 1; i >= 0; i-- {
		c := r.Log.Commits[i]
		if len(c.Parents) > 1 {
			return nil, &Problem{Kind: ProblemInput, What: "A checkpoint that combined lines of work is among these, and Gitbox does not rearrange those.",
				Next: "Choose a later starting point, after the combination."}
		}
		p.Commits = append(p.Commits, c)
	}
	for _, c := range p.Commits {
		on, err := a.uploaded(ctx, st, c.ID)
		if err != nil {
			return nil, err
		}
		if on {
			p.OnGitHub = true
			break
		}
	}
	return p, nil
}

// Rearrange records the checkpoints again as steps say: one step for
// each of the plan's checkpoints, in the order wanted. Conflicts stop it
// as they stop a combination; it is then finished or aborted.
func (a *App) Rearrange(ctx context.Context, p *RearrangePlan, steps []gitop.Step) (*gitop.Combined, error) {
	if err := a.unchanged(ctx, p.Reviewed); err != nil {
		return nil, err
	}
	in := map[string]bool{}
	for _, c := range p.Commits {
		in[c.ID] = true
	}
	seen := map[string]bool{}
	kept := false
	for _, s := range steps {
		if !in[s.ID] || seen[s.ID] {
			return nil, &Problem{Kind: ProblemInput, What: "Name each checkpoint after the starting point once."}
		}
		seen[s.ID] = true
		switch s.Action {
		case gitop.StepPick:
			kept = true
		case gitop.StepDrop:
		case gitop.StepSquash, gitop.StepFixup:
			if !kept {
				return nil, &Problem{Kind: ProblemInput, What: "A checkpoint can only be folded into one that is kept before it."}
			}
		default:
			return nil, &Problem{Kind: ProblemInput, What: "Each checkpoint is kept, left out, or folded into the one before."}
		}
	}
	if len(seen) != len(p.Commits) {
		return nil, &Problem{Kind: ProblemInput, What: "Name each checkpoint after the starting point once."}
	}
	req := gitop.Request{Op: gitop.OpRebase, Rev: p.Base.ID, Steps: steps}
	if who := a.identity(); who != nil && who.Valid() {
		req.Identity = who
	}
	r, err := a.call(ctx, req, true)
	if err != nil {
		return nil, err
	}
	return r.Combined, nil
}

// shortID is the first 12 characters of a commit id, as Gitbox shows it.
func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
