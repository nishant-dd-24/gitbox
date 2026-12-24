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

var (
	procConsoleWindow = kernel32.NewProc("GetConsoleWindow")
	procShowWindow    = user32.NewProc("ShowWindow")
	procToFront       = user32.NewProc("SetForegroundWindow")
)

// ShowConsole brings the console to the front, if it is Gitbox's own.
func ShowConsole() {
	if !OwnConsole() {
		return
	}
	if w, _, _ := procConsoleWindow.Call(); w != 0 {
		const restore = 9
		procShowWindow.Call(w, restore)
		procToFront.Call(w)
	}
}
