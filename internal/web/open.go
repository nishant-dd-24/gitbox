package web

import (
	"net/http"
	"slices"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
)

// Opening the project from the page (S-05, D-088). The page has two wishes,
// "editor" and "folder", and where there are several solutions it says the
// number of one in the list that it was given. No text of the page's gets
// near a program.

// opens is what the page can open: "editor" (and the folder), "folder" or "".
func (a *API) opens() string {
	switch {
	case a.o.Open == nil:
		return ""
	case a.o.Open.Name == "":
		return uiview.OpensFolder
	}
	return uiview.OpensEditor
}

func (a *API) open(w http.ResponseWriter, r *http.Request) {
	var in struct {
		What   string `json:"what"`
		Choice int    `json:"choice"` // from 1; 0 has not chosen
	}
	if !decode(w, r, &in) {
		return
	}
	o := a.o.Open
	if o == nil || in.What != "folder" && (in.What != "editor" || o.Name == "") || in.Choice != 0 && in.What != "editor" {
		refuse(w, http.StatusNotFound, "Gitbox cannot open that here.", "")
		return
	}
	if !a.begin(w, "opening the project") {
		return
	}
	defer a.finish()
	if in.What == "folder" {
		a.openFolder(w, "The folder is open")
		return
	}
	a.mu.Lock()
	offered := a.offered
	a.offered = nil
	a.mu.Unlock()
	solution := ""
	if in.Choice != 0 {
		if in.Choice < 0 || in.Choice > len(offered) {
			refuse(w, http.StatusConflict, "That list is not up to date any more.", "Press \u201cOpen in "+o.Name+"\u201d once more.")
			return
		}
		solution = offered[in.Choice-1]
	}
	if o.Show(solution) {
		opened(w, o.Name+" has it open already", "If you do not see its window, look in the taskbar.")
		return
	}
	if solution == "" {
		all := o.Solutions()
		switch len(all) {
		case 0:
			a.openFolder(w, "This project has no solution for "+o.Name+", so its folder is open")
			return
		case 1:
			solution = all[0]
		default:
			a.mu.Lock()
			a.offered = slices.Clone(all)
			a.mu.Unlock()
			names := make([]string, len(all))
			for i, s := range all {
				names[i] = textsafe.Line(s, 200)
			}
			writeJSON(w, http.StatusOK, map[string]any{"choose": names})
			return
		}
	}
	if err := o.Open(solution); err != nil {
		a.fail(w, &app.Problem{Kind: app.ProblemEditor, Err: err, Details: err.Error(),
			What: o.Name + " did not start.", Safe: "Your files are as they were.",
			Next: "Open " + o.Name + " from the Start menu, and the project in it."})
		return
	}
	opened(w, o.Name+" is starting", "It can take a minute until you see its window.")
}

func (a *API) openFolder(w http.ResponseWriter, said string) {
	if err := a.o.Open.Folder(); err != nil {
		a.fail(w, &app.Problem{Kind: app.ProblemInput, Err: err, Details: err.Error(),
			What: "The folder did not open.", Safe: "Your files are as they were.",
			Next: "Details shows where it is. You can open it from there."})
		return
	}
	opened(w, said, "If you do not see its window, look in the taskbar.")
}

func opened(w http.ResponseWriter, said, more string) {
	writeJSON(w, http.StatusOK, map[string]any{"said": said, "more": more})
}
