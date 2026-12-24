//go:build !windows

// Package fdguard keeps descriptors that Gitbox inherited from its parent
// out of the sandbox. Go opens its own files close-on-exec, but anything a
// shell, terminal emulator or CI runner left open without that flag would
// otherwise pass through bwrap into the sandbox (an open host directory
// is an escape). The verification refuses such a sandbox; this makes sure
// it is never created.
package fdguard

import (
	"os"
	"strconv"
	"syscall"
)

// CloseOnExecAbove marks every open descriptor above max close-on-exec.
// Descriptors meant for a child are passed explicitly (exec.Cmd
// ExtraFiles), which clears the flag on the child's copy only.
func CloseOnExecAbove(max int) error {
	d, err := os.Open("/proc/self/fd")
	if err != nil {
		return err
	}
	names, err := d.Readdirnames(-1)
	d.Close()
	if err != nil {
		return err
	}
	for _, n := range names {
		fd, err := strconv.Atoi(n)
		if err != nil || fd <= max {
			continue
		}
		syscall.CloseOnExec(fd)
	}
	return nil
}
