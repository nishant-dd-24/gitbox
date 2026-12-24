package winsys

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

var (
	procLookupPrivilege  = advapi32.NewProc("LookupPrivilegeValueW")
	procAdjustPrivileges = advapi32.NewProc("AdjustTokenPrivileges")
)

// ProcessesHere are the running programs whose file is called name, such
// as "devenv.exe", in this Windows session: other users who are signed in
// at the same time have sessions of their own.
func ProcessesHere(name string) ([]uint32, error) {
	var here uint32
	if r, _, e := procSessionOfProcess.Call(uintptr(syscall.Getpid()), uintptr(unsafe.Pointer(&here))); r == 0 {
		return nil, e
	}
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(snap)
	var found []uint32
	var p syscall.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	for err = syscall.Process32First(snap, &p); err == nil; err = syscall.Process32Next(snap, &p) {
		if !strings.EqualFold(syscall.UTF16ToString(p.ExeFile[:]), name) {
			continue
		}
		var s uint32
		if r, _, _ := procSessionOfProcess.Call(uintptr(p.ProcessID), uintptr(unsafe.Pointer(&s))); r != 0 && s == here {
			found = append(found, p.ProcessID)
		}
	}
	if !errors.Is(err, syscall.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return found, nil
}

// OutOfReach is whether a process of this user's runs with rights that
// this one does not have, as after "Run as administrator".
func OutOfReach(pid uint32) bool {
	h, err := syscall.OpenProcess(ProcessQueryLimitedInformation, false, pid)
	if err != nil {
		return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
	}
	defer syscall.CloseHandle(h)
	theirs, err := elevated(h)
	if err != nil {
		return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
	}
	me, err := syscall.GetCurrentProcess()
	if err != nil {
		return false
	}
	ours, err := elevated(me)
	return err == nil && theirs && !ours
}

func elevated(process syscall.Handle) (bool, error) {
	var t syscall.Token
	if err := syscall.OpenProcessToken(process, syscall.TOKEN_QUERY, &t); err != nil {
		return false, err
	}
	defer t.Close()
	const tokenElevation = 20
	var yes, n uint32
	if err := syscall.GetTokenInformation(t, tokenElevation, (*byte)(unsafe.Pointer(&yes)), uint32(unsafe.Sizeof(yes)), &n); err != nil {
		return false, err
	}
	return yes != 0, nil
}

// DropPrivilege takes a privilege from this process for good. One that it
// does not have is no error.
func DropPrivilege(name string) error {
	me, err := syscall.GetCurrentProcess()
	if err != nil {
		return err
	}
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	p := struct {
		count      uint32
		luid       [2]uint32
		attributes uint32
	}{count: 1, attributes: 4} // SE_PRIVILEGE_REMOVED
	if r, _, e := procLookupPrivilege.Call(0, uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(&p.luid))); r == 0 {
		return e
	}
	const adjustPrivileges = 0x20
	var t syscall.Token
	if err := syscall.OpenProcessToken(me, adjustPrivileges, &t); err != nil {
		return err
	}
	defer t.Close()
	if r, _, e := procAdjustPrivileges.Call(uintptr(t), 0, uintptr(unsafe.Pointer(&p)), 0, 0, 0); r == 0 {
		return e
	}
	return nil
}

// CloseThisProcess takes from other programs of the same user the right to
// read or change this process's memory and to take over its handles. They
// may still see it, wait for it and end it, as from the Task Manager. A
// program that opened it before keeps what it has, and the threads stay
// open: it is no wall like the courier's (WINDOWS.md §6.1).
func CloseThisProcess() error {
	const terminate = "0x101001" // with SYNCHRONIZE and PROCESS_QUERY_LIMITED_INFORMATION
	me, err := syscall.GetCurrentProcess()
	if err != nil {
		return err
	}
	sa, free, err := Attributes("D:P(A;;GA;;;SY)(A;;" + terminate + ";;;OW)")
	if err != nil {
		return err
	}
	defer free()
	if r, _, e := procSetObjectRights.Call(uintptr(me), daclInformation, sa.SecurityDescriptor); r == 0 {
		return fmt.Errorf("SetKernelObjectSecurity: %w", e)
	}
	return nil
}
