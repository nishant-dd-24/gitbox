// Package nouserns stops a process and everything it starts from creating
// user namespaces, with a seccomp filter that stacks on whatever filter
// the container engine installed. bwrap does this with --disable-userns;
// container engines leave it to their seccomp profile, and Podman's
// default profile allows it (D-034 l).
//
// The filter:
//   - kills the process on any syscall made for another architecture (the
//     i386 entry point on x86-64, for instance), so the rules cannot be
//     bypassed through a second syscall table;
//   - fails x32 syscall numbers with ENOSYS for the same reason;
//   - fails clone3 with ENOSYS, because its flags sit in memory a filter
//     cannot read; libc and Go fall back to clone;
//   - fails unshare and clone with EPERM when CLONE_NEWUSER is set;
//   - allows everything else.
package nouserns

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

// ErrUnsupported is returned on architectures this package has no
// syscall table for; callers fail closed.
var ErrUnsupported = errors.New("nouserns: unsupported architecture " + runtime.GOARCH)

const (
	opLdAbsW = 0x20 // BPF_LD | BPF_W | BPF_ABS
	opJeqK   = 0x15 // BPF_JMP | BPF_JEQ | BPF_K
	opJgeK   = 0x35 // BPF_JMP | BPF_JGE | BPF_K
	opJsetK  = 0x45 // BPF_JMP | BPF_JSET | BPF_K
	opRetK   = 0x06 // BPF_RET | BPF_K

	retKillProcess = 0x80000000
	retErrno       = 0x00050000
	retAllow       = 0x7fff0000

	offNr   = 0
	offArch = 4
	offArg0 = 16 // low 32 bits on little-endian; both supported targets are

	x32Bit = 0x40000000

	seccompSetModeFilter = 1
	seccompFlagTsync     = 1
	prSetNoNewPrivs      = 38
)

type sockFilter struct {
	Code uint16
	Jt   uint8
	Jf   uint8
	K    uint32
}

type sockFprog struct {
	Len    uint16
	_      [6]byte
	Filter *sockFilter
}

// table holds the numbers the filter needs for one architecture.
type table struct {
	audit, clone, clone3, unshare, seccomp uint32
}

// program builds the filter for t.
func program(t table) []sockFilter {
	return []sockFilter{
		{opLdAbsW, 0, 0, offArch},
		{opJeqK, 1, 0, t.audit},
		{opRetK, 0, 0, retKillProcess},
		{opLdAbsW, 0, 0, offNr},
		{opJgeK, 0, 1, x32Bit},
		{opRetK, 0, 0, retErrno | uint32(syscall.ENOSYS)},
		{opJeqK, 0, 1, t.clone3},
		{opRetK, 0, 0, retErrno | uint32(syscall.ENOSYS)},
		{opJeqK, 1, 0, t.unshare},
		{opJeqK, 0, 3, t.clone},
		{opLdAbsW, 0, 0, offArg0},
		{opJsetK, 0, 1, syscall.CLONE_NEWUSER},
		{opRetK, 0, 0, retErrno | uint32(syscall.EPERM)},
		{opRetK, 0, 0, retAllow},
	}
}

// Install applies the filter to every thread of the process; it is
// inherited by every child and cannot be removed. It sets no_new_privs
// first, which an unprivileged process needs to install a filter.
func Install() error {
	t, ok := current()
	if !ok {
		return ErrUnsupported
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if _, _, e := syscall.RawSyscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0); e != 0 {
		return fmt.Errorf("nouserns: no_new_privs: %w", e)
	}
	prog := program(t)
	fp := sockFprog{Len: uint16(len(prog)), Filter: &prog[0]}
	r, _, e := syscall.RawSyscall(uintptr(t.seccomp), seccompSetModeFilter, seccompFlagTsync, uintptr(unsafe.Pointer(&fp)))
	runtime.KeepAlive(prog)
	if e != 0 {
		return fmt.Errorf("nouserns: seccomp: %w", e)
	}
	if r != 0 {
		return fmt.Errorf("nouserns: thread %d could not take the filter", r)
	}
	return nil
}
