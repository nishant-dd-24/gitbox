package app

import (
	"context"
	"errors"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// Watch reads a Trusted Mode repository's state without running Git
// (D-074, TRUSTED-MODE §3). Other programs change that repository at
// any moment, so each reviewed plan records the state it was made from,
// and the operation is refused when the state has changed since.
type Watch interface {
	// State is a digest of HEAD, the branch it names, packed-refs, the
	// index and the operations in progress.
	State() (string, error)
	// Files is a digest of a status and of the files it lists.
	Files(st *gitop.Status) (string, error)
}

// ProblemChanged: the repository changed after the plan was reviewed.
const ProblemChanged = "changed-after-review"

// Reviewed is the repository state a plan was made from. It is set by
// the Plan functions when the App has a Watch, and checked by the
// operation that carries the plan out.
type Reviewed struct{ seen string }

// review reads the state before the plan's own reads, so a change made
// while the plan is being made is caught too.
func (a *App) review(ctx context.Context) (Reviewed, error) {
	if a.Watch == nil {
		return Reviewed{}, nil
	}
	s, err := a.seen(ctx)
	if err != nil {
		return Reviewed{}, err
	}
	return Reviewed{seen: s}, nil
}

// Seen is the state a review would record now: the repository's state
// and its status, with the stat data of the files the status lists. It
// runs a status, so the interfaces space their looks by its cost.
func (a *App) Seen(ctx context.Context) (string, error) {
	if a.Watch == nil {
		return "", errors.New("app: no watch outside Trusted Mode")
	}
	return a.seen(ctx)
}

func (a *App) seen(ctx context.Context) (string, error) {
	state, err := a.Watch.State()
	if err != nil {
		return "", unreadable(err)
	}
	st, err := a.Status(ctx)
	if err != nil {
		return "", err
	}
	files, err := a.Watch.Files(st)
	if err != nil {
		return "", unreadable(err)
	}
	return state + " " + files, nil
}

// unchanged refuses a plan whose repository changed after its review.
// It narrows the time in which another program's change goes unseen; it
// cannot close it.
func (a *App) unchanged(ctx context.Context, rv Reviewed) error {
	if a.Watch == nil {
		return nil
	}
	if rv.seen == "" {
		return errors.New("app: a plan was carried out without a review") // a bug in Gitbox
	}
	now, err := a.seen(ctx)
	if err != nil {
		return err
	}
	if now != rv.seen {
		return &Problem{Kind: ProblemChanged,
			What: "The repository changed after the review, so Gitbox did nothing.",
			Safe: "Another program, such as your editor, a build or Git itself, changed it. Nothing was changed by Gitbox.",
			Next: "Review again."}
	}
	return nil
}

func unreadable(err error) error {
	return &Problem{Kind: ProblemChanged, Err: err, Details: err.Error(),
		What: "Gitbox could not read the repository's state to check it, so it did nothing.",
		Next: "Check that the folder is still there and readable, then review again."}
}

func (r *Reviewed) setReview(v Reviewed) { *r = v }

// withReview gives a plan the state its review read.
func withReview[P interface{ setReview(Reviewed) }](p P, rv Reviewed, err error) (P, error) {
	if err != nil {
		var none P
		return none, err
	}
	p.setReview(rv)
	return p, nil
}
