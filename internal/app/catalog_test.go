package app

import (
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/config"
)

// Every Git action of the command line and every recover action is in
// the catalogue, so the interfaces can offer all of them.
func TestCatalogCoversCommands(t *testing.T) {
	for _, id := range []string{
		"status", "branches", "upload", "get", "finish", "abort", "log", "new-branch", "switch",
		"delete-branch", "combine", "revert", "reset", "copy", "rearrange", "conflicts", "resolve",
		"diff", "save", "discard", "amend", "replace",
		"recover-list", "recover-show", "recover-diff", "recover-restore", "recover-discard", "recover-upload",
		"kept", "forget-kept",
	} {
		if _, ok := Lookup(id); !ok {
			t.Errorf("%s is not in the catalogue", id)
		}
	}
	seen := map[string]bool{}
	for _, o := range Operations() {
		if seen[o.ID] {
			t.Errorf("%s twice", o.ID)
		}
		seen[o.ID] = true
		if o.Name == "" || !config.ValidLevel(o.From) || !config.ValidLevel(o.GuidedUpTo) {
			t.Errorf("%+v", o)
		}
		found := false
		for _, s := range Screens {
			found = found || s == o.Screen
		}
		if !found {
			t.Errorf("%s: screen %q", o.ID, o.Screen)
		}
	}
}

// Addendum §7.1 and §7.4, as D-061 reads them.
func TestCatalogLevels(t *testing.T) {
	for _, o := range Operations() {
		if !o.ShownAt(config.Expert) {
			t.Errorf("%s hidden from experts", o.ID)
		}
		if !o.GuidedAt(config.Beginner) {
			t.Errorf("%s not guided for beginners", o.ID)
		}
		if o.GuidedAt(config.Expert) {
			t.Errorf("%s guided for experts", o.ID)
		}
		if o.ShownAt(config.Advanced) != true {
			t.Errorf("%s hidden from advanced users", o.ID)
		}
		if !o.CommandShownAt(config.Expert) && o.Command != "" || o.CommandShownAt(config.Advanced) {
			t.Errorf("%s: command shown wrongly", o.ID)
		}
	}
	// Rewriting history and replacing GitHub's copy are never offered
	// to beginners as an ordinary action (§7.3, §7.4).
	for _, id := range []string{"reset", "amend", "rearrange", "replace"} {
		o, _ := Lookup(id)
		if o.ShownAt(config.Beginner) || !o.Rewrites {
			t.Errorf("%s: %+v", id, o)
		}
	}
	if o, _ := Lookup("replace"); !o.GuidedAt(config.Advanced) {
		t.Error("replacing GitHub's copy must be explained to advanced users (§7.4)")
	}
	// An unchosen or unknown level is beginner.
	o, _ := Lookup("reset")
	if o.ShownAt("") || o.ShownAt("guru") {
		t.Error("unknown level shows more than beginner")
	}
}

func TestVisibleAndPalette(t *testing.T) {
	shown := Visible(config.Beginner, ScreenHistory, false)
	all := Visible(config.Beginner, ScreenHistory, true)
	if len(shown) == 0 || len(all) <= len(shown) || Hidden(config.Beginner, ScreenHistory) != len(all)-len(shown) {
		t.Fatalf("%d of %d", len(shown), len(all))
	}
	for _, o := range shown {
		if o.Screen != ScreenHistory || !o.ShownAt(config.Beginner) {
			t.Errorf("%+v", o)
		}
	}
	if Hidden(config.Expert, ScreenHistory) != 0 {
		t.Error("experts have hidden options")
	}
	// The palette reaches everything at every level.
	if len(Palette("")) != len(Operations()) {
		t.Fatal("empty query does not list all")
	}
	for q, want := range map[string]string{
		"force":        "replace",
		"cherry":       "copy",
		"undo earlier": "revert",
		"Rearr":        "rearrange",
		"rebase":       "rearrange",
	} {
		got := Palette(q)
		if len(got) == 0 || got[0].ID != want {
			t.Errorf("%q: %+v", q, got)
		}
	}
	if len(Palette("zzzz")) != 0 {
		t.Error("nonsense matched")
	}
	// Names first: "save" finds "Save a checkpoint" before others.
	if got := Palette("save"); got[0].ID != "save" {
		t.Errorf("save: %v", got[0].ID)
	}
}

// D-062: every operation is explained, with optional detail; an
// explanation that says what is lost or set aside is shown even with
// explanations off.
func TestExplanations(t *testing.T) {
	for _, o := range Operations() {
		if o.Explain == "" || o.Technical == "" {
			t.Errorf("%s: missing explanation or detail", o.ID)
		}
		if o.Rewrites && !o.Warns {
			t.Errorf("%s rewrites but does not warn", o.ID)
		}
		if Explain(o.ID, true) != o.Explain {
			t.Errorf("%s: Explain on", o.ID)
		}
		if got := Explain(o.ID, false); (got != "") != o.Warns {
			t.Errorf("%s: Explain off = %q", o.ID, got)
		}
	}
	for _, id := range []string{"discard", "reset", "replace", "abort", "recover-discard"} {
		if Explain(id, false) == "" {
			t.Errorf("%s hidden with explanations off", id)
		}
	}
	for _, id := range []string{"save", "upload", "status"} {
		if Explain(id, false) != "" {
			t.Errorf("%s shown with explanations off", id)
		}
	}
	if Explain("nope", true) != "" {
		t.Error("unknown operation explained")
	}
	for _, term := range []string{"commit", "branch", "merge", "conflict", "push", "pull", "rebase", "cherry-pick", "force push", "force-with-lease", "recovery snapshot"} {
		if Glossary[term] == "" {
			t.Errorf("glossary lacks %q", term)
		}
	}
	if !strings.Contains(Glossary["force-with-lease"], "does not remove") {
		t.Error("the lease must not be presented as a guarantee (addendum §7.4)")
	}
}
