// Package sysfilter installs the seccomp filter every Gitbox session runs
// under, in both backends (D-035). It stacks on whatever filter bwrap or
// the container engine installed, so it can only remove abilities.
//
// The filter, in order:
//   - kills the process on a syscall made for another architecture (the
//     i386 entry point on x86-64, for instance), so the rules cannot be
//     bypassed through a second syscall table;
//   - fails x32 syscall numbers with ENOSYS for the same reason;
//   - fails clone3 with ENOSYS, because its flags sit in memory a filter
//     cannot read (libc and Go fall back to clone), and io_uring with
//     ENOSYS, which programs that use it treat as "not available";
//   - fails unshare and clone with EPERM when CLONE_NEWUSER is set: bwrap
//     blocks nested user namespaces itself, Podman's profile does not;
//   - fails the denylist with EPERM: kernel keyrings (shared with the
//     host session, not namespaced), BPF, perf events, userfaultfd,
//     module and kexec loading, mounting and namespace joining, file
//     handles, swap, reboot, accounting, quotas and port I/O;
//   - allows everything else.
package sysfilter

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

// ErrUnsupported is returned on architectures this package has no
// syscall table for; callers fail closed.
var ErrUnsupported = errors.New("sysfilter: unsupported architecture " + runtime.GOARCH)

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
	// enosys fail with ENOSYS, deny with EPERM.
	enosys, deny map[uint32]string
}

// Labels of the shared tails of the program.
const (
	toAllow = iota
	toEPERM
	toENOSYS
	toFlags
	toNext // fall through
)

type insn struct {
	code   uint16
	k      uint32
	jt, jf int // a label, or toNext
}

// program builds the filter for t.
func program(t table) []sockFilter {
	var body []insn
	jeq := func(nr uint32, to int) { body = append(body, insn{opJeqK, nr, to, toNext}) }
	body = append(body,
		insn{opLdAbsW, offNr, toNext, toNext},
		insn{opJgeK, x32Bit, toENOSYS, toNext},
	)
	jeq(t.clone3, toENOSYS)
	for _, nr := range sortedKeys(t.enosys) {
		jeq(nr, toENOSYS)
	}
	for _, nr := range sortedKeys(t.deny) {
		jeq(nr, toEPERM)
	}
	jeq(t.unshare, toFlags)
	jeq(t.clone, toFlags)
	body = append(body, insn{opRetK, retAllow, toNext, toNext})
	flags := len(body)
	body = append(body,
		insn{opLdAbsW, offArg0, toNext, toNext},
		insn{opJsetK, syscall.CLONE_NEWUSER, toEPERM, toAllow},
	)
	at := map[int]int{toFlags: flags, toEPERM: len(body), toENOSYS: len(body) + 1, toAllow: len(body) + 2}
	body = append(body,
		insn{opRetK, retErrno | uint32(syscall.EPERM), toNext, toNext},
		insn{opRetK, retErrno | uint32(syscall.ENOSYS), toNext, toNext},
		insn{opRetK, retAllow, toNext, toNext},
	)
	jump := func(i, label int) uint8 {
		if label == toNext {
			return 0
		}
		d := at[label] - i - 1
		if d < 0 || d > 255 {
			panic("sysfilter: jump out of range")
		}
		return uint8(d)
	}
	out := []sockFilter{
		{opLdAbsW, 0, 0, offArch},
		{opJeqK, 1, 0, t.audit},
		{opRetK, 0, 0, retKillProcess},
	}
	for i, in := range body {
		out = append(out, sockFilter{in.code, jump(i, in.jt), jump(i, in.jf), in.k})
	}
	return out
}

func sortedKeys(m map[uint32]string) []uint32 {
	out := make([]uint32, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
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
		return fmt.Errorf("sysfilter: no_new_privs: %w", e)
	}
	prog := program(t)
	fp := sockFprog{Len: uint16(len(prog)), Filter: &prog[0]}
	r, _, e := syscall.RawSyscall(uintptr(t.seccomp), seccompSetModeFilter, seccompFlagTsync, uintptr(unsafe.Pointer(&fp)))
	runtime.KeepAlive(prog)
	if e != 0 {
		return fmt.Errorf("sysfilter: seccomp: %w", e)
	}
	if r != 0 {
		return fmt.Errorf("sysfilter: thread %d could not take the filter", r)
	}
	return nil
}
