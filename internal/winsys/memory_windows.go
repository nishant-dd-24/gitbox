package winsys

import (
	"syscall"
	"unsafe"
)

var (
	procVirtualAlloc     = kernel32.NewProc("VirtualAlloc")
	procVirtualFree      = kernel32.NewProc("VirtualFree")
	procVirtualLock      = kernel32.NewProc("VirtualLock")
	procVirtualUnlock    = kernel32.NewProc("VirtualUnlock")
	procWerExcludeMemory = kernel32.NewProc("WerRegisterExcludedMemoryBlock")
	procWerIncludeMemory = kernel32.NewProc("WerUnregisterExcludedMemoryBlock")
)

const (
	memCommit     = 0x1000
	memReserve    = 0x2000
	memRelease    = 0x8000
	pageReadWrite = 0x04
)

func base(mem []byte) uintptr { return uintptr(unsafe.Pointer(unsafe.SliceData(mem))) }

// AllocPages returns n zeroed bytes in pages of their own, outside Go's
// heap: the garbage collector neither moves nor copies them.
func AllocPages(n int) ([]byte, error) {
	r, _, e := procVirtualAlloc.Call(0, uintptr(n), memCommit|memReserve, pageReadWrite)
	if r == 0 {
		return nil, e
	}
	// The address is not Go's memory, so go vet's rule about turning a
	// uintptr into a pointer does not apply; this form says so.
	p := *(*unsafe.Pointer)(unsafe.Pointer(&r))
	return unsafe.Slice((*byte)(p), n), nil
}

// FreePages gives back what AllocPages returned.
func FreePages(mem []byte) error {
	if r, _, e := procVirtualFree.Call(base(mem), 0, memRelease); r == 0 {
		return e
	}
	return nil
}

// LockPages keeps memory out of the page file. A process may lock only a
// few pages unless it raises its working set.
func LockPages(mem []byte) error {
	if r, _, e := procVirtualLock.Call(base(mem), uintptr(len(mem))); r == 0 {
		return e
	}
	return nil
}

// UnlockPages ends LockPages.
func UnlockPages(mem []byte) error {
	if r, _, e := procVirtualUnlock.Call(base(mem), uintptr(len(mem))); r == 0 {
		return e
	}
	return nil
}

// ExcludeFromReports keeps memory out of the dumps that Windows Error
// Reporting makes when the program crashes.
func ExcludeFromReports(mem []byte) error {
	if r, _, _ := procWerExcludeMemory.Call(base(mem), uintptr(len(mem))); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

// IncludeInReports ends ExcludeFromReports, before the pages are freed.
func IncludeInReports(mem []byte) error {
	if r, _, _ := procWerIncludeMemory.Call(base(mem)); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}
