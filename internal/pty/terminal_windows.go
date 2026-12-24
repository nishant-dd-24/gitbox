// Package pty tells whether a file is a terminal. Windows needs no more
// of it: Gitbox runs no sandboxed terminal there.
package pty

import "syscall"

// IsTerminal reports whether fd is a console.
func IsTerminal(fd uintptr) bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(fd), &mode) == nil
}
