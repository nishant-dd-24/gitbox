package web

import (
	"context"
	"net/http"
	"strings"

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
	Settled   []string `json:"settled"` // can be chosen again
	who       string
}

// other is whose work is being combined with what is here.
func (a *API) other(ctx context.Context, s *gitop.Status) side {
	a.mu.Lock()
	known := a.seen.other
	a.mu.Unlock()
	if known.of == s.Merging {
		return known
	}
	// Begun by another program, or before Gitbox was opened.
	o := side{of: s.Merging, work: "another branch", version: "their version", column: "Theirs"}
	b, err := a.o.App.Branches(ctx)
	if err != nil {
		return o // asked again the next time
	}
	for _, x := range b.Branches {
		if x.Remote && x.Name == s.Upstream && x.Head == s.Merging {
			cs, err := a.o.App.Coming(ctx, s.Merging)
			if err != nil {
				return o
			}
			o = sideOf(s.Merging, a.people(cs))
		}
	}
	a.know(o)
	return o
}

func (a *API) know(o side) {
	a.mu.Lock()
	a.seen.other = o
	a.mu.Unlock()
}

func (a *API) combining(ctx context.Context, s *gitop.Status) *combiningJSON {
	if s.Merging == "" || !a.managed() {
		return nil
	}
	other := a.other(ctx, s)
	c := &combiningJSON{Theirs: other.column, Conflicts: []string{}, Settled: []string{}, who: other.who}
	for _, f := range s.Files {
		if f.Kind == gitop.KindConflict {
			c.Conflicts = append(c.Conflicts, textsafe.Line(f.Path, 0))
		}
	}
	for _, p := range s.Settled {
		c.Settled = append(c.Settled, textsafe.Line(p, 0))
	}
	branch := textsafe.Line(s.Branch, 200)
	if len(c.Conflicts) == 0 {
		c.Words = []string{a.words("Finishing saves " + other.both() + " together as a checkpoint" + map[bool]string{false: " on " + branch}[a.plain()] + ".")}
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
	p, err := a.o.App.PlanCombine(ctx, s.Upstream)
	if err != nil {
		return nil, err
	}
	o := sideOf("", a.people(p.Commits))
	if len(p.Commits) > 0 {
		o.of = p.Commits[0].ID
	}
	p.Message = o.message()
	a.know(o)
	return p, nil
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
func (a *API) combine(ctx context.Context, p *app.CombinePlan) (*result, error) {
	c, err := a.o.App.Combine(ctx, p)
	if err != nil {
		return nil, err
	}
	if len(c.Conflicts) > 0 {
		return &result{}, nil
	}
	r := a.combined(c.Branch)
	r.Undo = back(c.New, c.Old)
	return r, nil
}

func (a *API) combined(branch string) *result {
	what := textsafe.Line(branch, 200)
	if a.plain() {
		what = "the project here"
	}
	return &result{Said: "Combined: " + what + " has " + a.lastOther().both() + " now",
		Lines: []Line{say("second", "Run the project once before you upload it.")}}
}

// lastOther is whose work was combined last.
func (a *API) lastOther() side {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.seen.other.of == "" {
		return sideOf("", "")
	}
	return a.seen.other
}

func abortReview() []Line {
	return []Line{say("warn", "This puts your files back as they were before combining. What you chose for each file goes too."),
		say("second", "Your checkpoints and GitHub's stay, and you can combine them again. A recovery snapshot of the files as they are now is kept first.")}
}

func (a *API) abort(ctx context.Context, _ string) (*result, error) {
	s, err := a.o.App.AbortCombine(ctx)
	if err != nil {
		return nil, err
	}
	return &result{Said: map[bool]string{false: "Back at " + short(s.ID) + ", as before combining", true: "Everything is as it was before combining"}[a.plain()]}, nil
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
	theirs := a.lastOther().version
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
	if c.Settled && r.URL.Query().Get("result") != "" {
		words, lines = resultOf(c)
	}
	writeJSON(w, http.StatusOK, map[string]any{"words": words, "lines": lines, "choices": choices})
}

// resultOf is a settled file as it is now, wherever the versions differed.
func resultOf(c *gitop.Conflict) (words []string, lines []diffLine) {
	lines = []diffLine{}
	switch {
	case c.Gone:
		return []string{"The file is deleted in the result."}, lines
	case c.Binary:
		words = append(words, "This file is not text, so Gitbox cannot show it. It is in the project's folder.")
	case !c.HasOurs || !c.HasTheirs:
		words = append(words, "The file stays in the result.")
	case len(c.Result) == 0:
		words = append(words, "Both versions are the same there now.")
	default:
		words = append(words, "This is how the file is now, wherever the two versions differed.")
	}
	if c.Edited {
		words = append(words, "You changed the file since. \u201cUse the file as I edited it\u201d takes that too.")
	}
	for _, l := range c.Result {
		kind := map[string]string{gitop.FromOurs: "mine", gitop.FromTheirs: "theirs", gitop.FromNeither: "new", gitop.FromGap: "gap", "": "ctx"}[l.From]
		lines = append(lines, diffLine{Kind: kind, Text: textsafe.Line(strings.ReplaceAll(l.Text, "\t", "    "), 2000)})
	}
	if c.Cut {
		words = append(words, "There is more than fits here; the file itself has all of it.")
	}
	return words, lines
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
	if l, err := a.o.App.History(a.opContext(), s.ID, 1); err == nil && len(l.Commits) == 1 && len(l.Commits[0].Parents) > 1 {
		out.Undo = back(s.ID, l.Commits[0].Parents[0])
	}
	if !a.plain() {
		out.Said += ", in checkpoint " + short(s.ID)
	}
	a.tell(w, out)
}
