package sysfilter

import (
	"fmt"
	"syscall"
)

// Expected maps each probe of Probe to the answer the filter gives. A
// probe that gets any other answer is not filtered. Each probe passes
// arguments an unfiltered kernel rejects with a different error (or
// answers harmlessly), so the answers tell the two apart.
var Expected = map[string]string{
	"keyctl":          "EPERM",  // unfiltered: the session keyring's id
	"setns":           "EPERM",  // unfiltered: EBADF (fd -1)
	"perf_event_open": "EPERM",  // unfiltered: EFAULT (no attributes)
	"io_uring_setup":  "ENOSYS", // unfiltered: EFAULT (no parameters)
	"unshare-newuser": "EPERM",  // unfiltered: EINVAL (Go is multithreaded)
}

// Probe makes the calls named in Expected and reports each answer.
func Probe() map[string]string {
	t, ok := current()
	if !ok {
		return map[string]string{"arch": "unsupported"}
	}
	nr := func(name string) uintptr {
		for n, v := range t.deny {
			if v == name {
				return uintptr(n)
			}
		}
		for n, v := range t.enosys {
			if v == name {
				return uintptr(n)
			}
		}
		panic("sysfilter: no number for " + name)
	}
	out := map[string]string{}
	_, _, e := syscall.RawSyscall(nr("keyctl"), 0, ^uintptr(2), 0)
	out["keyctl"] = answer(e)
	_, _, e = syscall.RawSyscall(nr("setns"), ^uintptr(0), 0, 0)
	out["setns"] = answer(e)
	_, _, e = syscall.RawSyscall6(nr("perf_event_open"), 0, 0, ^uintptr(0), ^uintptr(0), 0, 0)
	out["perf_event_open"] = answer(e)
	_, _, e = syscall.RawSyscall(nr("io_uring_setup"), 1, 0, 0)
	out["io_uring_setup"] = answer(e)
	_, _, e = syscall.RawSyscall(uintptr(t.unshare), syscall.CLONE_NEWUSER, 0, 0)
	out["unshare-newuser"] = answer(e)
	return out
}

func answer(e syscall.Errno) string {
	switch e {
	case 0:
		return "allowed"
	case syscall.EPERM:
		return "EPERM"
	case syscall.ENOSYS:
		return "ENOSYS"
	}
	return fmt.Sprintf("errno %d (%v)", int(e), e)
}
