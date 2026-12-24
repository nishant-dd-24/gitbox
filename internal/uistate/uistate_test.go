package uistate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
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
	fsafetest.CheckPrivate(t, filepath.Join(dir, FileName))
	fsafetest.CheckPrivate(t, dir)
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
		open bool
		link bool
	}{
		"broken":   {body: `{"more_options":`},
		"writable": {body: `{"more_options":{"work":true}}`, open: true},
		"large":    {body: `{"x":"` + strings.Repeat("a", maxSize) + `"}`},
		"link":     {link: true},
	} {
		dir := t.TempDir()
		p := filepath.Join(dir, FileName)
		if c.link {
			real := filepath.Join(t.TempDir(), "real")
			os.WriteFile(real, []byte(`{"more_options":{"work":true}}`), 0o600)
			if err := os.Symlink(real, p); err != nil {
				continue // Windows lets few accounts make one
			}
		} else {
			os.WriteFile(p, []byte(c.body), 0o600)
			if c.open {
				fsafetest.Allow(t, p, fsafe.Read|fsafe.Write)
			}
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
