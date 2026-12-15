package sysfilter

import (
	"syscall"
	"testing"
)

// The hand-written numbers agree with the syscall package where it has them.
func TestTableAgreesWithSyscall(t *testing.T) {
	tb, _ := current()
	known := map[string]uint32{
		"umount2": syscall.SYS_UMOUNT2, "mount": syscall.SYS_MOUNT, "pivot_root": syscall.SYS_PIVOT_ROOT,
		"quotactl": syscall.SYS_QUOTACTL, "acct": syscall.SYS_ACCT, "kexec_load": syscall.SYS_KEXEC_LOAD,
		"init_module": syscall.SYS_INIT_MODULE, "delete_module": syscall.SYS_DELETE_MODULE,
		"reboot": syscall.SYS_REBOOT, "add_key": syscall.SYS_ADD_KEY, "request_key": syscall.SYS_REQUEST_KEY,
		"keyctl": syscall.SYS_KEYCTL, "swapon": syscall.SYS_SWAPON, "swapoff": syscall.SYS_SWAPOFF,
		"perf_event_open": syscall.SYS_PERF_EVENT_OPEN, "name_to_handle_at": syscall.SYS_NAME_TO_HANDLE_AT,
		"open_by_handle_at": syscall.SYS_OPEN_BY_HANDLE_AT, "setns": syscall.SYS_SETNS,
		"finit_module": syscall.SYS_FINIT_MODULE, "bpf": syscall.SYS_BPF,
	}
	checkTable(t, tb, known)
	if tb.clone != syscall.SYS_CLONE || tb.unshare != syscall.SYS_UNSHARE || tb.seccomp != syscall.SYS_SECCOMP {
		t.Error("clone, unshare or seccomp number wrong")
	}
}
