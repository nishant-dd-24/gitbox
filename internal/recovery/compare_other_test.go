//go:build !windows

package recovery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCompareWorkspace(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "state"), "w")
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	write := func(p, s string, mode os.FileMode) {
		os.MkdirAll(filepath.Dir(filepath.Join(ws, p)), 0o700)
		if err := os.WriteFile(filepath.Join(ws, p), []byte(s), mode); err != nil {
			t.Fatal(err)
		}
		os.Chmod(filepath.Join(ws, p), mode)
	}
	write("same.txt", "same\n", 0o644)
	write("edit.txt", "old\n", 0o644)
	write("gone.txt", "x\n", 0o644)
	write("run.sh", "echo\n", 0o644)
	write("dir/inner.txt", "in\n", 0o644)
	write("kind", "file\n", 0o644)
	os.Symlink("same.txt", filepath.Join(ws, "link"))
	list := []string{"same.txt", "edit.txt", "gone.txt", "run.sh", "dir/inner.txt", "kind", "link"}
	m, err := Capture(st, ws, list, CaptureOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != len(list) {
		t.Fatalf("captured %d", len(m.Files))
	}

	write("edit.txt", "new\n", 0o644)
	os.Remove(filepath.Join(ws, "gone.txt"))
	os.Chmod(filepath.Join(ws, "run.sh"), 0o755)
	os.Remove(filepath.Join(ws, "kind"))
	os.Symlink("same.txt", filepath.Join(ws, "kind"))
	os.Remove(filepath.Join(ws, "link"))
	os.Symlink("edit.txt", filepath.Join(ws, "link"))
	// A directory replaced by a link to the outside is never followed.
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "inner.txt"), []byte("in\n"), 0o644)
	os.RemoveAll(filepath.Join(ws, "dir"))
	os.Symlink(outside, filepath.Join(ws, "dir"))
	write("new.txt", "not listed\n", 0o644)

	cs, err := CompareWorkspace(m, ws)
	if err != nil {
		t.Fatal(err)
	}
	got := kinds(cs)
	want := map[string]string{"same.txt": Same, "edit.txt": Changed, "gone.txt": Missing, "run.sh": ModeOnly,
		"dir/inner.txt": Unknown, "kind": TypeDiff, "link": Changed}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for p, k := range want {
		if got[p] != k {
			t.Errorf("%s: %s, want %s", p, got[p], k)
		}
	}
	for _, c := range cs {
		if c.Path == "run.sh" && c.Detail != "0644 -> 0755" {
			t.Errorf("mode detail %q", c.Detail)
		}
		if c.Path == "dir/inner.txt" && c.Detail != "inside a symbolic link or a file" {
			t.Errorf("link detail %q", c.Detail)
		}
	}

	b, ok, err := ReadWorkspaceFile(ws, "edit.txt", 100)
	if err != nil || !ok || string(b) != "new\n" {
		t.Fatalf("read: %q %v %v", b, ok, err)
	}
	if _, ok, err := ReadWorkspaceFile(ws, "edit.txt", 2); err != nil || ok {
		t.Fatalf("limit: %v %v", ok, err)
	}
	for _, p := range []string{"dir/inner.txt", "link", "../x", "nope"} {
		if _, _, err := ReadWorkspaceFile(ws, p, 100); err == nil {
			t.Errorf("%s read", p)
		}
	}
	var edit *Entry
	for i := range m.Files {
		if m.Files[i].Path == "edit.txt" {
			edit = &m.Files[i]
		}
	}
	if b, ok, err := st.ReadBlob(edit, 100); err != nil || !ok || string(b) != "old\n" {
		t.Fatalf("blob: %q %v %v", b, ok, err)
	}
}
