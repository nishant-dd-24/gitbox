package recovery

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

func TestRestore(t *testing.T) {
	s := newStore(t)
	h, n := put(t, s, "#!/bin/sh\necho hi\n")
	h2, n2 := put(t, s, "notes")
	m := &Manifest{Repo: "octo/hello", Session: sess, Reason: ReasonSessionEnd, Consistency: Complete, Files: []Entry{
		{Path: "bin/run.sh", Type: "file", Mode: 0o755, Size: n, Blob: h},
		{Path: "docs/deep/notes.txt", Type: "file", Mode: 0o600, Size: n2, Blob: h2},
	}}
	windows := runtime.GOOS == "windows"
	if !windows { // there a snapshot holds no links, and files have no mode
		m.Files = append(m.Files, Entry{Path: "outside", Type: "symlink", Link: "/etc/passwd"})
	}
	if err := s.Commit(m); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "restored")
	if err := s.Restore(m, dest); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "docs/deep/notes.txt")); err != nil || string(b) != "notes" {
		t.Fatalf("%q %v", b, err)
	}
	if fi, err := os.Stat(filepath.Join(dest, "bin/run.sh")); err != nil || !windows && fi.Mode().Perm()&0o100 == 0 {
		t.Fatalf("mode not kept: %v %v", fi, err)
	}
	fsafetest.CheckPrivate(t, dest)
	if l, err := os.Readlink(filepath.Join(dest, "outside")); !windows && (err != nil || l != "/etc/passwd") {
		t.Fatalf("link %q %v", l, err)
	}
	// Never into an existing directory, empty or not.
	if err := s.Restore(m, dest); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("restored over an existing directory: %v", err)
	}
	empty := filepath.Join(t.TempDir(), "empty")
	os.Mkdir(empty, 0o700)
	if err := s.Restore(m, empty); err == nil {
		t.Fatal("restored into an existing empty directory")
	}
}

// A snapshot whose blob changed is refused before anything is written.
func TestRestoreRefusesCorrupt(t *testing.T) {
	s := newStore(t)
	m := snapshot(t, s, map[string]string{"a.txt": "original"})
	blob := m.Files[0].Blob
	p := filepath.Join(s.Dir(), "blobs", "sha256", blob[:2], blob)
	os.Chmod(p, 0o600)
	os.WriteFile(p, []byte("tampered"), 0o600)
	parent := t.TempDir()
	dest := filepath.Join(parent, "out")
	if err := s.Restore(m, dest); err == nil {
		t.Fatal("corrupt snapshot restored")
	}
	if ents, _ := os.ReadDir(parent); len(ents) != 0 {
		t.Fatalf("left behind: %v", ents)
	}
}

func TestFindAndStores(t *testing.T) {
	s := newStore(t)
	m := snapshot(t, s, map[string]string{"a": "1"})
	in, err := s.Find(m.ID)
	if err != nil || in == nil || in.Manifest.ID != m.ID {
		t.Fatalf("%+v %v", in, err)
	}
	if in, err := s.Find("20990101T000000Z-00000000"); err != nil || in != nil {
		t.Fatalf("%+v %v", in, err)
	}
	if _, err := s.Find("../x"); err == nil {
		t.Fatal("bad id accepted")
	}
	state := filepath.Dir(filepath.Dir(s.Dir()))
	os.Mkdir(filepath.Join(state, "recovery", "..bad"), 0o700)
	all, err := Stores(state)
	if err != nil || len(all) != 1 || all["hello"] == nil {
		t.Fatalf("%v %v", all, err)
	}
}
