package runtimedir

import (
	"os"
	"path/filepath"
	"testing"
)

// shmDir returns a private test directory on /dev/shm, or skips.
func shmDir(t *testing.T) string {
	t.Helper()
	if mem, err := IsMemoryBacked("/dev/shm"); err != nil || !mem {
		t.Skip("UNVERIFIED: /dev/shm is not tmpfs on this host")
	}
	d, err := os.MkdirTemp("/dev/shm", "gitbox-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func TestBaseUsesPrivateXDGRuntimeDir(t *testing.T) {
	x := shmDir(t)
	t.Setenv("XDG_RUNTIME_DIR", x)
	b, cands, err := Base()
	if err != nil {
		t.Fatalf("Base: %v (%v)", err, cands)
	}
	if b != filepath.Join(x, "gitbox") {
		t.Fatalf("Base = %s", b)
	}
}

func TestBaseRejectsSharedXDGRuntimeDir(t *testing.T) {
	x := shmDir(t)
	if err := os.Chmod(x, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", x)
	b, cands, err := Base()
	if err == nil && b == filepath.Join(x, "gitbox") {
		t.Fatal("world-readable XDG_RUNTIME_DIR accepted")
	}
	if len(cands) == 0 || cands[0].Reason == "" {
		t.Fatalf("rejection not explained: %+v", cands)
	}
}

func TestBaseRejectsDiskXDGRuntimeDir(t *testing.T) {
	d := t.TempDir() // usually on disk
	if mem, _ := IsMemoryBacked(d); mem {
		t.Skip("temp dir is memory-backed on this host")
	}
	os.Chmod(d, 0o700)
	t.Setenv("XDG_RUNTIME_DIR", d)
	b, _, _ := Base()
	if b == filepath.Join(d, "gitbox") {
		t.Fatal("disk-backed runtime dir accepted")
	}
}

func TestCreateRemoveList(t *testing.T) {
	base := shmDir(t)
	os.Chmod(base, 0o700)
	if _, err := Create(base, "../evil"); err == nil {
		t.Fatal("invalid id accepted")
	}
	id := "0123456789abcdef"
	d, err := Create(base, id)
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(d.Path); fi.Mode().Perm() != 0o700 {
		t.Fatalf("mode %o", fi.Mode().Perm())
	}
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
	base := shmDir(t)
	link := filepath.Join(base, "link")
	if err := os.Symlink(base, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(link, "0123456789abcdef"); err == nil {
		t.Fatal("symlinked base accepted")
	}
}
