package uistate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestState(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	s, err := Load(dir)
	if err != nil || s.MoreOpen("history") {
		t.Fatalf("%+v %v", s, err)
	}
	if err := s.SetMore("history", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMore("../x", true); err == nil {
		t.Fatal("bad screen accepted")
	}
	if err := Save(dir, s); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, FileName)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", fi.Mode().Perm())
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %o", fi.Mode().Perm())
	}
	s, err = Load(dir)
	if err != nil || !s.MoreOpen("history") || s.MoreOpen("work") {
		t.Fatalf("%+v %v", s, err)
	}
	s.SetMore("history", false)
	Save(dir, s)
	if s, _ = Load(dir); s.MoreOpen("history") {
		t.Fatal("closed screen still open")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".ui-*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

// A file that cannot be used gives the defaults and says why.
func TestStateDamaged(t *testing.T) {
	for name, c := range map[string]struct {
		body string
		mode os.FileMode
		link bool
	}{
		"broken":   {body: `{"more_options":`, mode: 0o600},
		"writable": {body: `{"more_options":{"work":true}}`, mode: 0o666},
		"large":    {body: `{"x":"` + strings.Repeat("a", maxSize) + `"}`, mode: 0o600},
		"link":     {link: true},
	} {
		dir := t.TempDir()
		p := filepath.Join(dir, FileName)
		if c.link {
			os.WriteFile(filepath.Join(dir, "real"), []byte(`{"more_options":{"work":true}}`), 0o600)
			os.Symlink("real", p)
		} else {
			os.WriteFile(p, []byte(c.body), c.mode)
			os.Chmod(p, c.mode)
		}
		s, err := Load(dir)
		if err == nil || s == nil || s.MoreOpen("work") {
			t.Errorf("%s: %+v %v", name, s, err)
		}
	}
	// Unknown screen names in the file are dropped.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, FileName), []byte(`{"more_options":{"work":true,"../../x":true}}`), 0o600)
	s, err := Load(dir)
	if err != nil || !s.MoreOpen("work") || len(s.More) != 1 {
		t.Fatalf("%+v %v", s, err)
	}
}
