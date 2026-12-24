package winsys

import (
	"fmt"
	"time"
	"unsafe"
)

var (
	procLastInput = user32.NewProc("GetLastInputInfo")
	procTicks     = kernel32.NewProc("GetTickCount")
	procTicks64   = kernel32.NewProc("GetTickCount64")
)

// SinceInput is how long nobody has touched the keyboard, the mouse or
// the screen of this Windows session, in whatever program.
func SinceInput() (time.Duration, error) {
	var last struct{ size, at uint32 }
	last.size = uint32(unsafe.Sizeof(last))
	if r, _, err := procLastInput.Call(uintptr(unsafe.Pointer(&last))); r == 0 {
		return 0, fmt.Errorf("GetLastInputInfo: %w", err)
	}
	now, _, _ := procTicks.Call()
	// Both start over after 49 days; the difference does not mind.
	return time.Duration(uint32(now)-last.at) * time.Millisecond, nil
}

// Uptime is how long ago Windows was started, sleep included. Setting the
// clock does not change it.
func Uptime() time.Duration {
	ms, _, _ := procTicks64.Call()
	return time.Duration(ms) * time.Millisecond
}
