//go:build !windows

package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

// PLAN 7.4: code in the sandbox can leave directories that the owner
// cannot read, write or enter. --destroy still removes the workspace,
// and a symbolic link out of it does not let the clean-up change
// anything outside.
func TestDestroyHostileTree(t *testing.T) {
	m := newMgr(t)
	id, _ := ParseID("x/hostile")
	ws, err := m.Open(id)
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Chmod(outside, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(outside, 0o700) })
	for _, d := range []string{"a/b/c", "d"} {
		if err := os.MkdirAll(filepath.Join(ws.Path, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(ws.Path, "a/b/c/f"), []byte("x"), 0o000)
	os.Symlink(outside, filepath.Join(ws.Path, "a/out"))
	os.Symlink(outside, filepath.Join(ws.Path, "d/out"))
	for _, d := range []string{"a/b/c", "a/b", "d", "a"} {
		if err := os.Chmod(filepath.Join(ws.Path, d), 0o000); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Destroy(id, func(string) (string, error) { return "hostile", nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(ws.Path); !os.IsNotExist(err) {
		t.Fatalf("workspace survived destroy: %v", err)
	}
	fi, err := os.Stat(outside)
	if err != nil || fi.Mode().Perm() != 0o500 {
		t.Fatalf("directory outside the workspace changed: %v %v", fi.Mode(), err)
	}
}
