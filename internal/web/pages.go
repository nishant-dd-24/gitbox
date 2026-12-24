package web

import (
	"net/http"
	"path"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// What changed, told by page (app.Pages) and by place.

// rowJSON is a row of what changed. Its ID is that of its first file.
type rowJSON struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Files []string `json:"files"`
	Short string   `json:"short"` // the files' names, for the list
	What  string   `json:"what"`
}

func rowsOf(files []gitop.File) []rowJSON {
	out := []rowJSON{}
	for _, p := range app.Pages(files) {
		r := rowJSON{Name: textsafe.Line(p.Name, 0), What: textsafe.Line(p.Happened(nil), 0)}
		names := make([]string, 0, len(p.Files))
		for _, f := range p.Files {
			r.Files = append(r.Files, textsafe.Line(f.Path, 0))
			names = append(names, textsafe.Line(path.Base(f.Path), 0))
		}
		r.ID, r.Short = r.Files[0], strings.Join(names, ", ")
		if len(names) == 1 && names[0] == r.Name { // the name is there already: where it is
			r.Short = ""
			if d := path.Dir(r.Files[0]); d != "." {
				r.Short = "in " + d
			}
		}
		out = append(out, r)
	}
	return out
}

// changes says what happened to each row, with the places counted. Counting
// reads every change, so the list is on the page before it.
func (a *API) changes(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	var st *gitop.Status
	if a.seen.work != nil {
		st = a.seen.work.Status
	}
	a.mu.Unlock()
	what := map[string]string{}
	if st == nil || len(st.Files) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"what": what})
		return
	}
	d, err := a.o.App.AllChanges(r.Context(), nil)
	if err != nil {
		a.fail(w, err)
		return
	}
	n := countPlaces(d)
	for _, p := range app.Pages(st.Files) {
		what[textsafe.Line(p.Files[0].Path, 0)] = textsafe.Line(p.Happened(n), 0)
	}
	writeJSON(w, http.StatusOK, map[string]any{"what": what})
}

// countPlaces counts the changed places of each file. A line of a file
// starts with a sign or a space in a patch, so nothing in it is taken for a
// heading.
func countPlaces(d *gitop.Diff) map[string]int {
	out := map[string]int{}
	at := -1
	for l := range strings.SplitSeq(d.Patch, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			at++
		case strings.HasPrefix(l, "@@ ") && at >= 0 && at < len(d.Files):
			out[d.Files[at].Path]++
		}
	}
	return out
}

// placeJSON is a changed place: what was there, and what is there now.
type placeJSON struct {
	Path   string   `json:"path"`
	Line   string   `json:"line,omitempty"` // of the file as it is now
	Before []string `json:"before,omitempty"`
	Now    []string `json:"now,omitempty"`
	Note   string   `json:"note,omitempty"` // why there is nothing to show
}

// placesOf turns the lines of a patch into places. The lines around a change
// are left out, and those between two changes of one place stand in both.
func placesOf(lines []diffLine, files []gitop.DiffFile) []placeJSON {
	out := []placeJSON{}
	at := -1
	var cur []diffLine
	var line string
	end := func() {
		first, last := -1, -1
		for i, l := range cur {
			if l.Kind != "ctx" {
				if first < 0 {
					first = i
				}
				last = i
			}
		}
		if first >= 0 && at >= 0 && at < len(files) {
			p := placeJSON{Path: textsafe.Line(files[at].Path, 0), Line: line}
			for _, l := range cur[first : last+1] {
				if l.Kind != "add" {
					p.Before = append(p.Before, l.Text[1:])
				}
				if l.Kind != "del" {
					p.Now = append(p.Now, l.Text[1:])
				}
			}
			out = append(out, p)
		}
		cur = nil
	}
	had := map[int]bool{}
	for _, l := range lines {
		switch l.Kind {
		case "file":
			if strings.HasPrefix(l.Text, "diff --git") {
				end()
				at++
			}
		case "hunk":
			end()
			had[at] = true
			line = ""
			if m := hunkHead.FindStringSubmatch(l.Text); m != nil {
				line = m[3]
				if m[3] == "0" { // nothing is left of it here
					line = m[1]
				}
			}
		case "add", "del", "ctx":
			if l.Text != "" {
				cur = append(cur, l)
			}
		}
	}
	end()
	for i, f := range files {
		note := ""
		switch {
		case f.Large:
			note = "This file is too large to show here."
		case f.Binary:
			note = "This file is not text, so there is nothing to show here."
		case !had[i] && f.Added == 0 && f.Deleted == 0:
			note = "Nothing in this file changed that can be shown."
		}
		if note != "" {
			out = append(out, placeJSON{Path: textsafe.Line(f.Path, 0), Note: note})
		}
	}
	return out
}
