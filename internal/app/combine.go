package app

import (
	"context"
	"fmt"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// ExplainCombine is the plain description of combining (addendum §5.5).
const ExplainCombine = "Combining brings the checkpoints of another branch into this one. Where both changed the same lines, Gitbox stops and lets you choose which changes to keep; nothing is recorded until you finish."

// CombinePlan is what a combination would bring in, shown first.
type CombinePlan struct {
	Reviewed                // the state the review read (Trusted Mode)
	Into     string         // the current branch
	From     string         // what is combined in, as the user named it
	Commits  []gitop.Commit // checkpoints coming in, newest first
	More     bool
	Unsaved  int // changed files that are not in a checkpoint
	// Message is what the checkpoint is called, for whoever reviews the plan
	// to set; "" is Git's own sentence.
	Message string
}

func inProgressProblem(what string) *Problem {
	return &Problem{Kind: ProblemConflict, What: what + " is already in progress.",
		Safe: "Nothing has been lost.",
		Next: "Settle its conflicts and finish it, or abort it to go back to before."}
}

// PlanCombine reviews combining from into the current branch.
func (a *App) PlanCombine(ctx context.Context, from string) (*CombinePlan, error) {
	rv, err := a.review(ctx)
	if err != nil {
		return nil, err
	}
	p, err := a.planCombine(ctx, from)
	return withReview(p, rv, err)
}

func (a *App) planCombine(ctx context.Context, from string) (*CombinePlan, error) {
	if !gitop.ValidRev(from) {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("%q is not a branch or checkpoint.", from)}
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
			Next: "Switch to the branch to combine into first."}
	}
	p := &CombinePlan{Into: st.Branch, From: from, Unsaved: unsaved(st)}
	in, err := a.between(ctx, from, "HEAD")
	if err != nil {
		return nil, err
	}
	if len(in.Commits) == 0 {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("%s already has everything from %s.", st.Branch, from)}
	}
	p.Commits, p.More = in.Commits, in.More
	return p, nil
}

// Combine combines the plan. When files conflict, the result lists them
// and nothing is recorded until FinishCombine.
func (a *App) Combine(ctx context.Context, p *CombinePlan) (*gitop.Combined, error) {
	if err := a.unchanged(ctx, p.Reviewed); err != nil {
		return nil, err
	}
	req := gitop.Request{Op: gitop.OpMerge, Rev: p.From, Message: p.Message}
	if p.Message != "" {
		// What was looked at, and not what the branch has by now.
		req.Rev = p.Commits[0].ID
	}
	if who := a.identity(); who != nil && who.Valid() {
		req.Identity = who
	}
	r, err := a.call(ctx, req, true)
	if err != nil {
		return nil, err
	}
	return r.Combined, nil
}

// Ongoing values: what is in progress.
const (
	OngoingNone    = ""
	OngoingCombine = "combination"
	OngoingRevert  = "undo"
	OngoingCopy    = "copy"
	// OngoingRearrange is a rearrangement stopped at a checkpoint that
	// conflicts: "mine" is the branch as arranged so far, "theirs" the
	// checkpoint being placed.
	OngoingRearrange = "rearrangement"
)

// Conflicts lists the conflicted files and says what is in progress
// (OngoingCombine, OngoingRevert, OngoingCopy or OngoingNone).
func (a *App) Conflicts(ctx context.Context) (paths []string, ongoing string, err error) {
	st, err := a.Status(ctx)
	if err != nil {
		return nil, "", err
	}
	for _, f := range st.Files {
		if f.Kind == gitop.KindConflict {
			paths = append(paths, f.Path)
		}
	}
	switch {
	case st.Merging != "":
		ongoing = OngoingCombine
	case st.Reverting != "":
		ongoing = OngoingRevert
	case st.Copying != "":
		ongoing = OngoingCopy
	case st.Rearranging != "":
		ongoing = OngoingRearrange
	}
	return paths, ongoing, nil
}

// ConflictVersions shows both sides of one conflicted file.
func (a *App) ConflictVersions(ctx context.Context, path string) (*gitop.Conflict, error) {
	if err := a.mustConflict(ctx, []string{path}); err != nil {
		return nil, err
	}
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpConflict, Paths: []string{path}}, false)
	if err != nil {
		return nil, err
	}
	return r.Conflict, nil
}

func (a *App) mustConflict(ctx context.Context, paths []string) error {
	st, err := a.Status(ctx)
	if err != nil {
		return err
	}
	is := map[string]bool{}
	for _, f := range st.Files {
		if f.Kind == gitop.KindConflict {
			is[f.Path] = true
		}
	}
	for _, p := range st.Settled { // until the end, in another way too
		is[p] = true
	}
	for _, p := range paths {
		if !is[p] {
			return &Problem{Kind: ProblemInput, What: fmt.Sprintf("%s has no conflict to settle.", p)}
		}
	}
	if len(paths) == 0 {
		return &Problem{Kind: ProblemInput, What: "Choose the files to settle."}
	}
	return nil
}

// Resolve settles paths with take (gitop.TakeOurs, TakeTheirs, TakeBoth
// or TakeEdited) and returns the status after.
func (a *App) Resolve(ctx context.Context, paths []string, take string) (*gitop.Status, error) {
	if take != gitop.TakeOurs && take != gitop.TakeTheirs && take != gitop.TakeBoth && take != gitop.TakeEdited {
		return nil, &Problem{Kind: ProblemInput, What: "Choose whether to keep your version, theirs, both, or the file as you edited it."}
	}
	if err := a.mustConflict(ctx, paths); err != nil {
		return nil, err
	}
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpResolve, Paths: paths, Take: take}, true)
	if err != nil {
		return nil, err
	}
	return r.Status, nil
}

// FinishCombine records the combination or the revert in progress once
// nothing conflicts.
func (a *App) FinishCombine(ctx context.Context) (*gitop.Saved, error) {
	req := gitop.Request{Op: gitop.OpFinish}
	if who := a.identity(); who != nil && who.Valid() {
		req.Identity = who
	}
	r, err := a.call(ctx, req, true)
	if err != nil {
		return nil, err
	}
	return r.Commit, nil
}

// AbortCombine goes back to how things were before the combination or
// the revert in progress.
func (a *App) AbortCombine(ctx context.Context) (*gitop.Saved, error) {
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpAbort}, true)
	if err != nil {
		return nil, err
	}
	return r.Commit, nil
}
