package winsys

import (
	"syscall"
	"unsafe"
)

var (
	procWideToMulti = kernel32.NewProc("WideCharToMultiByte")
	procGetACP      = kernel32.NewProc("GetACP")
)

// ToANSI writes s in this PC's code page from before Unicode, such as
// Windows-1252, which old files use. ok is false when it cannot hold s.
func ToANSI(s string) (b []byte, ok bool) {
	if s == "" {
		return []byte{}, true
	}
	const (
		utf8Page  = 65001
		noBestFit = 0x400
	)
	if page, _, _ := procGetACP.Call(); page == utf8Page {
		return nil, false // it cannot say what it could not write
	}
	in, err := syscall.UTF16FromString(s)
	if err != nil {
		return nil, false
	}
	in = in[:len(in)-1]
	out := make([]byte, 4*len(in))
	var lost int32
	n, _, _ := procWideToMulti.Call(0, noBestFit, uintptr(unsafe.Pointer(&in[0])), uintptr(len(in)),
		uintptr(unsafe.Pointer(&out[0])), uintptr(len(out)), 0, uintptr(unsafe.Pointer(&lost)))
	if n == 0 || lost != 0 {
		return nil, false
	}
	return out[:n], true
}
