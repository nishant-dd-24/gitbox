package web

import (
	"context"
	"fmt"
	"net/http"
	"path"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// What an action asks before it is carried out, and what it leaves behind.

// result is what the page says of a finished action: one line, in the past
// tense and without a full stop, with what there is to add. Undo is the
// checkpoint that can still be taken back. All of it is empty when the page
// goes on by itself, with the files that hold two versions.
type result struct {
	Said  string `json:"said"`
	Undo  string `json:"undo,omitempty"`
	Lines []Line `json:"lines"`
}

func (a *API) tell(w http.ResponseWriter, r *result) {
	r.Said = a.words(r.Said)
	if r.Lines = a.lines(r.Lines); r.Lines == nil {
		r.Lines = []Line{}
	}
	writeJSON(w, http.StatusOK, r)
}

// quick is whether there is nothing to decide: the press was the decision.
// What loses something is always looked at first. On Linux those who chose
// Git's own words also see its command first (D-062).
func (a *API) quick(rv *review, level string) bool {
	if rv.Danger || len(rv.Ask) > 0 {
		return false
	}
	return a.managed() || level == config.Beginner
}

// githubMost is the largest file that GitHub takes.
const githubMost = 100 << 20

// askSave says what has to be decided before a checkpoint: each with what
// solves it.
func (a *API) askSave(p *app.CheckpointPlan) (ask, leave, whole []string) {
	if n := len(p.Editor.Unsaved); n > 0 {
		ask = append(ask, "What is not saved in "+p.Editor.Name+" would be missing from the checkpoint.")
	}
	for _, f := range p.Apart {
		ask = append(ask, fmt.Sprintf("%s would be left out, and it belongs to what you chose.", textsafe.Line(path.Base(f), 200)))
		whole = append(whole, textsafe.Line(f, 0))
	}
	if a.o.Size != nil {
		for _, f := range p.Files {
			if n := a.o.Size(f.Path); n > githubMost {
				ask = append(ask, fmt.Sprintf("%s has %d MB. GitHub takes no file over 100 MB, so this checkpoint could not be uploaded.", textsafe.Line(path.Base(f.Path), 200), n>>20))
				leave = append(leave, textsafe.Line(f.Path, 0))
			}
		}
	}
	return ask, leave, whole
}

// saved is the result of a checkpoint. It can be taken back while it is the
// newest one and only here, unless it is the first.
func (a *API) saved(ctx context.Context, s *gitop.Saved, text string) *result {
	first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	r := &result{Said: "Saved \u201c" + textsafe.Line(first, 120) + "\u201d"}
	if !a.plain() {
		r.Said += " as " + short(s.ID)
	}
	if l, err := a.o.App.History(ctx, s.ID, 1); err == nil && len(l.Commits) == 1 && len(l.Commits[0].Parents) == 1 {
		r.Undo = s.ID
	}
	return r
}

// got is the result of getting the latest.
func (a *API) got(mv *gitop.Moved, l *gitop.Log) *result {
	if mv.Old == mv.New || l == nil || len(l.Commits) == 0 {
		return &result{Said: "You have the newest version"}
	}
	n := plural(len(l.Commits), "new checkpoint")
	if l.More {
		n = "more than " + n
	}
	r := &result{Said: "Got " + n}
	const most = 5
	for _, c := range l.Commits[:min(most, len(l.Commits))] {
		r.Lines = append(r.Lines, commitLine(c))
	}
	if len(l.Commits) > most || l.More {
		r.Lines = append(r.Lines, say("second", "And older ones."))
	}
	return r
}

// undo takes back the checkpoint that was just saved. Its message goes back
// into the page's box.
func (a *API) undo(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !decode(w, r, &in) || !a.begin(w, "undoing a checkpoint") {
		return
	}
	defer a.finish()
	m, err := a.o.App.UndoCheckpoint(a.opContext(), in.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.mu.Lock()
	a.draft = m
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"text": m,
		"said": "Took back \u201c" + textsafe.Line(m, 120) + "\u201d. Its changes are among your files again", "lines": []Line{}})
}
