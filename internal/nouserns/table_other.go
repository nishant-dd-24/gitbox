//go:build !amd64 && !arm64

package nouserns

func current() (table, bool) { return table{}, false }
