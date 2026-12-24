//go:build !windows

package fdguard

import (
	"os"
	"syscall"
	"testing"
)

func flags(t *testing.T, fd uintptr) uintptr {
	t.Helper()
	r, _, e := syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_GETFD, 0)
	if e != 0 {
		t.Fatal(e)
	}
	return r
}

func TestCloseOnExecAbove(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Simulate a descriptor inherited without close-on-exec.
	if _, _, e := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_SETFD, 0); e != 0 {
		t.Fatal(e)
	}
	if flags(t, f.Fd())&syscall.FD_CLOEXEC != 0 {
		t.Fatal("setup failed")
	}
	if err := CloseOnExecAbove(2); err != nil {
		t.Fatal(err)
	}
	if flags(t, f.Fd())&syscall.FD_CLOEXEC == 0 {
		t.Fatal("descriptor still inheritable")
	}
	if flags(t, 0)&syscall.FD_CLOEXEC != 0 {
		t.Fatal("stdin marked close-on-exec")
	}
}
