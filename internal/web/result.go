package web

import (
	"context"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// What an action asks before it is carried out, and what it leaves behind.

// result is what the page says of a finished action: one line, in the past
// tense and without a full stop, with what there is to add. Undo is what can
// still be taken back: the checkpoint, or the way back to before (back).
// Bring is the copy that Files undone files can be brought back from. All of
// it is empty when the page goes on by itself, with the files that hold two
// versions.
type result struct {
	Said  string `json:"said"`
	Undo  string `json:"undo,omitempty"`
	Bring string `json:"bring,omitempty"`
	Files int    `json:"files,omitempty"`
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

// undo takes back what was just done: a checkpoint, whose message goes back
// into the page's box, or what came in from GitHub. With new it undoes an
// older checkpoint, or one that others may have, with a new one.
func (a *API) undo(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID  string `json:"id"`
		New bool   `json:"new"`
	}
	if !decode(w, r, &in) || !a.begin(w, "undoing a checkpoint") {
		return
	}
	defer a.finish()
	ctx := a.opContext()
	if in.New {
		c, err := a.o.App.UndoWithNew(ctx, in.ID)
		if err != nil {
			a.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"said": "Undid \u201c" + textsafe.Line(c.Subject, 120) + "\u201d with a new checkpoint", "lines": []Line{}})
		return
	}
	if now, to, ok := strings.Cut(in.ID, " "); ok {
		if err := a.o.App.GoBack(ctx, now, to); err != nil {
			a.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"said": "Your project is as it was before", "lines": []Line{}})
		return
	}
	m, err := a.o.App.UndoCheckpoint(ctx, in.ID)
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

// bring brings the files back that an undo took away, from the copy made
// before it. For one that was changed since, it asks first which to keep:
// over and leave are the answers.
func (a *API) bring(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Copy  string   `json:"copy"`
		Over  []string `json:"over"`
		Leave []string `json:"leave"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !a.managed() {
		refuse(w, http.StatusNotFound, "Gitbox has no such operation here.", "")
		return
	}
	if !a.begin(w, "bringing files back") {
		return
	}
	defer a.finish()
	ctx := a.opContext()
	fs, err := a.o.App.FilesFrom(ctx, in.Copy)
	if err != nil {
		a.fail(w, err)
		return
	}
	type question struct {
		Path string `json:"path"`
		What string `json:"what"`
		Back string `json:"back"` // the label of what the copy has
	}
	ask, without := []question{}, []Line{}
	for _, f := range fs {
		name := textsafe.Line(f.Path, 0)
		switch {
		case f.Missing != "":
			without = append(without, say("warn", "The copy does not have "+name+": "+textsafe.Line(f.Missing, 200)+"."))
		case !f.Changed || slices.Contains(in.Over, f.Path) || slices.Contains(in.Leave, f.Path):
		default:
			q := question{Path: name, What: "It was changed after the undo.", Back: "Bring the earlier one back"}
			if !f.There {
				q.What = "It was deleted after the undo."
			} else if !f.Had {
				q.What, q.Back = "You had deleted it before the undo, and it was changed since.", "Delete it again"
			}
			ask = append(ask, q)
		}
	}
	if len(ask) > 0 {
		writeJSON(w, http.StatusOK, map[string]any{"ask": ask, "files": len(fs)})
		return
	}
	files, err := a.o.App.BringFiles(ctx, in.Copy, in.Over, in.Leave)
	if err != nil {
		a.fail(w, err)
		return
	}
	res := &result{Said: "Brought back " + plural(len(files), "file"), Lines: without}
	switch {
	case len(files) == 0 && len(in.Leave) > 0:
		res.Said = "Kept the files as they are now"
	case len(files) == 0:
		res.Said = "The files are as they were already"
	}
	a.tell(w, res)
}
