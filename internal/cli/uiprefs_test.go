package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/uistate"
)

// Two students at one lab PC, and nobody: each has a page of their own.
func TestPrefsOfEach(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	var errb bytes.Buffer
	who := "101"
	load, save := prefsIn(dir, func() string { return who }, Env{Stderr: &errb})
	if _, _, known := load(); known {
		t.Error("somebody new is known")
	}
	if err := save(uistate.Prefs{Theme: "dark", Level: "expert", Hints: []string{"start"}}); err != nil {
		t.Fatal(err)
	}
	who = "202"
	if _, p, known := load(); known || p.Theme != "" || p.Level != "" {
		t.Errorf("the second one has the page of the first: %+v", p)
	}
	who = ""
	if err := save(uistate.Prefs{Theme: "light"}); err != nil {
		t.Fatal(err)
	}
	if _, _, known := load(); known {
		t.Error("nobody has choices")
	}
	who = "101"
	if _, p, known := load(); !known || p.Theme != "dark" || p.Level != "expert" || len(p.Hints) != 1 {
		t.Errorf("the first one lost theirs: %+v", p)
	}
	// A damaged file: a beginner's page, a word in the log, and it is
	// written anew.
	os.WriteFile(filepath.Join(dir, uistate.FileName), []byte("{"), 0o600)
	if _, _, known := load(); known || errb.Len() == 0 {
		t.Errorf("a damaged file: %v, %q", known, errb.String())
	}
	if err := save(uistate.Prefs{Theme: "dark"}); err != nil {
		t.Fatal(err)
	}
	if _, p, known := load(); !known || p.Theme != "dark" {
		t.Errorf("after a damaged file: %+v", p)
	}
}
