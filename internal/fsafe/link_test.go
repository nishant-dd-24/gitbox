package fsafe_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

func TestLinkOnTheWay(t *testing.T) {
	for kind, link := range fsafetest.FolderLinks {
		t.Run(kind, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "a", "b"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(outside, "in"), 0o700); err != nil {
				t.Fatal(err)
			}
			link(t, outside, filepath.Join(root, "l"))
			link(t, outside, filepath.Join(root, "a", "b", "l"))
			for rel, want := range map[string]bool{
				"f": false, "a/f": false, "a/b/f": false, "none/f": false, "a/none/x/f": false,
				"l": false, "a/b/l": false, // the last part is the caller's
				"l/f": true, "l/in/f": true, "a/b/l/f": true,
			} {
				if got, err := fsafe.LinkOnTheWay(root, rel); err != nil || got != want {
					t.Errorf("%s: %v %v, want %v", rel, got, err, want)
				}
			}
		})
	}
}
