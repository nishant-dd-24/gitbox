//go:build !windows

package logx

import (
	"path/filepath"
	"syscall"
	"testing"
)

func TestOpenFileRefusesFIFO(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip(err)
	}
	if _, err := OpenFile(fifo); err == nil {
		t.Error("fifo accepted")
	}
}

// A link to a file of the user's own is refused all the same.
func TestOpenFileRefusesLinkToOwnLog(t *testing.T) {
	dir := t.TempDir()
	p, link := filepath.Join(dir, "log"), filepath.Join(dir, "link")
	f, err := OpenFile(p)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := syscall.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenFile(link); err == nil {
		t.Error("symlink accepted")
	}
}
