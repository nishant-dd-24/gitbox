//go:build !windows

package session

import (
	"fmt"
	"syscall"
)

// setNonDumpable sets PR_SET_DUMPABLE to 0 for the supervisor: no core
// dumps, and other processes of the same user cannot ptrace it or read
// /proc/<pid>/mem (DESIGN §10, THREAT_MODEL S11). Children reset it on
// exec, so bwrap and the sandbox are unaffected by the flag; __init sets
// the sandbox's own core limit.
func setNonDumpable() error {
	if _, _, e := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0); e != 0 {
		return fmt.Errorf("prctl(PR_SET_DUMPABLE, 0): %w", e)
	}
	r, _, e := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_GET_DUMPABLE, 0, 0)
	if e != 0 || r != 0 {
		return fmt.Errorf("the supervisor is still dumpable")
	}
	// A core size limit of 0 as well, soft and hard, so no core dump is
	// written even where a core handler ignores the dumpable flag.
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		return fmt.Errorf("RLIMIT_CORE: %w", err)
	}
	return nil
}
