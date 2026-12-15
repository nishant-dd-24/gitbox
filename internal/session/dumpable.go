package session

import (
	"fmt"
	"syscall"
)

// setNonDumpable sets PR_SET_DUMPABLE to 0 for the supervisor: no core
// dumps, and other processes of the same user cannot ptrace it or read
// /proc/<pid>/mem (DESIGN §10, THREAT_MODEL S11). Children reset it on
// exec, so bwrap and the sandbox are unaffected.
func setNonDumpable() error {
	if _, _, e := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0); e != 0 {
		return fmt.Errorf("prctl(PR_SET_DUMPABLE, 0): %w", e)
	}
	r, _, e := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_GET_DUMPABLE, 0, 0)
	if e != 0 || r != 0 {
		return fmt.Errorf("the supervisor is still dumpable")
	}
	return nil
}
