package web

import (
	"net/http"
	"slices"

	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/uistate"
)

// How the page looks to the person who is here: the level, the theme and the
// hints that did their work. A lab PC has one Windows account for everybody,
// so these belong to the GitHub account, and to nobody without one (D-087).

// whoIsHere takes over the choices of whoever is signed in now. Somebody new
// keeps what they chose before they signed in; after a sign-out the page is
// again what it was for nobody.
func (a *API) whoIsHere() {
	if a.o.Prefs == nil {
		return
	}
	who, p, known := a.o.Prefs()
	a.mu.Lock()
	was := a.whose
	a.whose = who
	if was == who && a.prefs.Hints != nil {
		a.mu.Unlock()
		return
	}
	fresh := who != "" && !known
	if !fresh {
		a.prefs = p
	}
	if a.prefs.Hints == nil {
		a.prefs.Hints = []string{}
	}
	mine := a.prefs
	if !fresh && a.o.SaveLevel == nil {
		level := p.Level
		if level == "" {
			level = a.o.Level
		}
		if level != a.level {
			a.level = level
			a.publishLocked("level", level)
		}
	}
	a.publishLocked("theme", mine.Theme)
	a.mu.Unlock()
	if fresh && (mine.Level != "" || mine.Theme != "" || len(mine.Hints) > 0) {
		a.keep(mine)
	}
}

func (a *API) keep(p uistate.Prefs) error {
	if a.o.SavePrefs == nil {
		return nil
	}
	return a.o.SavePrefs(p)
}

// choose changes the choices and keeps them.
func (a *API) choose(change func(*uistate.Prefs)) error {
	a.whoIsHere() // the choice is theirs, not that of whoever was here before
	a.mu.Lock()
	change(&a.prefs)
	p := a.prefs
	p.Hints = slices.Clone(p.Hints)
	a.mu.Unlock()
	return a.keep(p)
}

// Theme is what the page is sent with: "light", "dark" or "", which follows
// the system.
func (a *API) Theme() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.prefs.Theme
}

func (a *API) setTheme(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Theme string `json:"theme"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Theme != "" && in.Theme != "light" && in.Theme != "dark" {
		refuse(w, http.StatusBadRequest, "Gitbox has no such look.", "")
		return
	}
	err := a.choose(func(p *uistate.Prefs) { p.Theme = in.Theme })
	a.publish("theme", in.Theme)
	out := map[string]any{"theme": in.Theme}
	if err != nil {
		out["note"] = "It looks like this now, but Gitbox could not keep the choice for next time: " + textsafe.Line(err.Error(), 300)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) hinted(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Contains(a.prefs.Hints, id)
}

// sawHint: its step is done. That it could not be kept only means that the
// hint comes once more.
func (a *API) sawHint(id string) {
	if !a.hinted(id) {
		a.choose(func(p *uistate.Prefs) { p.Hints = append(p.Hints, id) })
	}
}

func (a *API) closeHint(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !slices.Contains(hints, in.ID) {
		refuse(w, http.StatusBadRequest, "Gitbox has no such hint.", "")
		return
	}
	a.sawHint(in.ID)
	a.restate()
	writeJSON(w, http.StatusOK, map[string]any{})
}
