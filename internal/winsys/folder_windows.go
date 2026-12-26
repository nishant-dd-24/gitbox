package winsys

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

// This file has what choosing a folder on this PC needs: Windows' own window
// for it, and what one has to know of a folder before it is copied.

var (
	procPeekNamedPipe     = kernel32.NewProc("PeekNamedPipe")
	procFreeSpace         = kernel32.NewProc("GetDiskFreeSpaceExW")
	procCurrentThread     = kernel32.NewProc("GetCurrentThreadId")
	procCreateInstance    = ole32.NewProc("CoCreateInstance")
	procEnumThreadWindows = user32.NewProc("EnumThreadWindows")
	procGetClassName      = user32.NewProc("GetClassNameW")
	procIsWindowVisible   = user32.NewProc("IsWindowVisible")
	procKnownFolder       = shell32.NewProc("SHGetKnownFolderPath")
	procSetDpiAwareness   = user32.NewProc("SetProcessDpiAwarenessContext")

	clsidFileOpenDialog = syscall.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	// ownWindow is the name under which Windows remembers things for the window.
	ownWindow         = syscall.GUID{Data1: 0x6B7C2E51, Data2: 0x3F0A, Data3: 0x4C8E, Data4: [8]byte{0x9D, 0x14, 0x5A, 0xE2, 0x07, 0xB3, 0x68, 0xCF}}
	iidFileOpenDialog = syscall.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
)

// IsLink says whether path is one that leads to another place: a symbolic
// link or a junction. A file that OneDrive keeps online is none, although
// Windows marks both in the same way.
func IsLink(path string) (bool, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	const (
		shareAll      = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE
		asItIs        = syscall.FILE_FLAG_OPEN_REPARSE_POINT | syscall.FILE_FLAG_BACKUP_SEMANTICS
		attributeTag  = 9 // FileAttributeTagInfo
		nameSurrogate = 0x20000000
	)
	h, err := syscall.CreateFile(p, FileReadAttributes, shareAll, nil, syscall.OPEN_EXISTING, asItIs, 0)
	if err != nil {
		return false, &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer syscall.CloseHandle(h)
	var info struct{ attributes, tag uint32 }
	if r, _, e := procFileInfoByHandle.Call(uintptr(h), attributeTag, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info)); r == 0 {
		return false, &os.PathError{Op: "read the kind of", Path: path, Err: e}
	}
	return info.attributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 && info.tag&nameSurrogate != 0, nil
}

// FreeSpace is how many bytes this user may still write on folder's drive.
func FreeSpace(folder string) (int64, error) {
	p, err := syscall.UTF16PtrFromString(folder)
	if err != nil {
		return 0, err
	}
	var free uint64
	if r, _, e := procFreeSpace.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&free)), 0, 0); r == 0 {
		return 0, &os.PathError{Op: "read the free space of", Path: folder, Err: e}
	}
	return int64(min(free, 1<<62)), nil
}

// Folders that Windows keeps for each user. They may lie elsewhere than in
// the user's profile, such as in OneDrive or on a server.
var (
	FolderDesktop   = syscall.GUID{Data1: 0xB4BFCC3A, Data2: 0xDB2C, Data3: 0x424C, Data4: [8]byte{0xB0, 0x29, 0x7F, 0xE9, 0x9A, 0x87, 0xC6, 0x41}}
	FolderDocuments = syscall.GUID{Data1: 0xFDD39AD0, Data2: 0x238F, Data3: 0x46AF, Data4: [8]byte{0xAD, 0xB4, 0x6C, 0x85, 0x48, 0x03, 0x69, 0xC7}}
	FolderDownloads = syscall.GUID{Data1: 0x374DE290, Data2: 0x123F, Data3: 0x4565, Data4: [8]byte{0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B}}
)

// KnownFolder is where such a folder is for this user, whether it exists or
// not.
func KnownFolder(id syscall.GUID) (string, error) {
	const dontVerify = 0x4000 // KF_FLAG_DONT_VERIFY
	var path *uint16
	hr, _, _ := procKnownFolder.Call(uintptr(unsafe.Pointer(&id)), dontVerify, 0, uintptr(unsafe.Pointer(&path)))
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(path)))
	if hr != 0 {
		return "", fmt.Errorf("Windows does not say where a known folder is: 0x%08x", uint32(hr))
	}
	return wide(path, 32768), nil
}

// Places in the tables of functions of IFileOpenDialog and IShellItem.
const (
	fnShow           = 3
	fnSetOptions     = 9
	fnGetOptions     = 10
	fnSetTitle       = 17
	fnGetResult      = 20
	fnSetClientGUID  = 24
	fnClearClient    = 25
	fnGetDisplayName = 5
)

// PickFolder shows Windows' window for choosing a folder and waits for the
// user. The answer is "" when they close it without choosing. Windows loads
// other programs' extensions into the process that does this.
func PickFolder(title string) (string, error) {
	name, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return "", err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const apartment = 2 // such a window needs a thread of its own
	r, _, _ := procCoInitialize.Call(0, apartment)
	if err := result(r); err != nil {
		return "", err
	}
	defer procCoUninitialize.Call()

	var dialog, item *comObject
	const inThisProcess = 1
	r, _, _ = procCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, inThisProcess,
		uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&dialog)))
	if err := result(r); err != nil {
		return "", err
	}
	defer dialog.release()
	var options uint32
	if err := result(dialog.call(fnGetOptions, uintptr(unsafe.Pointer(&options)))); err != nil {
		return "", err
	}
	const (
		keepDirectory = 0x8
		folders       = 0x20
		onADrive      = 0x40
		mustExist     = 0x800
		notRecent     = 0x2000000
		cancelled     = Result(0x800704C7)
	)
	if err := result(dialog.call(fnSetOptions, uintptr(options|keepDirectory|folders|onADrive|mustExist|notRecent))); err != nil {
		return "", err
	}
	if err := result(dialog.call(fnSetTitle, uintptr(unsafe.Pointer(name)))); err != nil {
		return "", err
	}

	// Windows opens the window next time where it was, and on a shared PC that
	// is another student's folder.
	if err := result(dialog.call(fnSetClientGUID, uintptr(unsafe.Pointer(&ownWindow)))); err != nil {
		return "", err
	}
	defer dialog.call(fnClearClient)

	thread, _, _ := procCurrentThread.Call()
	closed := make(chan struct{})
	go dialogToFront(thread, closed)
	err = result(dialog.call(fnShow, 0))
	close(closed)
	if err == cancelled {
		return "", nil
	} else if err != nil {
		return "", err
	}

	if err := result(dialog.call(fnGetResult, uintptr(unsafe.Pointer(&item)))); err != nil {
		return "", err
	}
	defer item.release()
	const asPath = 0x80058000 // SIGDN_FILESYSPATH
	var path *uint16
	if err := result(item.call(fnGetDisplayName, asPath, uintptr(unsafe.Pointer(&path)))); err != nil {
		return "", err
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(path)))
	return wide(path, 1<<15), nil
}

// dialogToFront waits for the thread's dialog and puts it before the other
// windows: the program that the user clicked in is the browser, so Windows
// would open it behind that one.
func dialogToFront(thread uintptr, closed <-chan struct{}) {
	var dialog uintptr
	look := syscall.NewCallback(func(window, _ uintptr) uintptr {
		var class [16]uint16
		n, _, _ := procGetClassName.Call(window, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
		shown, _, _ := procIsWindowVisible.Call(window)
		if shown != 0 && string(utf16.Decode(class[:n])) == "#32770" {
			dialog = window
			return 0
		}
		return 1
	})
	for range 200 {
		procEnumThreadWindows.Call(thread, look, 0)
		if dialog != 0 {
			ToFront(dialog)
			return
		}
		select {
		case <-closed:
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// wide is the text at s, which ends with a zero, up to longest characters.
func wide(s *uint16, longest int) string {
	n := 0
	for n < longest && *(*uint16)(unsafe.Add(unsafe.Pointer(s), 2*n)) != 0 {
		n++
	}
	return string(utf16.Decode(unsafe.Slice(s, n)))
}

// EndWithInput has this process end once nobody holds the other end of its
// standard input any more, if that is a pipe. It looks instead of reading:
// while one thread reads, others that ask Windows about the same pipe have to
// wait, as the libraries of the window's extensions do when they are loaded.
func EndWithInput() {
	in := os.Stdin.Fd()
	ended := func() bool {
		r, _, e := procPeekNamedPipe.Call(in, 0, 0, 0, 0, 0)
		return r == 0 && e == syscall.ERROR_BROKEN_PIPE
	}
	go func() {
		for !ended() {
			time.Sleep(200 * time.Millisecond)
		}
		os.Exit(1)
	}()
}

// FolderMain is "gitbox __folder": it shows the window and writes the chosen
// path as one JSON string, "" without one. It ends with its standard input.
func FolderMain() int {
	EndWithInput()
	// Without this the window is blurred on a screen that enlarges text.
	if procSetDpiAwareness.Find() == nil {
		const eachMonitor = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, -4
		procSetDpiAwareness.Call(eachMonitor)
	}
	path, err := PickFolder("Choose your project's folder")
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(path)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
