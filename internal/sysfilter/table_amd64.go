//go:build !windows

package sysfilter

// Numbers from arch/x86/entry/syscalls/syscall_64.tbl.
func current() (table, bool) {
	return table{
		audit: 0xc000003e, clone: 56, clone3: 435, unshare: 272, seccomp: 317,
		personality: 135, ioctl: 16, socket: 41,
		enosys: map[uint32]string{425: "io_uring_setup", 426: "io_uring_enter", 427: "io_uring_register"},
		deny: map[uint32]string{
			103: "syslog", 134: "uselib", 154: "modify_ldt", 155: "pivot_root", 163: "acct", 165: "mount", 166: "umount2",
			167: "swapon", 168: "swapoff", 169: "reboot", 172: "iopl", 173: "ioperm",
			175: "init_module", 176: "delete_module", 179: "quotactl",
			246: "kexec_load", 248: "add_key", 249: "request_key", 250: "keyctl",
			298: "perf_event_open", 303: "name_to_handle_at", 304: "open_by_handle_at",
			308: "setns", 313: "finit_module", 320: "kexec_file_load", 321: "bpf",
			323: "userfaultfd", 428: "open_tree", 429: "move_mount", 430: "fsopen",
			431: "fsconfig", 432: "fsmount", 433: "fspick", 442: "mount_setattr",
			237: "mbind", 238: "set_mempolicy", 239: "get_mempolicy", 256: "migrate_pages", 279: "move_pages",
		},
		debug: map[uint32]string{101: "ptrace", 310: "process_vm_readv", 311: "process_vm_writev"},
	}, true
}
