package winsys

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

// A console is Gitbox's own only when nobody else is in it.
func TestOwnConsole(t *testing.T) {
	const how = "GITBOX_TEST_CONSOLE"
	if os.Getenv(how) != "" {
		if OwnConsole() {
			os.Exit(3)
		}
		os.Exit(4)
	}
	const newConsole, noConsole = 0x10, 0x8 // CREATE_NEW_CONSOLE, DETACHED_PROCESS
	for flags, want := range map[uint32]int{newConsole: 3, noConsole: 4} {
		c := exec.Command(os.Args[0], "-test.run=^TestOwnConsole$")
		c.Env = append(os.Environ(), how+"=1")
		c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: flags}
		err := c.Run()
		var e *exec.ExitError
		if !errors.As(err, &e) || e.ExitCode() != want {
			t.Errorf("flags %#x: %v, want exit %d", flags, err, want)
		}
	}
}
