package winsys

import (
	"errors"
	"syscall"
	"unsafe"
)

var (
	procGetDriveType       = kernel32.NewProc("GetDriveTypeW")
	procGetSystemDirectory = kernel32.NewProc("GetSystemDirectoryW")
)

// SystemDirectory is Windows' own folder for programs, C:\Windows\System32.
func SystemDirectory() string {
	b := make([]uint16, syscall.MAX_PATH)
	n, _, _ := procGetSystemDirectory.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	if n == 0 || int(n) > len(b) {
		return `C:\Windows\System32`
	}
	return syscall.UTF16ToString(b[:n])
}

// DriveFixed is a disk built into the computer.
const DriveFixed = 3

// DriveType says what kind of drive root, such as `C:\`, is.
func DriveType(root string) int {
	p, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return 0
	}
	r, _, _ := procGetDriveType.Call(uintptr(unsafe.Pointer(p)))
	return int(r)
}

// Attributes of files that a cloud service such as OneDrive keeps.
const (
	AttributePinned       = 0x00080000
	AttributeUnpinned     = 0x00100000
	AttributeRecallOnOpen = 0x00040000
	AttributeRecallOnData = 0x00400000
)

// MachineString reads a text value under HKEY_LOCAL_MACHINE, which only
// administrators can change. The 64-bit part of the registry is read.
func MachineString(key, name string) (string, error) {
	buf := make([]uint16, 1024)
	size, err := machineValue(key, name, syscall.REG_SZ, unsafe.Pointer(&buf[0]), uint32(len(buf)*2))
	if err != nil {
		return "", err
	}
	return syscall.UTF16ToString(buf[:size/2]), nil
}

// MachineNumber is MachineString for a number.
func MachineNumber(key, name string) (uint32, error) {
	var n uint32
	_, err := machineValue(key, name, syscall.REG_DWORD_LITTLE_ENDIAN, unsafe.Pointer(&n), 4)
	return n, err
}

func machineValue(key, name string, want uint32, buf unsafe.Pointer, size uint32) (uint32, error) {
	k, err := syscall.UTF16PtrFromString(key)
	if err != nil {
		return 0, err
	}
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	var h syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, k, 0, syscall.KEY_QUERY_VALUE|syscall.KEY_WOW64_64KEY, &h); err != nil {
		return 0, err
	}
	defer syscall.RegCloseKey(h)
	var typ uint32
	if err := syscall.RegQueryValueEx(h, n, nil, &typ, (*byte)(buf), &size); err != nil {
		return 0, err
	}
	if typ != want {
		return 0, errors.New("the value is of another kind")
	}
	return size, nil
}
