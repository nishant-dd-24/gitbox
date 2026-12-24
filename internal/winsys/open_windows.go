package winsys

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// This file opens windows for the user: a folder, a program with a file, and
// one that is open already. What is started gets none of Gitbox's handles and
// outlives it.

var (
	procForeground      = user32.NewProc("GetForegroundWindow")
	procSetForeground   = user32.NewProc("SetForegroundWindow")
	procSendInput       = user32.NewProc("SendInput")
	procShowWindowAsync = user32.NewProc("ShowWindowAsync")
	procIsIconic        = user32.NewProc("IsIconic")
)

// OpenFolder shows a folder in the user's file manager. A path that is not a
// folder is refused, as Windows would run a program there.
func OpenFolder(path string) error {
	path = filepath.Clean(path)
	if fi, err := os.Lstat(path); err != nil {
		return err
	} else if !fi.IsDir() || !filepath.IsAbs(path) {
		return errors.New(path + " is not a folder")
	}
	return shellOpen(strings.TrimSuffix(path, `\`)+`\`, "", "")
}

// OpenWith starts program, which finds file as its only argument.
func OpenWith(program, file string) error {
	if !filepath.IsAbs(program) || !filepath.IsAbs(file) {
		return errors.New("a program and its file need their whole paths")
	}
	arg, err := quoted(file)
	if err != nil {
		return err
	}
	return shellOpen(program, arg, filepath.Dir(program))
}

// Edge is the browser that comes with Windows 11, where its installer puts
// it. The user's own settings are not asked, so that nothing else is taken
// for it.
func Edge() (string, error) {
	for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")} {
		exe := filepath.Join(base, `Microsoft\Edge\Application\msedge.exe`)
		if fi, err := os.Stat(exe); filepath.IsAbs(exe) && err == nil && fi.Mode().IsRegular() {
			return exe, nil
		}
	}
	return "", errors.New("Edge is not on this PC")
}

// OpenWindow shows the page at path in a window of its own, without tabs and
// address, of width by height at first. The user's own Edge shows it.
func OpenWindow(path string, width, height int) error {
	exe, err := Edge()
	if err != nil {
		return err
	}
	if !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) {
		return errors.New("not a file on this PC")
	}
	page := url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(path)}
	return shellOpen(exe, fmt.Sprintf(`"--app=%s" --window-size=%d,%d --no-first-run`, page.String(), width, height), filepath.Dir(exe))
}

// OpenAddress opens a web address in the user's browser. It takes only one
// that is written in the program.
func OpenAddress(https string) error {
	if !strings.HasPrefix(https, "https://") || strings.ContainsAny(https, "\"\\ %\x00") {
		return errors.New("not an address")
	}
	browser, err := DefaultBrowser()
	if err != nil {
		return err
	}
	return shellOpen(browser, `"`+https+`"`, filepath.Dir(browser))
}

// quoted is a path as one argument. No name in Windows has a quotation mark;
// a backslash at the end would take the closing one for itself.
func quoted(path string) (string, error) {
	if strings.ContainsAny(path, "\"\x00") {
		return "", errors.New("the file's name has a quotation mark")
	}
	return `"` + path + strings.Repeat(`\`, len(path)-len(strings.TrimRight(path, `\`))) + `"`, nil
}

func shellOpen(what, args, dir string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	file, err := syscall.UTF16PtrFromString(what)
	if err != nil {
		return err
	}
	var a, d *uint16
	if args != "" {
		if a, err = syscall.UTF16PtrFromString(args); err != nil {
			return err
		}
	}
	if dir != "" {
		if d, err = syscall.UTF16PtrFromString(dir); err != nil {
			return err
		}
	}
	const showNormal = 1
	r, _, err := procShellExecute.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(d)), showNormal)
	if r > 32 { // the call's way to say that it worked
		return nil
	}
	return err
}

// ToFront puts a window before the others, and says whether it is there.
// Windows lets a program do that which had the latest input. So this one gives
// itself some: an event of the mouse in which nothing moves or is pressed.
func ToFront(window uintptr) bool {
	if iconic, _, _ := procIsIconic.Call(window); iconic != 0 {
		const restore = 9
		procShowWindowAsync.Call(window, restore)
	}
	for range 10 {
		if front, _, _ := procForeground.Call(); front == window {
			return true
		}
		var nothing struct { // INPUT, with a MOUSEINPUT
			kind          uint32
			dx, dy        int32
			data, flags   uint32
			time          uint32
			extra, beyond uintptr
		}
		procSendInput.Call(1, uintptr(unsafe.Pointer(&nothing)), unsafe.Sizeof(nothing))
		procSetForeground.Call(window)
		time.Sleep(50 * time.Millisecond)
	}
	front, _, _ := procForeground.Call()
	return front == window
}
