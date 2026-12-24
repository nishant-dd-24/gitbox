package runtimedir

import (
	"path/filepath"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

// testBase is a private base directory of the kind Create accepts.
func testBase(t *testing.T) string {
	d := t.TempDir()
	fsafetest.Allow(t, d, 0)
	return d
}

func TestBase(t *testing.T) {
	local := t.TempDir()
	t.Setenv("LocalAppData", local)
	want := filepath.Join(local, "Gitbox", "run")
	for i := 0; i < 2; i++ {
		b, cands, err := Base()
		if err != nil || b != want || len(cands) != 1 || cands[0].Reason != "" {
			t.Fatalf("Base = %q, %+v, %v; want %q", b, cands, err, want)
		}
	}
	fsafetest.CheckPrivate(t, want)
	// One that others can read is refused, never used.
	fsafetest.Allow(t, want, fsafe.Read)
	if b, cands, err := Base(); err == nil || cands[0].Reason == "" {
		t.Errorf("a shared base accepted: %q, %+v", b, cands)
	}
	t.Setenv("LocalAppData", "")
	if b, cands, err := Base(); err == nil || len(cands) != 1 {
		t.Errorf("without a user folder: %q, %+v, %v", b, cands, err)
	}
}

func TestBaseRefusesPlantedJunction(t *testing.T) {
	local, elsewhere := t.TempDir(), t.TempDir()
	t.Setenv("LocalAppData", local)
	if err := fsafe.Mkdir(filepath.Join(local, "Gitbox")); err != nil {
		t.Fatal(err)
	}
	fsafetest.Link(t, elsewhere, filepath.Join(local, "Gitbox", "run"))
	if b, _, err := Base(); err == nil {
		t.Errorf("a link accepted as %q", b)
	}
}
