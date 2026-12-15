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
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpAmend, Message: p.Message, Paths: p.paths, Identity: a.Identity}, true)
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
	p, err := a.planApply(ctx, rev, parent, "Switch to the branch that should get the copy first.")
	if err != nil {
		return nil, err
	}
	return &CopyPlan{*p}, nil
}

// Copy records the copy. Conflicts stop it as they stop a combination,
// and it is finished or aborted the same way.
func (a *App) Copy(ctx context.Context, p *CopyPlan) (*gitop.Combined, error) {
	if p.NeedsParent() {
		return nil, &Problem{Kind: ProblemInput, What: "That checkpoint combined two lines of work; choose the one whose changes to copy."}
	}
	req := gitop.Request{Op: gitop.OpCopy, Rev: p.Commit.ID, Parent: p.Parent}
	if a.Identity != nil && a.Identity.Valid() {
		req.Identity = a.Identity
	}
	r, err := a.call(ctx, req, true)
	if err != nil {
		return nil, err
	}
	return r.Combined, nil
}
