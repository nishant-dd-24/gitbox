package winsys

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

var (
	shell32              = syscall.NewLazyDLL("shell32.dll")
	shlwapi              = syscall.NewLazyDLL("shlwapi.dll")
	procAssocQueryString = shlwapi.NewProc("AssocQueryStringW")
	procShellExecute     = shell32.NewProc("ShellExecuteW")
	procSessionOfProcess = kernel32.NewProc("ProcessIdToSessionId")
)

// DefaultBrowser is the program that the user's web addresses open in.
func DefaultBrowser() (string, error) {
	http, _ := syscall.UTF16PtrFromString("http")
	open, _ := syscall.UTF16PtrFromString("open")
	const isProtocol, executable = 0x1000, 2
	out := make([]uint16, 1024)
	n := uint32(len(out))
	r, _, _ := procAssocQueryString.Call(isProtocol, executable, uintptr(unsafe.Pointer(http)), uintptr(unsafe.Pointer(open)),
		uintptr(unsafe.Pointer(&out[0])), uintptr(unsafe.Pointer(&n)))
	if int32(r) != 0 {
		return "", errors.New("Windows names no web browser")
	}
	exe := syscall.UTF16ToString(out)
	if fi, err := os.Stat(exe); !filepath.IsAbs(exe) || err != nil || !fi.Mode().IsRegular() {
		return "", errors.New("the web browser that Windows names is not there")
	}
	return exe, nil
}

// OpenInBrowser opens the page at path in the user's web browser. The
// kind of the file is not asked: with Visual Studio installed, Windows
// opens .html files there, or asks which program to use. The browser is
// the user's: it gets none of Gitbox's handles and outlives it.
func OpenInBrowser(path string) error {
	exe, err := DefaultBrowser()
	if err != nil {
		return err
	}
	if strings.Contains(path, `"`) {
		return errors.New("the file's name has a quotation mark")
	}
	open, _ := syscall.UTF16PtrFromString("open")
	program, err := syscall.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	file, err := syscall.UTF16PtrFromString(`"` + path + `"`)
	if err != nil {
		return err
	}
	const showNormal = 1
	r, _, err := procShellExecute.Call(0, uintptr(unsafe.Pointer(open)), uintptr(unsafe.Pointer(program)), uintptr(unsafe.Pointer(file)), 0, showNormal)
	if r > 32 { // the call's way to say that it worked
		return nil
	}
	return err
}

// HasDesktop is whether this process runs where someone can see its
// windows, and not as a service or through a remote command.
func HasDesktop() bool {
	var id uint32
	r, _, _ := procSessionOfProcess.Call(uintptr(syscall.Getpid()), uintptr(unsafe.Pointer(&id)))
	return r != 0 && id != 0
}

// BootID identifies this start of Windows: a number that goes up with
// each one. It is "" when it cannot be read.
func BootID() string {
	n, err := MachineNumber(`SYSTEM\CurrentControlSet\Control\Session Manager\Memory Management\PrefetchParameters`, "BootId")
	if err != nil {
		return ""
	}
	return "windows-" + strconv.FormatUint(uint64(n), 10)
}
