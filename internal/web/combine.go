package web

import (
	"context"
	"fmt"
	"net/http"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// Combining on the page (D-086 x): what GitHub has comes into the branch,
// and where both changed the same lines the page shows both versions and
// asks. It is offered in Managed Mode; elsewhere it is 'gitbox git'.

// combiningJSON is a combination that is not finished.
type combiningJSON struct {
	Words     []string `json:"words"`
	Theirs    string   `json:"theirs"` // whose the other version is
	Conflicts []string `json:"conflicts"`
}

func (a *API) combining(ctx context.Context, s *gitop.Status) *combiningJSON {
	if s.Merging == "" || !a.managed() {
		return nil
	}
	c := &combiningJSON{Theirs: "Theirs", Conflicts: []string{}}
	from := "another branch"
	if b, err := a.o.App.Branches(ctx); err == nil {
		for _, x := range b.Branches {
			if x.Remote && x.Name == s.Upstream && x.Head == s.Merging {
				from, c.Theirs = "GitHub's work", "GitHub"
			}
		}
	}
	for _, f := range s.Files {
		if f.Kind == gitop.KindConflict {
			c.Conflicts = append(c.Conflicts, textsafe.Line(f.Path, 0))
		}
	}
	branch := textsafe.Line(s.Branch, 200)
	if len(c.Conflicts) == 0 {
		c.Words = []string{a.words("Finishing saves " + from + " and yours together as a checkpoint" + map[bool]string{false: " on " + branch}[a.plain()] + ".")}
		return c
	}
	edit := "in your editor"
	if n := a.editorName(); n != "" {
		edit = "in " + n
	}
	c.Words = []string{
		"Both sides changed the same lines. Choose for each file; nothing is recorded until you finish.",
		"Keeping one version keeps that whole file: what only the other one has is left out.",
		"\u201cKeep both\u201d puts your lines first and the other ones after them, wherever both changed something. It suits two additions, such as two new pages in the project file.",
		"To mix them yourself, open the file " + edit + ". Both versions are in it, between <<<<<<< and >>>>>>>. Leave only what you want, save the file, and come back.",
	}
	return c
}

// planCombine reviews bringing in what GitHub has on this branch, as last
// fetched.
func (a *API) planCombine(ctx context.Context) (*app.CombinePlan, error) {
	s, err := a.o.App.Status(ctx)
	if err != nil {
		return nil, err
	}
	if s.Upstream == "" {
		return nil, &app.Problem{Kind: app.ProblemInput, What: "This branch is not on GitHub yet, so there is nothing to combine it with.", Step: app.StepUpload}
	}
	return a.o.App.PlanCombine(ctx, s.Upstream)
}

func combineReview(p *app.CombinePlan, plain bool) []Line {
	into := textsafe.Line(p.Into, 200)
	if plain {
		into = "your project"
	}
	n := plural(len(p.Commits), "checkpoint")
	if p.More {
		n = "more than " + n
	}
	r := []Line{say("strong", "Brings "+n+" from GitHub into "+into+":")}
	for _, c := range p.Commits {
		r = append(r, commitLine(c))
	}
	if p.More {
		r = append(r, say("second", "And older ones."))
	}
	if p.Unsaved > 0 {
		r = append(r, say("second", plural(p.Unsaved, "changed file")+" not in a checkpoint will stay as they are. If combining would change one of them, it stops and changes nothing."))
	}
	return append(r, say("second", "Where both of you changed the same lines, you choose what stays. Until you finish, you can go back to how things are now."))
}

// combine does it. With conflicts it says nothing: the page then shows
// what is to settle.
func (a *API) combine(ctx context.Context, p *app.CombinePlan) ([]Line, error) {
	c, err := a.o.App.Combine(ctx, p)
	if err != nil {
		return nil, err
	}
	if len(c.Conflicts) > 0 {
		return []Line{}, nil
	}
	return a.combined(c.Branch), nil
}

func (a *API) combined(branch string) []Line {
	what := textsafe.Line(branch, 200)
	if a.plain() {
		what = "the project here"
	}
	return []Line{say("ok", "Combined: "+what+" has GitHub's work and yours now."),
		say("plain", a.o.Backup.NotUploaded())}
}

func abortReview() []Line {
	return []Line{say("warn", "This puts your files back as they were before combining. What you chose for each file goes too."),
		say("second", "Your checkpoints and GitHub's stay, and you can combine them again. A recovery snapshot of the files as they are now is kept first.")}
}

func (a *API) abort(ctx context.Context, _ string) ([]Line, error) {
	s, err := a.o.App.AbortCombine(ctx)
	if err != nil {
		return nil, err
	}
	return []Line{say("ok", map[bool]string{false: "Back at " + short(s.ID) + ", as before combining.", true: "Everything is as it was before combining."}[a.plain()])}, nil
}

// choice is one way to settle a file.
type choice struct {
	Take  string `json:"take"`
	Label string `json:"label"`
}

var takes = map[string]string{"mine": gitop.TakeOurs, "theirs": gitop.TakeTheirs, "both": gitop.TakeBoth, "edited": gitop.TakeEdited}

// conflict shows both versions of one file: every place where they
// differ, as keeping one side keeps all of it.
func (a *API) conflict(w http.ResponseWriter, r *http.Request) {
	if !a.managed() {
		refuse(w, http.StatusNotFound, "Gitbox has no such operation here.", "")
		return
	}
	c, err := a.o.App.ConflictVersions(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		a.fail(w, err)
		return
	}
	theirs := "their version"
	if r.URL.Query().Get("theirs") == "GitHub" {
		theirs = "GitHub's version"
	}
	words, lines, more := []string{}, []diffLine{}, c.Cut
	var choices []choice
	switch {
	case !c.HasOurs:
		words = append(words, "You deleted this file, and "+theirs+" has changes in it.")
		choices = []choice{{"theirs", "Keep " + theirs}, {"mine", "Leave it deleted"}}
	case !c.HasTheirs:
		words = append(words, "You changed this file, and it is deleted in "+theirs+".")
		choices = []choice{{"mine", "Keep your version"}, {"theirs", "Delete it here too"}}
	case c.Binary:
		words = append(words, "This file is not text, so Gitbox cannot show or mix the two versions.")
		choices = []choice{{"mine", "Keep your version"}, {"theirs", "Keep " + theirs}}
	default:
		all, left := splitPatch(c.Patch)
		more = more || left > 0
		for _, l := range all {
			kind := map[string]string{"del": "mine", "add": "theirs", "ctx": "ctx", "hunk": "gap"}[l.Kind]
			if kind == "" || kind == "gap" && len(lines) == 0 {
				continue
			}
			text := l.Text
			if kind == "gap" {
				text = ""
			} else if text != "" {
				text = text[1:] // the patch's own + or -
			}
			lines = append(lines, diffLine{Kind: kind, Text: text})
		}
		choices = []choice{{"mine", "Keep your version"}, {"theirs", "Keep " + theirs}, {"both", "Keep both"}, {"edited", "Use the file as I edited it"}}
	}
	if more {
		words = append(words, "They differ in more places than fit here; the file itself has all of them.")
	}
	writeJSON(w, http.StatusOK, map[string]any{"words": words, "lines": lines, "choices": choices})
}

// settle settles one file.
func (a *API) settle(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
		Take string `json:"take"`
	}
	if !decode(w, r, &in) {
		return
	}
	if takes[in.Take] == "" || !a.managed() {
		refuse(w, http.StatusBadRequest, "Gitbox has no such operation here.", "")
		return
	}
	if !a.begin(w, "settling "+textsafe.Line(in.Path, 200)) {
		return
	}
	defer a.finish()
	if _, err := a.o.App.Resolve(a.opContext(), []string{in.Path}, takes[in.Take]); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

// finishCombine records the combination: the files on the page were its
// review.
func (a *API) finishCombine(w http.ResponseWriter, _ *http.Request) {
	if !a.managed() {
		refuse(w, http.StatusNotFound, "Gitbox has no such operation here.", "")
		return
	}
	if !a.begin(w, "finishing the combination") {
		return
	}
	defer a.finish()
	s, err := a.o.App.FinishCombine(a.opContext())
	if err != nil {
		a.fail(w, err)
		return
	}
	out := a.combined(s.Branch)
	if !a.plain() {
		out = append(out, say("second", fmt.Sprintf("It is checkpoint %s.", short(s.ID))))
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": a.lines(out)})
}
