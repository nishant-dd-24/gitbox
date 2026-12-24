package web

import (
	"slices"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/uistate"
)

// On a lab PC the page belongs to whoever is signed in: somebody new keeps
// what they just chose, somebody known gets their own page back, and after
// a sign-out it is nobody's again (W-11).
func TestPrefsFollowThePerson(t *testing.T) {
	who := ""
	kept := map[string]uistate.Prefs{"7": {Level: "expert", Theme: "light", Hints: []string{"start"}}}
	r := newAPIRig(t, func(o *Options) {
		managedPage(o)
		o.SaveLevel = nil
		o.Prefs = func() (string, uistate.Prefs, bool) { p, ok := kept[who]; return who, p, ok }
		o.SavePrefs = func(p uistate.Prefs) error {
			if who != "" {
				kept[who] = p
			}
			return nil
		}
	})
	is := func(when, theme, level string) {
		t.Helper()
		_, st := r.call("GET", "/api/state", nil)
		if st["theme"] != theme || st["level"] != level || r.api.Theme() != theme {
			t.Errorf("%s: %v, %v", when, st["theme"], st["level"])
		}
	}
	is("nobody", "", "beginner")
	r.call("POST", "/api/theme", map[string]string{"theme": "dark"})
	is("nobody chose", "dark", "beginner")
	if len(kept) != 1 {
		t.Errorf("nobody's choice was kept: %v", kept)
	}
	who = "8"
	r.api.whoIsHere()
	is("somebody new", "dark", "beginner")
	if kept["8"].Theme != "dark" {
		t.Errorf("their choice is not kept: %v", kept)
	}
	who = "7"
	r.api.whoIsHere()
	is("somebody known", "light", "expert")
	r.call("POST", "/api/level", map[string]string{"level": "beginner"})
	if p := kept["7"]; p.Level != "beginner" || p.Theme != "light" || !slices.Equal(p.Hints, []string{"start"}) {
		t.Errorf("kept %+v", p)
	}
	who = ""
	r.api.whoIsHere()
	is("signed out", "", "beginner")
	if code, _ := r.call("POST", "/api/theme", map[string]string{"theme": "pink"}); code != 400 {
		t.Errorf("pink: %d", code)
	}
}
