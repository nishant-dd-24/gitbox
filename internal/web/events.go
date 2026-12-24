package web

import (
	"context"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
)

// History: one list of the checkpoints and of what Gitbox did, newest first.
// What stands for the same thing is one line, and what can be done about it
// stands beside it (docs/product-ux/INFORMATION_ARCHITECTURE.md, section 4).

type eventJSON struct {
	Time       int64  `json:"time"` // unix seconds
	Who        string `json:"who"`
	What       string `json:"what"`
	Checkpoint bool   `json:"checkpoint"`
	ID         string `json:"id,omitempty"` // of a checkpoint, by which it opens
	Short      string `json:"short,omitempty"`
	// Shared is "yes" or "no" for a checkpoint: whether GitHub has it. "" is
	// not known, or there is no such place.
	Shared string    `json:"shared,omitempty"`
	Rows   []rowJSON `json:"rows"` // the pages of an action
	More   int       `json:"more,omitempty"`
	// What can be done: taken back at once, undone with a new checkpoint, or
	// files brought back from a copy, or that copy looked at.
	Undo  string `json:"undo,omitempty"`
	New   bool   `json:"new,omitempty"`
	Bring string `json:"bring,omitempty"`
	Copy  string `json:"copy,omitempty"`
	// Entry is what the log of actions has, for those who want all of it.
	Entry *entryJSON `json:"entry,omitempty"`
}

type entryJSON struct {
	Branch     string   `json:"branch,omitempty"`
	Files      []string `json:"files"`
	MoreFiles  int      `json:"moreFiles,omitempty"`
	Remote     bool     `json:"remote"`
	Reversible string   `json:"reversible"`
	Undo       string   `json:"undo,omitempty"`
	Stopped    bool     `json:"stopped,omitempty"`
}

func entryOut(e activity.Entry) *entryJSON {
	files := []string{}
	for _, f := range e.Files {
		files = append(files, textsafe.Line(f, 300))
	}
	return &entryJSON{textsafe.Line(e.Branch, 200), files, e.MoreFiles, e.Where == activity.GitHub, e.Reversible, textsafe.Line(e.Undo, 400), e.Stopped}
}

func (a *API) history(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	failed := []problemJSON{}
	l, err := a.o.App.History(ctx, "", intParam(r, "limit", 50, 500))
	if err != nil {
		failed, l = append(failed, a.problem(err)), &gitop.Log{}
	}
	var es []activity.Entry
	bad := 0
	if a.o.Activity != nil {
		if es, bad, err = a.o.Activity(200); err != nil {
			failed = append(failed, a.problem(err))
		}
	}
	out := a.timeline(ctx, l.Commits, es)
	writeJSON(w, http.StatusOK, map[string]any{"events": out, "more": l.More, "unreadable": bad, "failed": failed})
}

// timeline makes one list of the checkpoints cs and the actions es.
func (a *API) timeline(ctx context.Context, cs []gitop.Commit, es []activity.Entry) []eventJSON {
	me, plain := a.o.App.Me(), a.plain()
	// Without these the list says less, and nothing wrong.
	waits, remote := map[string]bool{}, false
	if ahead, err := a.o.App.NotUploaded(ctx); err == nil {
		for _, c := range ahead {
			waits[c.ID] = true
		}
	}
	if b, err := a.o.App.Branches(ctx); err == nil {
		for _, x := range b.Branches {
			remote = remote || x.Remote
		}
	}
	at := map[string]int{}
	out := make([]eventJSON, 0, len(cs)+len(es))
	for i, c := range cs {
		at[c.ID] = i
		o := eventJSON{Time: c.When, Who: textsafe.Line(c.Author, 100), What: textsafe.Line(c.Subject, 600), Checkpoint: true, ID: c.ID, Rows: []rowJSON{}}
		if me != "" && c.Author == me {
			o.Who = "You"
		}
		if plain {
			o.What = plainSubject(o.What)
		} else {
			o.Short = short(c.ID)
		}
		if remote {
			o.Shared = map[bool]string{true: "no", false: "yes"}[waits[c.ID]]
		}
		// The newest, and only while nobody else can have it: without a copy
		// on GitHub all of it is here alone.
		alone := i == 0 && o.Shared != "yes"
		switch {
		case alone && len(c.Parents) == 1:
			o.Undo = c.ID
		case alone && len(c.Parents) > 1 && a.managed():
			o.Undo = back(c.ID, c.Parents[0])
		case len(c.Parents) == 1:
			o.New = a.managed()
		}
		out = append(out, o)
	}
	copies := a.copiesAt()
	for _, e := range es {
		i, same := at[e.After]
		switch e.Op {
		case "save", "combine", "finish", "revert", "copy", "amend":
			if same { // the checkpoint is there
				if out[i].Entry == nil && !plain {
					out[i].Entry = entryOut(e)
				}
				continue
			}
			if plain && (e.Op == "save" || e.Stopped) {
				continue // taken back since, or on Work until it is finished
			}
		case "resolve":
			if plain {
				continue
			}
		}
		o := eventJSON{Time: e.Time.Unix(), Who: "You", What: textsafe.Line(strings.TrimSuffix(e.Summary, "."), 400), Rows: rowsOf(named(e.Files)), More: e.MoreFiles, Copy: e.Copy}
		if a.managed() { // whoever used it
			o.Who = "This PC"
		}
		if plain {
			o.What = a.happened(e, cs, at)
		} else {
			o.Entry = entryOut(e)
		}
		switch {
		case e.Op == "discard" && e.Copy != "":
			o.Bring = e.Copy
		case e.Op == "get" && i == 0 && same && len(cs) > 0 && e.Before != "" && a.managed():
			o.Undo = back(e.After, e.Before)
		case e.Op == "upload":
			o.Copy = "" // no file changed
		case e.Copy == "" && e.Undo != "":
			o.Copy = copies(e.Time)
		}
		out = append(out, o)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	return out
}

// named makes files of a status out of their names.
func named(paths []string) []gitop.File {
	var out []gitop.File
	for _, p := range paths {
		out = append(out, gitop.File{Path: p, Kind: gitop.KindChanged, Index: "M", Worktree: "."})
	}
	return out
}

// copiesAt finds the copy that was made for an action whose entry does not
// name one: the newest in the two minutes before it.
func (a *API) copiesAt() func(t time.Time) string {
	var all []uiview.Snapshot
	if a.o.Recovery != nil {
		if st, err := a.o.Recovery.State(); err == nil {
			all = st.Snapshots
		}
	}
	return func(t time.Time) string {
		for _, s := range all { // newest first
			if d := t.Sub(s.When); s.Usable && !t.IsZero() && d >= 0 && d < 2*time.Minute {
				return textsafe.Line(s.ID, 80)
			}
		}
		return ""
	}
}

// happened says an action to a student: with numbers and names, and without
// the name of the project's one branch.
func (a *API) happened(e activity.Entry, cs []gitop.Commit, at map[string]int) string {
	files := plural(len(e.Files)+e.MoreFiles, "file")
	switch e.Op {
	case "discard":
		if len(e.Files) > 0 {
			return "Undid the changes to " + files
		}
	case "upload", "get":
		some := span(cs, at, e.Before, e.After)
		switch {
		case len(some) == 0 && e.Op == "upload":
			return "Uploaded to GitHub"
		case len(some) == 0:
			return "Got the latest from GitHub"
		case e.Op == "upload":
			return "Uploaded " + plural(len(some), "checkpoint")
		}
		said := "Got " + plural(len(some), "checkpoint")
		switch who := a.people(some); who {
		case "":
			return said + " from GitHub"
		case "You":
			return said + " of yours from another PC"
		default:
			return said + " from " + who
		}
	case "reset":
		if !strings.HasPrefix(e.Summary, "Went back") {
			return "Took back the newest checkpoint"
		}
	}
	said := app.Student(onGitHub.ReplaceAllString(e.Summary, "GitHub's work"))
	said = theCopy.ReplaceAllString(said, "a copy")
	return textsafe.Line(strings.TrimSuffix(said, "."), 400)
}

// theCopy is a copy named by its id, which says nothing to a student.
var theCopy = regexp.MustCompile(`the copy [0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}`)

// span are the checkpoints that came between two, as far as cs has all of
// them; nil if it has not.
func span(cs []gitop.Commit, at map[string]int, before, after string) []gitop.Commit {
	if _, ok := at[before]; !ok {
		return nil
	}
	had := map[string]bool{}
	walk := func(from string, see func(i int) bool) bool {
		for next := []string{from}; len(next) > 0; {
			id := next[len(next)-1]
			next = next[:len(next)-1]
			i, ok := at[id]
			if !ok {
				return false
			}
			if see(i) {
				next = append(next, cs[i].Parents...)
			}
		}
		return true
	}
	walk(before, func(i int) bool { // as far back as cs goes
		is := had[cs[i].ID]
		had[cs[i].ID] = true
		return !is
	})
	var out []gitop.Commit
	new := map[int]bool{}
	whole := walk(after, func(i int) bool {
		if had[cs[i].ID] || new[i] {
			return false
		}
		new[i] = true
		return true
	})
	if !whole {
		return nil
	}
	for i, c := range cs {
		if new[i] {
			out = append(out, c)
		}
	}
	return out
}

// event opens a checkpoint: the pages that it changed.
func (a *API) event(w http.ResponseWriter, r *http.Request) {
	fs, first, err := a.o.App.ChangedBy(r.Context(), r.URL.Query().Get("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	var paths []string
	for _, f := range fs {
		paths = append(paths, f.Path)
	}
	writeJSON(w, http.StatusOK, map[string]any{"rows": rowsOf(named(paths)), "first": first})
}

// back is the way back to how the project was before it got the checkpoint
// now, for the button "Undo".
func back(now, to string) string { return now + " " + to }
