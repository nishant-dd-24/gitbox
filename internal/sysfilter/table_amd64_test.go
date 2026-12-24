//go:build !windows

package sysfilter

import (
	"syscall"
	"testing"
)

// The hand-written numbers agree with the syscall package where it has them.
func TestTableAgreesWithSyscall(t *testing.T) {
	tb, _ := current()
	known := map[string]uint32{
		"pivot_root": syscall.SYS_PIVOT_ROOT, "acct": syscall.SYS_ACCT, "mount": syscall.SYS_MOUNT,
		"umount2": syscall.SYS_UMOUNT2, "swapon": syscall.SYS_SWAPON, "swapoff": syscall.SYS_SWAPOFF,
		"reboot": syscall.SYS_REBOOT, "iopl": syscall.SYS_IOPL, "ioperm": syscall.SYS_IOPERM,
		"init_module": syscall.SYS_INIT_MODULE, "delete_module": syscall.SYS_DELETE_MODULE,
		"quotactl": syscall.SYS_QUOTACTL, "kexec_load": syscall.SYS_KEXEC_LOAD,
		"add_key": syscall.SYS_ADD_KEY, "request_key": syscall.SYS_REQUEST_KEY, "keyctl": syscall.SYS_KEYCTL,
		"perf_event_open": syscall.SYS_PERF_EVENT_OPEN,
		"syslog":          syscall.SYS_SYSLOG, "uselib": syscall.SYS_USELIB, "modify_ldt": syscall.SYS_MODIFY_LDT,
		"mbind": syscall.SYS_MBIND, "set_mempolicy": syscall.SYS_SET_MEMPOLICY, "get_mempolicy": syscall.SYS_GET_MEMPOLICY,
		"migrate_pages": syscall.SYS_MIGRATE_PAGES, "move_pages": syscall.SYS_MOVE_PAGES, "ptrace": syscall.SYS_PTRACE,
	}
	checkTable(t, tb, known)
	if tb.personality != syscall.SYS_PERSONALITY || tb.ioctl != syscall.SYS_IOCTL || tb.socket != syscall.SYS_SOCKET {
		t.Error("personality, ioctl or socket number wrong")
	}
	if tb.clone != syscall.SYS_CLONE || tb.unshare != syscall.SYS_UNSHARE {
		t.Error("clone or unshare number wrong")
	}
}
