package app

import (
	"context"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// KeptCheckpoint is a commit Gitbox kept when it moved a branch away from
// it (D-064): a reset, a deleted branch, an amend or rearrangement, or
// an upload that replaced GitHub's copy.
type KeptCheckpoint struct {
	gitop.KeptCommit
	Kind   string // gitop.KeptReset, KeptDeleted, KeptRewritten or KeptReplaced
	Branch string // the branch it was on
}

// When is the checkpoint's own date: when it was recorded, not when it
// was kept.
func (k KeptCheckpoint) When() time.Time { return time.Unix(k.Time, 0) }

// Kept lists the kept checkpoints, newest first; more says the list was
// cut short.
func (a *App) Kept(ctx context.Context) (list []KeptCheckpoint, more bool, err error) {
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpKept}, false)
	if err != nil {
		return nil, false, err
	}
	for _, c := range r.Kept.Commits {
		kind, branch, _, _ := gitop.ParseKeptRef(c.Ref) // checked by the parser
		list = append(list, KeptCheckpoint{KeptCommit: c, Kind: kind, Branch: branch})
	}
	return list, r.Kept.More, nil
}

// ForgetPlan is what forgetting would let go of.
type ForgetPlan struct {
	Reviewed    // the state the review read (Trusted Mode)
	Checkpoints []KeptCheckpoint
	// Only counts the checkpoints that nothing else holds: no branch and
	// not GitHub's copy as last fetched. Once forgotten, Git may delete
	// them.
	Only int
}

// PlanForget chooses kept checkpoints to forget. Nothing is ever
// forgotten without being chosen.
func (a *App) PlanForget(ctx context.Context, choose func(i int, k KeptCheckpoint) bool) (*ForgetPlan, error) {
	rv, err := a.review(ctx)
	if err != nil {
		return nil, err
	}
	p, err := a.planForget(ctx, choose)
	return withReview(p, rv, err)
}

func (a *App) planForget(ctx context.Context, choose func(i int, k KeptCheckpoint) bool) (*ForgetPlan, error) {
	list, _, err := a.Kept(ctx)
	if err != nil {
		return nil, err
	}
	p := &ForgetPlan{}
	for i, k := range list {
		if choose(i, k) {
			p.Checkpoints = append(p.Checkpoints, k)
			p.Only += k.Only
		}
	}
	if len(p.Checkpoints) == 0 {
		return nil, &Problem{Kind: ProblemInput, What: "No kept checkpoint matches.", Safe: "Nothing was forgotten."}
	}
	return p, nil
}

// Forget stops keeping the planned checkpoints, each only if it is still
// what was planned.
func (a *App) Forget(ctx context.Context, p *ForgetPlan) (int, error) {
	if err := a.unchanged(ctx, p.Reviewed); err != nil {
		return 0, err
	}
	req := gitop.Request{Op: gitop.OpForgetKept}
	for _, k := range p.Checkpoints {
		req.Forget = append(req.Forget, gitop.KeptCommit{Ref: k.Ref, ID: k.ID})
	}
	r, err := a.call(ctx, req, true)
	if err != nil {
		return 0, err
	}
	return len(r.Kept.Commits), nil
}
