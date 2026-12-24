//go:build !windows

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
//     handles, swap, reboot, accounting, quotas, port I/O, the kernel
//     log, LDT changes, uselib and the NUMA memory-policy calls, and,
//     unless the session asked for debugging, ptrace and
//     process_vm_readv/writev (D-038);
//   - fails personality with EPERM except for the default persona or a
//     query, ioctl with TIOCSTI or TIOCLINUX (typing into or controlling
//     a terminal), and socket with EAFNOSUPPORT for address families
//     other than unix, IPv4, IPv6 and netlink (no vsock, for instance);
//   - allows everything else.
package sysfilter

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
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

// Options select the variant of the filter a session runs under.
type Options struct {
	// Debugging leaves ptrace and process_vm_readv/writev allowed so
	// debuggers work. Off unless the user asks for it for one session
	// (D-038 b).
	Debugging bool
}

// table holds the numbers the filter needs for one architecture.
type table struct {
	audit, clone, clone3, unshare, seccomp uint32
	// Calls the filter looks into: personality is allowed only for the
	// default persona or a query, ioctl not with TIOCSTI or TIOCLINUX,
	// socket only for the address families in allowedFamilies.
	personality, ioctl, socket uint32
	// enosys fail with ENOSYS, deny with EPERM, debug with EPERM unless
	// Options.Debugging.
	enosys, deny, debug map[uint32]string
}

const (
	afUnix, afInet, afInet6, afNetlink = 1, 2, 10, 16
	tiocsti, tioclinux                 = 0x5412, 0x541c
	personaDefault, personaQuery       = 0, 0xffffffff
	offArg1                            = 24 // low 32 bits, as offArg0
)

// Labels of the shared tails of the program.
const (
	toAllow = iota
	toEPERM
	toENOSYS
	toEAFNOSUPPORT
	toFlags
	toPersonality
	toIoctl
	toSocket
	toNext // fall through
)

type insn struct {
	code   uint16
	k      uint32
	jt, jf int // a label, or toNext
}

// program builds the filter for t.
func program(t table, o Options) []sockFilter {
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
	if !o.Debugging {
		for _, nr := range sortedKeys(t.debug) {
			jeq(nr, toEPERM)
		}
	}
	jeq(t.unshare, toFlags)
	jeq(t.clone, toFlags)
	jeq(t.personality, toPersonality)
	jeq(t.ioctl, toIoctl)
	jeq(t.socket, toSocket)
	body = append(body, insn{opRetK, retAllow, toNext, toNext})
	at := map[int]int{}
	mark := func(label int, tail ...insn) {
		at[label] = len(body)
		body = append(body, tail...)
	}
	mark(toFlags,
		insn{opLdAbsW, offArg0, toNext, toNext},
		insn{opJsetK, syscall.CLONE_NEWUSER, toEPERM, toAllow})
	mark(toPersonality,
		insn{opLdAbsW, offArg0, toNext, toNext},
		insn{opJeqK, personaDefault, toAllow, toNext},
		insn{opJeqK, personaQuery, toAllow, toEPERM})
	mark(toIoctl,
		insn{opLdAbsW, offArg1, toNext, toNext},
		insn{opJeqK, tiocsti, toEPERM, toNext},
		insn{opJeqK, tioclinux, toEPERM, toAllow})
	mark(toSocket,
		insn{opLdAbsW, offArg0, toNext, toNext},
		insn{opJeqK, afUnix, toAllow, toNext},
		insn{opJeqK, afInet, toAllow, toNext},
		insn{opJeqK, afInet6, toAllow, toNext},
		insn{opJeqK, afNetlink, toAllow, toEAFNOSUPPORT})
	mark(toEPERM, insn{opRetK, retErrno | uint32(syscall.EPERM), toNext, toNext})
	mark(toENOSYS, insn{opRetK, retErrno | uint32(syscall.ENOSYS), toNext, toNext})
	mark(toEAFNOSUPPORT, insn{opRetK, retErrno | uint32(syscall.EAFNOSUPPORT), toNext, toNext})
	mark(toAllow, insn{opRetK, retAllow, toNext, toNext})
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

// Hash identifies the filter Install(o) installs on this architecture:
// the SHA-256 of its instructions. Sessions record it (D-038 c).
func Hash(o Options) (string, error) {
	t, ok := current()
	if !ok {
		return "", ErrUnsupported
	}
	h := sha256.New()
	var b [8]byte
	for _, in := range program(t, o) {
		binary.LittleEndian.PutUint16(b[0:], in.Code)
		b[2], b[3] = in.Jt, in.Jf
		binary.LittleEndian.PutUint32(b[4:], in.K)
		h.Write(b[:])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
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
func Install(o Options) error {
	t, ok := current()
	if !ok {
		return ErrUnsupported
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if _, _, e := syscall.RawSyscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0); e != 0 {
		return fmt.Errorf("sysfilter: no_new_privs: %w", e)
	}
	prog := program(t, o)
	fp := sockFprog{Len: uint16(len(prog)), Filter: &prog[0]}
	r, _, e := syscall.RawSyscall(uintptr(t.seccomp), seccompSetModeFilter, seccompFlagTsync, uintptr(unsafe.Pointer(&fp)))
	runtime.KeepAlive(prog)
	if e != 0 {
		return fmt.Errorf("sysfilter: seccomp: %w", e)
	}
	if r != 0 {
		return fmt.Errorf("sysfilter: thread %d could not take the filter", r)
	}
	h, _ := Hash(o)
	installed.Store(&h)
	return nil
}

var installed atomic.Pointer[string]

// Installed is the Hash of the filter this process installed, or "".
func Installed() string {
	if h := installed.Load(); h != nil {
		return *h
	}
	return ""
}
