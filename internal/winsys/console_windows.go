package winsys

import "unsafe"

var procConsoleProcesses = kernel32.NewProc("GetConsoleProcessList")

// OwnConsole is whether this process has a console and no other process
// uses it: Windows opened it for this program, as from the Start menu.
func OwnConsole() bool {
	var ids [2]uint32
	n, _, _ := procConsoleProcesses.Call(uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids)))
	return n == 1
}
