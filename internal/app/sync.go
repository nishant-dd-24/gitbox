package app

import (
	"context"
	"fmt"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// Plain descriptions (addendum §5.2, §5.3).
const (
	ExplainUpload    = "Uploading sends your saved checkpoints on this branch to GitHub, so others can see them. Changes you have not saved stay on this computer."
	ExplainGetLatest = "Getting the latest brings checkpoints others uploaded to GitHub into this branch. Your own checkpoints and files are kept; if both sides have new work, Gitbox stops and explains how to combine them."
)

// SyncPlan is what an upload or a get-latest would move, shown before it
// happens.
type SyncPlan struct {
	Reviewed // the state the review read (Trusted Mode)
	Branch   string
	Commits  []gitop.Commit // to upload, or to get; newest first
	More     bool           // there are more than Commits shows
	New      bool           // upload: the branch is not on GitHub yet
	Unsaved  int            // changed files that are not in a checkpoint
}

// syncLimit is how many commits a plan lists.
const syncLimit = 50

// sync reads where the current branch stands against GitHub's copy of
// it: as last fetched, or, with fetch, after fetching. The fetch only
// changes Gitbox's record of GitHub's branches, but it is a write: a
// recovery snapshot comes first.
func (a *App) sync(ctx context.Context, fetch bool) (st *gitop.Status, onGitHub bool, err error) {
	st, gh, _, err := a.syncBranches(ctx, fetch)
	return st, gh != nil, err
}

// syncBranches is sync that also returns GitHub's copy of the branch
// (nil when it has none) and GitHub's main branch ("" when unknown).
func (a *App) syncBranches(ctx context.Context, fetch bool) (st *gitop.Status, onGitHub *gitop.Branch, def string, err error) {
	if a.Repo == "" {
		return nil, nil, "", &Problem{Kind: ProblemInput, What: "The default workspace has no project on GitHub to upload to or get from."}
	}
	var r *gitop.Result
	if fetch {
		r, err = a.callNet(ctx, gitop.Request{Op: gitop.OpFetch}, true, true)
	} else {
		r, err = a.call(ctx, gitop.Request{Op: gitop.OpBranches}, false)
	}
	if err != nil {
		return nil, nil, "", err
	}
	if st, err = a.Status(ctx); err != nil {
		return nil, nil, "", err
	}
	if st.Branch == "" {
		return nil, nil, "", &Problem{Kind: ProblemInput, What: "You are looking at an old checkpoint, not a branch.",
			Next: "Switch to a branch first."}
	}
	for i, b := range r.Branches.Branches {
		if b.Remote && b.Name == "origin/"+st.Branch {
			onGitHub = &r.Branches.Branches[i]
		}
	}
	return st, onGitHub, r.Branches.Default, nil
}

// between lists the commits on rev that since does not have.
func (a *App) between(ctx context.Context, rev, since string) (*gitop.Log, error) {
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpLog, Rev: rev, Since: since, Limit: syncLimit}, false)
	if err != nil {
		return nil, err
	}
	return r.Log, nil
}

// Around lists the newest checkpoint here, nil if there is none, and those
// that GitHub has on the branch of st and this PC does not, as last fetched.
func (a *App) Around(ctx context.Context, st *gitop.Status) (last *gitop.Commit, news []gitop.Commit, err error) {
	if st.Head == "" {
		return nil, nil, nil
	}
	l, err := a.History(ctx, "", 1)
	if err != nil {
		return nil, nil, err
	}
	if len(l.Commits) > 0 {
		last = &l.Commits[0]
	}
	if st.Behind > 0 && st.Upstream != "" && st.Branch != "" {
		l, err := a.between(ctx, "refs/remotes/"+st.Upstream, "refs/heads/"+st.Branch)
		if err != nil {
			return nil, nil, err
		}
		news = l.Commits
	}
	return last, news, nil
}

// Coming lists the checkpoints of rev that are not in the current branch,
// newest first.
func (a *App) Coming(ctx context.Context, rev string) ([]gitop.Commit, error) {
	l, err := a.between(ctx, rev, "HEAD")
	if err != nil {
		return nil, err
	}
	return l.Commits, nil
}

// NotUploaded lists the checkpoints of the current branch that GitHub does
// not have, as last fetched, in whatever order two histories were combined.
// It is empty for a branch that GitHub has no copy of.
func (a *App) NotUploaded(ctx context.Context) ([]gitop.Commit, error) {
	st, err := a.Status(ctx)
	if err != nil || st.Ahead == 0 || st.Upstream == "" || st.Branch == "" {
		return nil, err
	}
	l, err := a.between(ctx, "refs/heads/"+st.Branch, "refs/remotes/"+st.Upstream)
	if err != nil {
		return nil, err
	}
	return l.Commits, nil
}

// Me is the name on the user's checkpoints, "" while Gitbox knows none.
func (a *App) Me() string {
	if id := a.identity(); id != nil {
		return id.Name
	}
	return ""
}

func unsaved(st *gitop.Status) int {
	n := 0
	for _, f := range st.Files {
		if f.Kind != gitop.KindUntracked {
			n++
		}
	}
	return n
}

// PlanUpload reviews an upload of the current branch, against GitHub as
// last fetched or, with fetch, as it is now. It never offers to
// overwrite newer work on GitHub, and Upload refuses to even when the
// plan is out of date.
func (a *App) PlanUpload(ctx context.Context, fetch bool) (*SyncPlan, error) {
	rv, err := a.review(ctx)
	if err != nil {
		return nil, err
	}
	p, err := a.planUpload(ctx, fetch)
	return withReview(p, rv, err)
}

func (a *App) planUpload(ctx context.Context, fetch bool) (*SyncPlan, error) {
	st, onGitHub, err := a.sync(ctx, fetch)
	if err != nil {
		return nil, err
	}
	p := &SyncPlan{Branch: st.Branch, New: !onGitHub, Unsaved: unsaved(st)}
	remote := "refs/remotes/origin/" + st.Branch
	if onGitHub {
		in, err := a.between(ctx, remote, "refs/heads/"+st.Branch)
		if err != nil {
			return nil, err
		}
		if len(in.Commits) > 0 {
			return nil, behindProblem(st.Branch, len(in.Commits), in.More)
		}
		out, err := a.between(ctx, "refs/heads/"+st.Branch, remote)
		if err != nil {
			return nil, err
		}
		p.Commits, p.More = out.Commits, out.More
	} else {
		out, err := a.History(ctx, "refs/heads/"+st.Branch, syncLimit)
		if err != nil {
			return nil, err
		}
		p.Commits, p.More = out.Commits, out.More
	}
	if len(p.Commits) == 0 {
		w := &Problem{Kind: ProblemInput, What: fmt.Sprintf("GitHub already has every checkpoint on %s.", st.Branch)}
		if p.Unsaved > 0 {
			w.Next, w.Step = "Save a checkpoint of your changes first; only checkpoints are uploaded.", StepSave
		}
		return nil, w
	}
	return p, nil
}

// Upload sends the plan's branch to GitHub. It is never forced; Replace
// is the separate, explicit way to replace GitHub's branch.
func (a *App) Upload(ctx context.Context, p *SyncPlan) (*gitop.Moved, error) {
	if err := a.unchanged(ctx, p.Reviewed); err != nil {
		return nil, err
	}
	r, err := a.callNet(ctx, gitop.Request{Op: gitop.OpPush, Branch: p.Branch}, true, true)
	if err != nil {
		return nil, err
	}
	return r.Moved, nil
}

// PlanGetLatest reviews getting the latest of the current branch. A plan
// with no commits means the branch is up to date.
func (a *App) PlanGetLatest(ctx context.Context) (*SyncPlan, error) {
	rv, err := a.review(ctx)
	if err != nil {
		return nil, err
	}
	p, err := a.planGetLatest(ctx)
	return withReview(p, rv, err)
}

func (a *App) planGetLatest(ctx context.Context) (*SyncPlan, error) {
	st, onGitHub, err := a.sync(ctx, true)
	if err != nil {
		return nil, err
	}
	if !onGitHub {
		return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("%s is only on this computer, so there is nothing to get.", st.Branch),
			Next: "Upload it to share it.", Step: StepUpload}
	}
	local, remote := "refs/heads/"+st.Branch, "refs/remotes/origin/"+st.Branch
	in, err := a.between(ctx, remote, local)
	if err != nil {
		return nil, err
	}
	if len(in.Commits) > 0 {
		out, err := a.between(ctx, local, remote)
		if err != nil {
			return nil, err
		}
		if len(out.Commits) > 0 {
			return nil, divergedProblem(st.Branch)
		}
	}
	return &SyncPlan{Branch: st.Branch, Commits: in.Commits, More: in.More, Unsaved: unsaved(st)}, nil
}

// GetLatest brings the plan's commits into the branch, fast-forward only.
func (a *App) GetLatest(ctx context.Context, p *SyncPlan) (*gitop.Moved, error) {
	if err := a.unchanged(ctx, p.Reviewed); err != nil {
		return nil, err
	}
	r, err := a.callNet(ctx, gitop.Request{Op: gitop.OpPull, Branch: p.Branch}, true, true)
	if err != nil {
		return nil, err
	}
	return r.Moved, nil
}

func behindProblem(branch string, n int, more bool) *Problem {
	what := fmt.Sprintf("Someone uploaded newer changes to %s on GitHub.", branch)
	if n > 0 {
		count := fmt.Sprintf("%d", n)
		if more {
			count += " or more"
		}
		what = fmt.Sprintf("Someone uploaded newer changes to %s on GitHub (%s checkpoints you do not have).", branch, count)
	}
	return &Problem{Kind: ProblemBehind, What: what,
		Safe: "Nothing was uploaded, and your work is safe on this computer.",
		Next: "Get the latest first, then upload."}
}

func divergedProblem(branch string) *Problem {
	return &Problem{Kind: ProblemDiverged,
		What: fmt.Sprintf("Both you and GitHub have new checkpoints on %s.", branch),
		Safe: "Nothing was changed, and your work is safe.",
		Next: "Combine the two first; Gitbox does not combine work without asking."}
}

// GetLatestNow gets the latest of the current branch in one step, with
// no plan to approve: it only fast-forwards, never over unsaved changes,
// and a recovery snapshot comes first. It returns what arrived.
func (a *App) GetLatestNow(ctx context.Context) (*gitop.Moved, *gitop.Log, error) {
	if a.Repo == "" {
		return nil, nil, &Problem{Kind: ProblemInput, What: "The default workspace has no project on GitHub to get from."}
	}
	rv, err := a.review(ctx)
	if err != nil {
		return nil, nil, err
	}
	st, err := a.Status(ctx)
	if err != nil {
		return nil, nil, err
	}
	if st.Branch == "" {
		return nil, nil, &Problem{Kind: ProblemInput, What: "You are looking at an old checkpoint, not a branch.",
			Next: "Switch to a branch first."}
	}
	m, err := a.GetLatest(ctx, &SyncPlan{Branch: st.Branch, Reviewed: rv})
	if err != nil {
		return nil, nil, err
	}
	l := &gitop.Log{Commits: []gitop.Commit{}}
	if m.Old != m.New {
		if l, err = a.between(ctx, m.New, m.Old); err != nil {
			return m, nil, err
		}
	}
	return m, l, nil
}

// ChangedBy lists the files that the checkpoint id changed; of one that put
// two versions together, what it brought to the first. first is whether
// there was none before it: then it has every file.
func (a *App) ChangedBy(ctx context.Context, id string) (files []gitop.DiffFile, first bool, err error) {
	if !gitop.ValidID(id) {
		return nil, false, &Problem{Kind: ProblemInput, What: "That is not a checkpoint."}
	}
	l, err := a.History(ctx, id, 1)
	if err != nil {
		return nil, false, err
	}
	if len(l.Commits) != 1 || len(l.Commits[0].Parents) == 0 {
		return nil, true, nil
	}
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpDiff, Since: l.Commits[0].Parents[0], Rev: id}, false)
	if err != nil {
		return nil, false, err
	}
	return r.Diff.Files, false, nil
}
