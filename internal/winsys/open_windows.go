package winsys

import (
	"errors"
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
	procThreadOfWindow  = user32.NewProc("GetWindowThreadProcessId")
	procAttachInput     = user32.NewProc("AttachThreadInput")
	procShowWindowAsync = user32.NewProc("ShowWindowAsync")
	procIsIconic        = user32.NewProc("IsIconic")
	procCurrentThread   = kernel32.NewProc("GetCurrentThreadId")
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
// Windows lets only the program in front do that, so this one shares the
// input of that program for a moment.
func ToFront(window uintptr) bool {
	if iconic, _, _ := procIsIconic.Call(window); iconic != 0 {
		const restore = 9
		procShowWindowAsync.Call(window, restore)
	}
	me, _, _ := procCurrentThread.Call()
	for range 10 {
		front, _, _ := procForeground.Call()
		if front == window {
			return true
		}
		other, _, _ := procThreadOfWindow.Call(front, 0)
		joined := uintptr(0)
		if front != 0 && other != 0 && other != me {
			joined, _, _ = procAttachInput.Call(me, other, 1)
		}
		procSetForeground.Call(window)
		if joined != 0 {
			procAttachInput.Call(me, other, 0)
		}
		time.Sleep(50 * time.Millisecond)
	}
	front, _, _ := procForeground.Call()
	return front == window
}
