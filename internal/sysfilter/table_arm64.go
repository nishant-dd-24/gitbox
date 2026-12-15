package sysfilter

// Numbers from include/uapi/asm-generic/unistd.h. arm64 has no iopl or
// ioperm.
func current() (table, bool) {
	return table{
		audit: 0xc00000b7, clone: 220, clone3: 435, unshare: 97, seccomp: 277,
		enosys: map[uint32]string{425: "io_uring_setup", 426: "io_uring_enter", 427: "io_uring_register"},
		deny: map[uint32]string{
			39: "umount2", 40: "mount", 41: "pivot_root", 60: "quotactl", 89: "acct",
			104: "kexec_load", 105: "init_module", 106: "delete_module", 142: "reboot",
			217: "add_key", 218: "request_key", 219: "keyctl", 224: "swapon", 225: "swapoff",
			241: "perf_event_open", 264: "name_to_handle_at", 265: "open_by_handle_at",
			268: "setns", 273: "finit_module", 280: "bpf", 282: "userfaultfd",
			294: "kexec_file_load", 428: "open_tree", 429: "move_mount", 430: "fsopen",
			431: "fsconfig", 432: "fsmount", 433: "fspick", 442: "mount_setattr",
		},
	}, true
}
