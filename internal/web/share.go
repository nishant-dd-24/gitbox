package web

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
)

// Uploading and getting the latest in one press (Managed Mode). Neither ends
// in a refusal when somebody else was faster: their work is brought in, and
// where both changed the same lines the page asks. Nothing is ever forced.

// side is whose work comes in beside the user's, in the words that need it.
type side struct {
	of      string // the commit that comes in
	who     string // as uiview.People says it
	work    string // "Rohan Iyer's work"
	version string // "Rohan Iyer's version", of a file
	column  string // "Rohan Iyer's", beside a line
}

func sideOf(of, who string) side {
	s := side{of: of, who: who}
	switch {
	case who == "":
		s.work, s.version, s.column = "GitHub's work", "GitHub's version", "GitHub"
	case who == "You":
		s.work, s.version, s.column = "your work from another PC", "the version from another PC", "Other PC"
	case strings.Contains(who, " and ") || who[0] >= '0' && who[0] <= '9': // more than one
		s.work, s.version, s.column = "the work of "+who, "the team's version", "Team"
	default:
		s.work, s.version, s.column = who+"'s work", who+"'s version", who+"'s"
	}
	return s
}

// message is what the checkpoint that puts both together is called.
func (s side) message() string {
	if s.who == "You" {
		return "Combine my work from another PC"
	}
	return "Combine " + s.work + " with mine"
}

// both is what the project has afterwards.
func (s side) both() string {
	if s.who == "You" {
		return "your work from here and from another PC"
	}
	return s.work + " and yours"
}

// people names who made cs.
func (a *API) people(cs []gitop.Commit) string { return uiview.People(cs, a.o.App.Me()) }

func isKind(err error, kind string) bool {
	var p *app.Problem
	return errors.As(err, &p) && p.Kind == kind
}

// upload sends p; nil has it look at GitHub first.
func (a *API) upload(ctx context.Context, p *app.SyncPlan) (*result, error) {
	for try := 0; ; try++ {
		if p != nil {
			mv, err := a.o.App.Upload(ctx, p)
			if err == nil {
				r := &result{Said: "Uploaded " + plural(len(p.Commits), "checkpoint")}
				if !a.plain() {
					r.Said += "; GitHub now has " + textsafe.Line(mv.Branch, 200) + " at " + short(mv.New)
				}
				return r, nil
			}
			if !a.managed() || !isKind(err, app.ProblemBehind) || try > 1 {
				return nil, err
			}
		}
		// Somebody was faster, maybe only just now.
		var err error
		if p, err = a.o.App.PlanUpload(ctx, true); isKind(err, app.ProblemBehind) {
			return a.bringIn(ctx, true)
		} else if err != nil {
			return nil, err
		}
	}
}

// get gets the latest.
func (a *API) get(ctx context.Context) (*result, error) {
	mv, l, err := a.o.App.GetLatestNow(ctx)
	if err == nil {
		return a.got(mv, l), nil
	}
	if a.managed() && isKind(err, app.ProblemDiverged) {
		return a.bringIn(ctx, false)
	}
	return nil, err
}

// bringIn puts what GitHub has, as fetched just now, together with the
// checkpoints here. first is whether an upload waits for it.
func (a *API) bringIn(ctx context.Context, first bool) (*result, error) {
	p, err := a.planCombine(ctx)
	if err != nil {
		return nil, err
	}
	who := a.people(p.Commits)
	r, err := a.combine(ctx, p)
	if err != nil || !first {
		return r, err
	}
	n := plural(len(p.Commits), "checkpoint")
	if p.More {
		n = "more than " + n
	}
	switch who {
	case "":
		n = "There were " + n + " on GitHub that you did not have"
	case "You":
		n = "You had uploaded " + n + " from another PC"
	default:
		n = who + " had uploaded " + n + " before you"
	}
	if r.Said == "" { // there is something to choose first
		r.Said = n + ", so nothing is uploaded yet"
		return r, nil
	}
	r.Lines = []Line{say("second", n+", so nothing is uploaded yet. Run the project once, then upload.")}
	return r, nil
}

// got is the result of getting the latest: who did what.
func (a *API) got(mv *gitop.Moved, l *gitop.Log) *result {
	if mv.Old == mv.New || l == nil || len(l.Commits) == 0 {
		return &result{Said: "You have the newest version"}
	}
	n := plural(len(l.Commits), "checkpoint")
	if l.More {
		n = "more than " + n
	}
	r := &result{Said: "Got " + n}
	switch who := a.people(l.Commits); who {
	case "":
		r.Said += " from GitHub"
	case "You":
		r.Said += " of yours from another PC"
	default:
		r.Said += " from " + who
	}
	if a.managed() {
		r.Undo = back(mv.New, mv.Old)
	}
	if a.plain() {
		const most = 3
		var names []string
		for _, c := range l.Commits[:min(most, len(l.Commits))] {
			names = append(names, strings.TrimRight(textsafe.Line(plainSubject(c.Subject), 60), "."))
		}
		r.Said += ": " + strings.Join(names, ", ")
		if more := len(l.Commits) - most; l.More {
			r.Said += " and more"
		} else if more > 0 {
			r.Said += fmt.Sprintf(" and %d more", more)
		}
		return r
	}
	const most = 5
	for _, c := range l.Commits[:min(most, len(l.Commits))] {
		r.Lines = append(r.Lines, commitLine(c))
	}
	if len(l.Commits) > most || l.More {
		r.Lines = append(r.Lines, say("second", "And older ones."))
	}
	return r
}
