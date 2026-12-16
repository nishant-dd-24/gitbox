package app

import (
	"context"
	"fmt"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// ExplainReplace is the plain description of a replacing upload (a
// force push, addendum §5.3 and §10).
const ExplainReplace = "Replacing GitHub's copy of a branch makes it match yours exactly. Checkpoints that are only on GitHub are taken off the branch there, so anyone who already has them will find their copy no longer matches. Gitbox keeps them on this computer, and it replaces nothing if GitHub changed since you looked."

// ReplacePlan is what replacing GitHub's copy of the branch would do,
// shown before it happens.
type ReplacePlan struct {
	Reviewed // the state the review read (Trusted Mode)
	Branch   string
	OnGitHub string // the commit GitHub's branch is at: the lease
	Yours    string // the commit it would be at afterwards
	// Leaving are the checkpoints only GitHub has, which leave the branch
	// there; Uploading are the ones only you have. Newest first.
	Leaving, Uploading         []gitop.Commit
	MoreLeaving, MoreUploading bool
	Main                       bool   // the branch is GitHub's main branch
	Kept                       string // where the leaving work is kept on this computer
	Unsaved                    int    // changed files that are not in a checkpoint
}

// PlanReplace reviews replacing GitHub's copy of the current branch with
// yours. It always checks GitHub first, and it is only offered when an
// ordinary upload cannot work because GitHub has checkpoints you do not.
func (a *App) PlanReplace(ctx context.Context) (*ReplacePlan, error) {
	rv, err := a.review(ctx)
	if err != nil {
		return nil, err
	}
	p, err := a.planReplace(ctx)
	return withReview(p, rv, err)
}

func (a *App) planReplace(ctx context.Context) (*ReplacePlan, error) {
	st, gh, def, err := a.syncBranches(ctx, true)
	if err != nil {
		return nil, err
	}
	if gh == nil {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("%s is not on GitHub yet, so there is nothing to replace.", st.Branch),
			Next: "An ordinary upload creates it there."}
	}
	local := "refs/heads/" + st.Branch
	p := &ReplacePlan{Branch: st.Branch, OnGitHub: gh.Head, Yours: st.Head, Main: def == st.Branch,
		Kept: gitop.ReplacedRef(st.Branch, gh.Head), Unsaved: unsaved(st)}
	// Compare with the commit seen, not the name, so the plan describes
	// exactly the lease Replace sends.
	leaving, err := a.between(ctx, gh.Head, local)
	if err != nil {
		return nil, err
	}
	if len(leaving.Commits) == 0 {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("Nothing on GitHub's copy of %s would be lost, so there is nothing to replace.", st.Branch),
			Next: "Use an ordinary upload."}
	}
	uploading, err := a.between(ctx, local, gh.Head)
	if err != nil {
		return nil, err
	}
	p.Leaving, p.MoreLeaving = leaving.Commits, leaving.More
	p.Uploading, p.MoreUploading = uploading.Commits, uploading.More
	return p, nil
}

// Replace makes GitHub's copy of the plan's branch match yours, only if
// GitHub's copy is still where the plan saw it. The work that leaves
// GitHub is kept at p.Kept first. GitHub's own branch protection is
// respected: a protected branch is refused there, not worked around.
func (a *App) Replace(ctx context.Context, p *ReplacePlan) (*gitop.Moved, error) {
	if err := a.unchanged(ctx, p.Reviewed); err != nil {
		return nil, err
	}
	if p == nil || p.OnGitHub == "" {
		return nil, &Problem{Kind: ProblemInput, What: "There is no plan to replace GitHub's copy with.", Next: "Review the replacement first."}
	}
	r, err := a.callNet(ctx, gitop.Request{Op: gitop.OpPush, Branch: p.Branch, Lease: p.OnGitHub}, true, true)
	if err != nil {
		return nil, err
	}
	return r.Moved, nil
}

func changedSinceProblem(branch string) *Problem {
	return &Problem{Kind: ProblemBehind,
		What: fmt.Sprintf("GitHub's copy of %s changed since you reviewed the replacement.", branch),
		Safe: "Nothing was replaced, and nothing on GitHub was lost.",
		Next: "Review it again, to see what would be replaced now."}
}

func protectedProblem(branch string) *Problem {
	return &Problem{Kind: ProblemProtected,
		What: fmt.Sprintf("GitHub protects %s, so it refused this upload.", branch),
		Safe: "Nothing was uploaded or replaced, and your work is safe on this computer.",
		Next: "Upload to a new branch and ask for it to be combined there, or ask someone who looks after the project."}
}
