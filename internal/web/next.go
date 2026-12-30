package web

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
)

// The state of the project in words, with what comes next: uiview.Next says
// it, and here is what it is told. The page gets it with the status, and as
// an event when only the backup or the sign-in changed.

var hints = []string{uiview.HintStart, uiview.HintCheckpoint, uiview.HintBackup, uiview.HintGit}

// seen is what the state was made of last, under API.mu.
type seen struct {
	work  *uiview.Work // without what is asked anew each time
	key   string       // what last and news belong to; "" reads them again
	last  *gitop.Commit
	news  []gitop.Commit
	edits *app.EditorState
	// checked is when GitHub was asked last, and later that the user put
	// the sign-in off.
	checked time.Time
	later   bool
	team    int // how often Gitbox itself had found news, when last told
	second  *app.SecondHistory
	other   side // whose work is combined with what is here
	nr      int  // of the last stepJSON
}

// stepJSON is the state in words, with a number: two answers can overtake
// each other on their way, and the page keeps the one that was made last.
type stepJSON struct {
	uiview.Step
	Nr int `json:"nr"`
}

// paused is the other history that stops the work, nil if none does.
func (a *API) paused() *app.SecondHistory {
	if a.o.Repair == nil {
		return nil
	}
	h := a.o.Repair.Look()
	a.mu.Lock()
	a.seen.second = h
	a.mu.Unlock()
	return h
}

func (a *API) next(ctx context.Context, s *gitop.Status, c *combiningJSON, paused bool) stepJSON {
	key := fmt.Sprintf("%s %s %s %d %d", s.Head, s.Branch, s.Upstream, s.Ahead, s.Behind)
	a.mu.Lock()
	known := a.seen.key == key
	a.mu.Unlock()
	if !known && !paused {
		last, news, err := a.o.App.Around(ctx, s)
		if err != nil { // the state is told without them, and they are asked again
			last, news, key = nil, nil, ""
		}
		a.mu.Lock()
		a.seen.key, a.seen.last, a.seen.news = key, last, news
		a.mu.Unlock()
	}
	w := &uiview.Work{Status: s, Paused: paused, Combining: c != nil, Combines: a.managed()}
	if c != nil {
		w.Other = c.who
	}
	if i := strings.LastIndexByte(a.o.Repo, '/'); i >= 0 {
		w.Project = a.o.Repo[i+1:]
	}
	if a.managed() && a.o.Activity != nil {
		es, bad, err := a.o.Activity(1)
		w.Untouched = err == nil && len(es) == 0 && bad == 0
	}
	a.mu.Lock()
	a.seen.work = w
	a.mu.Unlock()
	return *a.step()
}

// step says the state from what is known, and asks Git and GitHub nothing.
// It is nil before the first status.
func (a *API) step() *stepJSON {
	a.mu.Lock()
	if a.seen.work == nil {
		a.mu.Unlock()
		return nil
	}
	w := *a.seen.work
	w.Last, w.New, w.Editor, w.Checked, w.Later, w.Second = a.seen.last, a.seen.news, a.seen.edits, a.seen.checked, a.seen.later, a.seen.second
	a.seen.nr++
	nr, level := a.seen.nr, a.level
	a.mu.Unlock()
	if level != config.Beginner {
		w.Names = gitLabels
	}
	w.Now, w.Me, w.Opens = a.o.Now(), a.o.App.Me(), a.opens()
	if a.o.Backup != nil {
		b := a.o.Backup.State()
		if w.Backup = &b; b.Checked.After(w.Checked) {
			w.Checked = b.Checked
		}
	}
	s := uiview.Next(w)
	if a.plain() {
		if s.State == uiview.StateChanged {
			a.sawHint(uiview.HintStart)
		}
		s.Hint = uiview.HintFor(w, s, a.hinted)
	}
	for _, p := range []*string{&s.Headline, &s.Sentence, &s.Note} {
		*p = a.words(*p)
	}
	return &stepJSON{s, nr}
}

// restate tells the page the state again, after a change that is not in the
// project itself.
func (a *API) restate() {
	if s := a.step(); s != nil {
		a.publish("next", s)
	}
}

// found is whether there is news from GitHub that the page has not heard of.
func (a *API) found(news int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	is := news != a.seen.team
	a.seen.team = news
	return is
}

// asked notes that GitHub was asked what it has: an operation that reached
// it, whether or not it then went on.
func (a *API) asked(op string, err error) {
	if op != "get" && op != "upload" {
		return
	}
	var p *app.Problem
	if err != nil && (!errors.As(err, &p) || p.Kind != app.ProblemDiverged && p.Kind != app.ProblemBehind && p.Kind != app.ProblemLocalChanges) {
		return
	}
	a.mu.Lock()
	a.seen.checked = a.o.Now()
	a.mu.Unlock()
}

// editorOut is what the page hears of the editor, with the state in words
// that goes with it.
func (a *API) editorOut(s app.EditorState) map[string]any {
	a.mu.Lock()
	a.seen.edits = &s
	a.mu.Unlock()
	out := map[string]any{"words": editorWords(s), "unsaved": len(s.Unsaved)}
	if n := a.step(); n != nil {
		out["next"] = n
	}
	return out
}
