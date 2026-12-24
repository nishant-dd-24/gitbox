package winsys

import (
	"slices"
	"syscall"
	"testing"
	"unsafe"
)

// The messages are sent as Windows sends them, to the window it would
// find; the real ones are tried by hand in the test VM.
func TestWatch(t *testing.T) {
	find, send := user32.NewProc("FindWindowW"), user32.NewProc("SendMessageW")
	class, _ := syscall.UTF16PtrFromString(EventWindow)
	for round := range 2 { // a second watch after the first
		var got []Event
		stop, err := Watch("test", func(e Event) { got = append(got, e) })
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Watch("test", func(Event) {}); err == nil {
			t.Error("two watches at a time")
		}
		var level, flags uint32
		kernel32.NewProc("GetProcessShutdownParameters").Call(uintptr(unsafe.Pointer(&level)), uintptr(unsafe.Pointer(&flags)))
		if level <= 0x280 {
			t.Errorf("Windows ends Visual Studio first: level %#x", level)
		}
		hwnd, _, _ := find.Call(uintptr(unsafe.Pointer(class)), 0)
		if hwnd == 0 {
			t.Fatal("no window")
		}
		for _, m := range [][2]uintptr{{wmSessionChange, wtsLock}, {wmSessionChange, wtsUnlock}, {wmSessionChange, 1}, {wmSessionChange, wtsConsoleGone}, {wmSessionChange, wtsRemoteGone}, {wmPowerBroadcast, pbtSuspend},
			{wmPowerBroadcast, pbtResumeAutomatic}, {wmEndSession, 0}, {wmEndSession, 1}, {wmClose, 0}} {
			send.Call(hwnd, m[0], m[1], 0)
		}
		if r, _, _ := send.Call(hwnd, wmQueryEndSession, 0, 0); r != 1 {
			t.Error("Gitbox holds up a shutdown")
		}
		stop()
		stop()
		if want := []Event{Locked, Unlocked, Locked, Locked, Sleeping, Awake, Ending, Ending}; !slices.Equal(got, want) {
			t.Errorf("round %d: %v, want %v", round, got, want)
		}
		if hwnd, _, _ := find.Call(uintptr(unsafe.Pointer(class)), 0); hwnd != 0 {
			t.Error("the window is still there")
		}
	}
}
