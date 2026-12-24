package runtimedir

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

func TestCreateRemoveList(t *testing.T) {
	base := testBase(t)
	if _, err := Create(base, "../evil"); err == nil {
		t.Fatal("invalid id accepted")
	}
	id := "0123456789abcdef"
	d, err := Create(base, id)
	if err != nil {
		t.Fatal(err)
	}
	fsafetest.CheckPrivate(t, d.Path)
	if err := os.WriteFile(d.Join("x"), []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}
	ids, err := List(base)
	if err != nil || len(ids) != 1 || ids[0] != id {
		t.Fatalf("List = %v, %v", ids, err)
	}
	if err := d.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(d.Path); !os.IsNotExist(err) {
		t.Fatal("dir survived Remove")
	}
}

func TestCreateRejectsSymlinkBase(t *testing.T) {
	base := testBase(t)
	link := filepath.Join(base, "link")
	fsafetest.Link(t, base, link)
	if _, err := Create(link, "0123456789abcdef"); err == nil {
		t.Fatal("symlinked base accepted")
	}
}
