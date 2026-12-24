//go:build !windows && !amd64 && !arm64

package sysfilter

func current() (table, bool) { return table{}, false }
