package winsys

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// Event is something that happens to the user's Windows session.
type Event int

const (
	// Ending: Windows signs the user out, shuts down or restarts, or
	// another program, such as taskkill, asks this one to close. When the
	// call returns, Windows may end the process at any moment; it does so
	// anyway after some seconds.
	Ending Event = iota + 1
	Locked       // or shown to nobody any more: another user's session is
	Unlocked
	Sleeping // about to; Windows waits about two seconds
	Awake
)

func (e Event) String() string {
	return [...]string{"none", "ending", "locked", "unlocked", "sleeping", "awake"}[e]
}

var (
	user32 = syscall.NewLazyDLL("user32.dll")
	// Not one of the DLLs that always come from Windows' own folder, so
	// it is named with its whole path.
	wtsapi32 = syscall.NewLazyDLL(SystemDirectory() + `\wtsapi32.dll`)

	procRegisterClass       = user32.NewProc("RegisterClassExW")
	procCreateWindow        = user32.NewProc("CreateWindowExW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procDefWindowProc       = user32.NewProc("DefWindowProcW")
	procGetMessage          = user32.NewProc("GetMessageW")
	procDispatchMessage     = user32.NewProc("DispatchMessageW")
	procPostMessage         = user32.NewProc("PostMessageW")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procShutdownBlockReason = user32.NewProc("ShutdownBlockReasonCreate")
	procShutdownOrder       = kernel32.NewProc("SetProcessShutdownParameters")
	procRegisterSession     = wtsapi32.NewProc("WTSRegisterSessionNotification")
	procRegisterSuspend     = user32.NewProc("RegisterSuspendResumeNotification")
	procUnregisterSuspend   = user32.NewProc("UnregisterSuspendResumeNotification")
	procUnregisterSession   = wtsapi32.NewProc("WTSUnRegisterSessionNotification")
)

const (
	wmDestroy         = 0x0002
	wmClose           = 0x0010
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	wmPowerBroadcast  = 0x0218
	wmStop            = 0x8000 // WM_APP: stop was called
	wmSessionChange   = 0x02B1

	pbtSuspend         = 0x4
	pbtResumeAutomatic = 0x12
	wtsConsoleGone     = 0x2 // another user has the screen
	wtsRemoteGone      = 0x4 // the remote desktop was closed
	wtsLock            = 0x7
	wtsUnlock          = 0x8
)

// EventWindow is the class of the hidden window that hears of events.
const EventWindow = "GitboxEvents"

type wndClass struct {
	size, style                        uint32
	proc                               uintptr
	clsExtra, wndExtra                 int32
	instance, icon, cursor, background uintptr
	menuName, className                *uint16
	iconSm                             uintptr
}

type message struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	x, y    int32
	private uint32
}

var events struct {
	sync.Mutex
	class sync.Once
	err   error
	tell  func(Event)
	why   *uint16
}

// Watch calls tell for every event until stop is called. A program with
// a console hears of a sign-out or a shutdown only through a window, so
// there is one that is never shown. tell runs on the window's thread, one
// event at a time; for Ending and Sleeping Windows waits for it. why is
// what Windows shows the user should Ending take longer. There can be one
// watch at a time.
func Watch(why string, tell func(Event)) (stop func(), err error) {
	w, err := syscall.UTF16PtrFromString(why)
	if err != nil {
		return nil, err
	}
	events.Lock()
	defer events.Unlock()
	if events.tell != nil {
		return nil, errors.New("there is a watch already")
	}
	class, _ := syscall.UTF16PtrFromString(EventWindow)
	events.class.Do(func() {
		c := wndClass{proc: syscall.NewCallback(eventProc), className: class}
		c.size = uint32(unsafe.Sizeof(c))
		if r, _, err := procRegisterClass.Call(uintptr(unsafe.Pointer(&c))); r == 0 {
			events.err = fmt.Errorf("RegisterClassEx: %w", err)
		}
	})
	if events.err != nil {
		return nil, events.err
	}
	// Windows ends one program after another, those with a higher level
	// first. Visual Studio has the usual one, 0x280, and lets go of what
	// was typed there; Gitbox has to ask before that. Should this fail,
	// the last copy has the saved files.
	const first = 0x3FF // the highest that programs may use
	procShutdownOrder.Call(first, 0)
	type made struct {
		hwnd uintptr
		err  error
	}
	ready, done := make(chan made), make(chan struct{})
	events.tell, events.why = tell, w
	go func() {
		// A window belongs to the thread that made it.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)
		hwnd, _, err := procCreateWindow.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, 0, 0, 0)
		if hwnd == 0 {
			ready <- made{err: fmt.Errorf("CreateWindowEx: %w", err)}
			return
		}
		// Without a desktop there is nothing to lock, and this fails.
		const thisSession = 0
		reg, _, _ := procRegisterSession.Call(hwnd, thisSession)
		// A PC that only seems to sleep (Modern Standby) tells those who
		// asked for it. Windows may then say everything twice.
		const toWindow = 0
		susp, _, _ := procRegisterSuspend.Call(hwnd, toWindow)
		ready <- made{hwnd: hwnd}
		var m message
		for {
			r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
		if susp != 0 {
			procUnregisterSuspend.Call(susp)
		}
		if reg != 0 {
			procUnregisterSession.Call(hwnd)
		}
	}()
	got := <-ready
	if got.err != nil {
		<-done
		events.tell = nil
		return nil, got.err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			procPostMessage.Call(got.hwnd, wmStop, 0, 0)
			<-done
			events.Lock()
			events.tell = nil
			events.Unlock()
		})
	}, nil
}

func eventProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	// tell is set before the window exists and cleared after it is gone.
	switch msg {
	case wmQueryEndSession:
		procShutdownBlockReason.Call(hwnd, uintptr(unsafe.Pointer(events.why)))
		return 1 // Gitbox never stops a shutdown
	case wmEndSession:
		if wParam != 0 {
			events.tell(Ending)
		}
		return 0
	case wmPowerBroadcast:
		switch wParam {
		case pbtSuspend:
			events.tell(Sleeping)
		case pbtResumeAutomatic:
			events.tell(Awake)
		}
		return 1
	case wmSessionChange:
		switch wParam {
		case wtsLock, wtsConsoleGone, wtsRemoteGone:
			events.tell(Locked)
		case wtsUnlock:
			events.tell(Unlocked)
		}
		return 0
	case wmClose:
		events.tell(Ending)
		return 0
	case wmStop:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wParam, lParam)
	return r
}
