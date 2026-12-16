package app

import (
	"context"
	"fmt"
	"strconv"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// ExplainBranch is the plain description of a branch (addendum §5.4).
const ExplainBranch = "A branch is a separate work area: checkpoints you save there do not change other branches until you combine them."

// SwitchPlan is what switching branches would do, shown first when it
// matters (addendum §5.4: warn about unsaved changes).
type SwitchPlan struct {
	Reviewed   // the state the review read (Trusted Mode)
	Branch     string
	FromGitHub bool         // made here from GitHub's copy, as last fetched
	Unsaved    []gitop.File // changes that come along to the branch
}

func badBranchName(name string) *Problem {
	return &Problem{Kind: ProblemInput, What: fmt.Sprintf("%q cannot be a branch name.", name),
		Next: "Use letters, digits, - _ . and /, with no spaces, not starting with - and not ending with .lock."}
}

// PlanSwitch reviews switching to branch, here or on GitHub.
func (a *App) PlanSwitch(ctx context.Context, branch string) (*SwitchPlan, error) {
	rv, err := a.review(ctx)
	if err != nil {
		return nil, err
	}
	p, err := a.planSwitch(ctx, branch)
	return withReview(p, rv, err)
}

func (a *App) planSwitch(ctx context.Context, branch string) (*SwitchPlan, error) {
	if !gitop.ValidRefName(branch) {
		return nil, badBranchName(branch)
	}
	st, err := a.Status(ctx)
	if err != nil {
		return nil, err
	}
	if st.Branch == branch {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("You are already on %s.", branch)}
	}
	p := &SwitchPlan{Branch: branch}
	var conflicts []string
	for _, f := range st.Files {
		switch f.Kind {
		case gitop.KindConflict:
			conflicts = append(conflicts, f.Path)
		case gitop.KindUntracked:
		default:
			p.Unsaved = append(p.Unsaved, f)
		}
	}
	if len(conflicts) > 0 {
		return nil, conflictProblem(conflicts)
	}
	b, err := a.Branches(ctx)
	if err != nil {
		return nil, err
	}
	local, remote := false, false
	for _, br := range b.Branches {
		local = local || (!br.Remote && br.Name == branch)
		remote = remote || (br.Remote && br.Name == "origin/"+branch)
	}
	if !local && !remote {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("There is no branch %s here or on GitHub (as last checked).", branch),
			Next: "Create it as a new branch, or get the latest from GitHub first."}
	}
	p.FromGitHub = !local
	return p, nil
}

// Switch switches to the plan's branch. Unsaved changes come along; if
// Git would have to overwrite one, nothing changes and the user is told.
func (a *App) Switch(ctx context.Context, p *SwitchPlan) (*gitop.Moved, error) {
	if err := a.unchanged(ctx, p.Reviewed); err != nil {
		return nil, err
	}
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpSwitch, Branch: p.Branch}, true)
	if err != nil {
		return nil, err
	}
	return r.Moved, nil
}

// NewBranch creates branch at from (the current checkpoint when "") and
// switches to it; unsaved changes come along.
func (a *App) NewBranch(ctx context.Context, branch, from string) (*gitop.Moved, error) {
	if !gitop.ValidRefName(branch) {
		return nil, badBranchName(branch)
	}
	if from != "" && !gitop.ValidRev(from) {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("%q is not a checkpoint or branch.", from)}
	}
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpSwitch, Branch: branch, Create: true, Rev: from}, true)
	if err != nil {
		return nil, err
	}
	return r.Moved, nil
}

// DeleteBranch deletes branch on this computer; GitHub's copy stays.
// Without force, a branch whose checkpoints no other branch has is
// refused with a ProblemUnmerged. Its last checkpoint is always kept
// (gitop.KeptRef), so it can be made a branch again.
func (a *App) DeleteBranch(ctx context.Context, branch string, force bool) (*gitop.Moved, error) {
	if !gitop.ValidRefName(branch) {
		return nil, badBranchName(branch)
	}
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpDeleteBranch, Branch: branch, Force: force}, true)
	if err != nil {
		return nil, err
	}
	return r.Moved, nil
}

func unmergedProblem(branch, detail string) *Problem {
	what := fmt.Sprintf("%s has checkpoints that no other branch has.", branch)
	if n, err := strconv.Atoi(detail); err == nil && n > 0 && n <= 1<<20 {
		what = fmt.Sprintf("%s has %s that no other branch has.", branch, plural(n, "checkpoint"))
	}
	return &Problem{Kind: ProblemUnmerged, What: what,
		Safe: "Nothing was deleted.",
		Next: "Combine it into another branch or upload it first, or delete it anyway: Gitbox keeps its last checkpoint so it can be brought back."}
}
