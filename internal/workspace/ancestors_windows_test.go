package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

// F-07 on Windows: a folder below one that other accounts can change
// could be renamed away and replaced by them.
func TestRefusesOpenParent(t *testing.T) {
	m := newMgr(t)
	id, _ := ParseID("octo/hello")
	if _, err := m.Open(id); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(m.Root)
	fsafetest.Allow(t, parent, fsafe.Read|fsafe.Write)
	want := parent + " can be changed by "
	if _, err := m.Open(id); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Open below a folder others can change: %v", err)
	}
	if _, err := m.Existing(id); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Existing below a folder others can change: %v", err)
	}
	if rel, err := m.Lock(id); err == nil || !strings.Contains(err.Error(), want) {
		if rel != nil {
			rel()
		}
		t.Errorf("Lock below a folder others can change: %v", err)
	}
	// One level further up counts as well.
	fsafetest.Allow(t, parent, 0)
	fsafetest.Allow(t, filepath.Dir(parent), fsafe.Read|fsafe.Write)
	if _, err := m.Open(id); err == nil {
		t.Error("a folder two levels up that others can change was accepted")
	}
	// Reading and making new folders does no harm.
	fsafetest.Allow(t, filepath.Dir(parent), 0)
	if out, err := exec.Command("icacls", filepath.Dir(parent), "/grant", "*S-1-5-32-545:(RX,AD)").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if _, err := m.Open(id); err != nil {
		t.Errorf("below a folder where others may make folders: %v", err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, parent).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := CheckAncestors(filepath.Join(link, "state")); err == nil {
		t.Error("a path through a junction was accepted")
	}
}

// The places a student would use without thinking about it.
func TestUsualPlaces(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckAncestors(filepath.Join(home, "Gitbox", "workspaces")); err != nil {
		t.Errorf("below the user folder: %v", err)
	}
	// In the public folder everybody may add folders, but not touch one
	// that Gitbox made private. One made there in the usual way is
	// everybody's to change.
	if _, err := os.ReadDir(`C:\Users\Public`); err != nil {
		return // not signed in at the computer itself
	}
	if err := CheckAncestors(`C:\Users\Public\Gitbox\workspaces`); err != nil {
		t.Errorf("below the public folder: %v", err)
	}
	d, err := os.MkdirTemp(`C:\Users\Public`, "gitbox-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(d)
	if err := CheckAncestors(filepath.Join(d, "workspaces")); err == nil {
		t.Error("below a folder every account can change: accepted")
	}
}

// Git's objects are read-only files, and a junction inside a project
// leads elsewhere: removal takes the first away and leaves the second's
// target alone.
func TestRemoveTree(t *testing.T) {
	dir, outside := filepath.Join(t.TempDir(), "ws"), t.TempDir()
	deep := filepath.Join(dir, "objects", "ab")
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(outside, "keep.txt")
	for _, p := range []string{filepath.Join(deep, "object"), keep} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o400); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { os.Chmod(keep, 0o600) })
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(dir, "out"), outside).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := removeTree(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Errorf("the workspace is still there: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("a file outside the workspace is gone: %v", err)
	}
}
