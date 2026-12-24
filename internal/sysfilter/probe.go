//go:build !windows

package sysfilter

import (
	"fmt"
	"syscall"
)

// Every call the filter refuses is probed in each session (D-038 d). The
// arguments are chosen so that, should the filter be missing, the call
// still does nothing: null pointers, invalid descriptors, pid 0, read-only
// actions. The few that could create something (a socket, a userfaultfd)
// are closed, and a persona that was changed is put back.

// Distinct lists the probes whose unfiltered answer differs from the
// filter's, so a match can only be the filter's doing. The others are
// privileged calls an unprivileged process is refused anyway; they are
// probed to show each answer, and the filter's identity is checked by
// its hash.
var Distinct = []string{"keyctl", "setns", "perf_event_open", "io_uring_setup", "unshare-newuser", "ptrace", "ioctl-tiocsti", "personality"}

// Expected is ExpectedFor(Options{}).
var Expected = ExpectedFor(Options{})

// ExpectedFor maps each probe of Probe to the answer the filter installed
// with o gives. With o.Debugging the debugging calls are not listed:
// they are the kernel's (or the engine's) to answer.
func ExpectedFor(o Options) map[string]string {
	t, ok := current()
	if !ok {
		return map[string]string{"arch": "supported"}
	}
	out := map[string]string{
		"clone3": "ENOSYS", "unshare-newuser": "EPERM",
		"personality": "EPERM", "ioctl-tiocsti": "EPERM", "socket-vsock": "EAFNOSUPPORT",
	}
	for _, n := range t.enosys {
		out[n] = "ENOSYS"
	}
	for _, n := range t.deny {
		out[n] = "EPERM"
	}
	if !o.Debugging {
		for _, n := range t.debug {
			out[n] = "EPERM"
		}
	}
	return out
}

const (
	ptraceAttach = 16
	perBSD       = 6
	afVsock      = 40
)

// args are the probe arguments that are not all zero.
var args = map[string][6]uintptr{
	"keyctl":            {0, ^uintptr(2)},                 // get the session keyring's id
	"setns":             {^uintptr(0)},                    // fd -1
	"perf_event_open":   {0, 0, ^uintptr(0), ^uintptr(0)}, // no attributes
	"io_uring_setup":    {1},                              // no parameters
	"io_uring_enter":    {^uintptr(0)},                    // fd -1
	"io_uring_register": {^uintptr(0)},                    // fd -1
	"ptrace":            {ptraceAttach},                   // pid 0: no such process
	"fsconfig":          {^uintptr(0)},                    // fd -1
	"fsmount":           {^uintptr(0)},                    // fd -1
	"move_mount":        {^uintptr(0), 0, ^uintptr(0)},    // fds -1
	"open_tree":         {^uintptr(0)},                    // fd -1
	"fspick":            {^uintptr(0)},                    // fd -1
	"mount_setattr":     {^uintptr(0)},                    // fd -1
	"name_to_handle_at": {^uintptr(0)},                    // fd -1
	"open_by_handle_at": {^uintptr(0)},                    // fd -1
	"kexec_file_load":   {^uintptr(0), ^uintptr(0)},       // fds -1
	"finit_module":      {^uintptr(0)},                    // fd -1
	"process_vm_readv":  {0},                              // pid 0, nothing to copy
	"process_vm_writev": {0},                              // pid 0, nothing to copy
	"syslog":            {0},                              // SYSLOG_ACTION_CLOSE: a no-op
	"modify_ldt":        {0},                              // read, zero bytes
	"iopl":              {0},                              // level 0: lowers nothing
	"ioperm":            {0, 0, 0},                        // turn nothing off
	"userfaultfd":       {0},                              // closed if created
	"mbind":             {0},                              // zero length
	"migrate_pages":     {^uintptr(0)},                    // pid -1
	"move_pages":        {^uintptr(0)},                    // pid -1
	"set_mempolicy":     {^uintptr(0)},                    // invalid mode
	"get_mempolicy":     {0, 0, 0, 0, ^uintptr(0) >> 1},   // invalid flags
	"reboot":            {0},                              // no magic
	"uselib":            {0},                              // no library
	"acct":              {0},                              // would turn accounting off; needs privilege
	"bpf":               {^uintptr(0) >> 1},               // invalid command
	"quotactl":          {0},                              // no command, no device
	"add_key":           {0},                              // no type
	"request_key":       {0},                              // no type
	"init_module":       {0},                              // no image
	"delete_module":     {0},                              // no name
	"kexec_load":        {0},                              // no segments
	"mount":             {0},                              // no source or target
	"umount2":           {0},                              // no target
	"pivot_root":        {0},                              // no paths
	"swapon":            {0},                              // no path
	"swapoff":           {0},                              // no path
	"fsopen":            {0},                              // no name
	"clone3":            {0},                              // no arguments
}

// Probe makes every call the filter refuses and reports each answer.
func Probe() map[string]string {
	t, ok := current()
	if !ok {
		return map[string]string{"arch": "unsupported"}
	}
	out := map[string]string{}
	call := func(name string, nr uint32) syscall.Errno {
		a := args[name]
		r, _, e := syscall.RawSyscall6(uintptr(nr), a[0], a[1], a[2], a[3], a[4], a[5])
		if e == 0 && (name == "userfaultfd") {
			syscall.Close(int(r))
		}
		return e
	}
	for _, m := range []map[uint32]string{t.enosys, t.deny, t.debug} {
		for nr, name := range m {
			out[name] = answer(call(name, nr))
		}
	}
	out["clone3"] = answer(call("clone3", t.clone3))
	_, _, e := syscall.RawSyscall(uintptr(t.unshare), syscall.CLONE_NEWUSER, 0, 0)
	out["unshare-newuser"] = answer(e)
	_, _, e = syscall.RawSyscall(uintptr(t.ioctl), ^uintptr(0), tiocsti, 0)
	out["ioctl-tiocsti"] = answer(e)
	old, _, e := syscall.RawSyscall(uintptr(t.personality), perBSD, 0, 0)
	if e == 0 {
		syscall.RawSyscall(uintptr(t.personality), old, 0, 0)
	}
	out["personality"] = answer(e)
	fd, _, e := syscall.RawSyscall(uintptr(t.socket), afVsock, syscall.SOCK_STREAM, 0)
	if e == 0 {
		syscall.Close(int(fd))
	}
	out["socket-vsock"] = answer(e)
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
	case syscall.EAFNOSUPPORT:
		return "EAFNOSUPPORT"
	}
	return fmt.Sprintf("errno %d (%v)", int(e), e)
}
