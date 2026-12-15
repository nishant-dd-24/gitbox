package nouserns

func current() (table, bool) {
	return table{audit: 0xc00000b7, clone: 220, clone3: 435, unshare: 97, seccomp: 277}, true
}
