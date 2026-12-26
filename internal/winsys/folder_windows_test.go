package winsys

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestIsLink(t *testing.T) {
	dir := t.TempDir()
	folder, file, link := filepath.Join(dir, "छात्र वेब"), filepath.Join(dir, "Default.aspx"), filepath.Join(dir, "packages")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(filepath.Join(SystemDirectory(), "cmd.exe"), "/c", "mklink", "/J", link, folder).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
	for path, want := range map[string]bool{folder: false, file: false, link: true, filepath.VolumeName(dir) + `\`: false} {
		if got, err := IsLink(path); err != nil || got != want {
			t.Errorf("IsLink(%q) = %v, %v; want %v", path, got, err, want)
		}
	}
	if _, err := IsLink(filepath.Join(dir, "none")); !os.IsNotExist(err) {
		t.Errorf("a path that is not there: %v", err)
	}
}

func TestFreeSpace(t *testing.T) {
	dir := t.TempDir()
	if n, err := FreeSpace(dir); err != nil || n <= 0 {
		t.Errorf("FreeSpace = %d, %v", n, err)
	}
	if n, err := FreeSpace(filepath.Join(dir, "none")); err == nil {
		t.Errorf("a folder that is not there has %d bytes", n)
	}
}

func TestKnownFolder(t *testing.T) {
	seen := map[string]bool{}
	for _, id := range []syscall.GUID{FolderDesktop, FolderDocuments, FolderDownloads} {
		dir, err := KnownFolder(id)
		if err != nil || !filepath.IsAbs(dir) || seen[dir] {
			t.Errorf("KnownFolder(%x) = %q, %v", id.Data1, dir, err)
		}
		seen[dir] = true
	}
	if dir, err := KnownFolder(syscall.GUID{}); err == nil {
		t.Errorf("no folder is at %q", dir)
	}
}
