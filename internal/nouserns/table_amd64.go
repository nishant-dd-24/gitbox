package nouserns

func current() (table, bool) {
	return table{audit: 0xc000003e, clone: 56, clone3: 435, unshare: 272, seccomp: 317}, true
}
