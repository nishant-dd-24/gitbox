//go:build !windows

package fsafe

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// openFolder is a folder that every account may use.
func openFolder(t *testing.T) string {
	d := t.TempDir()
	if err := os.Chmod(d, 0o777); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestOthers(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	write(t, p, "")
	for mode, want := range map[os.FileMode]Access{0o600: 0, 0o700: 0, 0o640: Read, 0o604: Read, 0o611: Read, 0o620: Write, 0o602: Write, 0o666: Read | Write} {
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		i, err := Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if i.Others != want || !i.Mine || i.Owner != Me() {
			t.Errorf("mode %o: others %b, want %b; mine %v, owner %s", mode, i.Others, want, i.Mine, i.Owner)
		}
	}
	if i, err := Stat("/"); err != nil || i.Mine != (os.Getuid() == 0) {
		t.Errorf("/: %+v, %v", i, err)
	}
}

func TestFIFODoesNotHang(t *testing.T) {
	p := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skip(err)
	}
	if f, err := OpenFile(p, os.O_WRONLY|NonBlock, 0); err == nil {
		f.Close()
		t.Error("a FIFO without a reader was opened for writing")
	}
}
