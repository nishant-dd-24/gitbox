package winsys

import (
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	ntdll = syscall.NewLazyDLL("ntdll.dll")

	procNtCreateFile     = ntdll.NewProc("NtCreateFile")
	procStatusToError    = ntdll.NewProc("RtlNtStatusToDosErrorNoTeb")
	procFileInfoByHandle = kernel32.NewProc("GetFileInformationByHandleEx")
	procLCMapString      = kernel32.NewProc("LCMapStringEx")
	procGetFinalPath     = kernel32.NewProc("GetFinalPathNameByHandleW")
)

type unicodeString struct {
	Length, MaximumLength uint16
	Buffer                *uint16
}

type objectAttributes struct {
	Length           uint32
	Root             syscall.Handle
	Name             *unicodeString
	Attributes       uint32
	Descriptor       uintptr
	QualityOfService uintptr
}

type ioStatusBlock struct {
	Status      uintptr
	Information uintptr
}

const (
	objCaseInsensitive = 0x40
	fileOpen           = 1
	// The caller may use the handle with ordinary reads.
	fileSynchronousIO = 0x20
	// A link is opened itself, never what it leads to.
	fileOpenReparsePoint = 0x200000
	shareAll             = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE

	errorInvalidName = syscall.Errno(123)
)

// OpenAt opens the existing file or folder name in the open folder dir.
// name is one name and not a path: one that could lead elsewhere, or to
// an alternate stream of a file, is refused. A link is opened itself, so
// the caller looks at the attributes before it uses the handle.
func OpenAt(dir syscall.Handle, name string, access uint32) (syscall.Handle, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "\\/:\x00") {
		return syscall.InvalidHandle, errorInvalidName
	}
	u, err := syscall.UTF16FromString(name)
	if err != nil {
		return syscall.InvalidHandle, err
	}
	n := (len(u) - 1) * 2
	if n > 0xfffc {
		return syscall.InvalidHandle, errorInvalidName
	}
	us := unicodeString{Length: uint16(n), MaximumLength: uint16(n + 2), Buffer: &u[0]}
	oa := objectAttributes{Root: dir, Name: &us, Attributes: objCaseInsensitive}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var h syscall.Handle
	var iosb ioStatusBlock
	st, _, _ := procNtCreateFile.Call(uintptr(unsafe.Pointer(&h)), uintptr(access|Synchronize|FileReadAttributes),
		uintptr(unsafe.Pointer(&oa)), uintptr(unsafe.Pointer(&iosb)), 0, 0, shareAll, fileOpen,
		fileSynchronousIO|fileOpenReparsePoint, 0, 0)
	if int32(st) < 0 {
		e, _, _ := procStatusToError.Call(st)
		return syscall.InvalidHandle, syscall.Errno(e)
	}
	return h, nil
}

// FileStat is what an open file is and was like at one moment.
type FileStat struct {
	Volume     uint32
	Index      uint64 // the file's number on the volume
	Attributes uint32
	Size       int64
	Written    int64 // last write, in 100 ns since 1601
	Changed    int64 // last change of any kind, names and attributes included
}

type fileBasicInfo struct {
	Created, Accessed, Written, Changed int64
	Attributes                          uint32
	_                                   uint32
}

// Stat describes the open file h.
func Stat(h syscall.Handle) (FileStat, error) {
	var d syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &d); err != nil {
		return FileStat{}, err
	}
	var b fileBasicInfo
	if r, _, e := procFileInfoByHandle.Call(uintptr(h), 0 /* FileBasicInfo */, uintptr(unsafe.Pointer(&b)), unsafe.Sizeof(b)); r == 0 {
		return FileStat{}, e
	}
	return FileStat{
		Volume: d.VolumeSerialNumber, Index: uint64(d.FileIndexHigh)<<32 | uint64(d.FileIndexLow), Attributes: d.FileAttributes,
		Size: int64(d.FileSizeHigh)<<32 | int64(d.FileSizeLow), Written: b.Written, Changed: b.Changed,
	}, nil
}

// Time turns a time of FileStat into Go's.
func Time(t int64) time.Time {
	ft := syscall.Filetime{LowDateTime: uint32(t), HighDateTime: uint32(t >> 32)}
	return time.Unix(0, ft.Nanoseconds())
}

// UpperName is name with its letters as Windows compares them in file
// names, where "README" and "ReadMe" are the same file. Without the
// flag for linguistic casing LCMapStringEx follows the file system.
func UpperName(name string) string {
	const lcmapUppercase = 0x200
	in, err := syscall.UTF16FromString(name)
	if err != nil || len(in) < 2 {
		return name
	}
	in = in[:len(in)-1]
	out := make([]uint16, len(in)) // this mapping keeps the length
	invariant := uint16(0)
	n, _, _ := procLCMapString.Call(uintptr(unsafe.Pointer(&invariant)), lcmapUppercase,
		uintptr(unsafe.Pointer(&in[0])), uintptr(len(in)), uintptr(unsafe.Pointer(&out[0])), uintptr(len(out)), 0, 0, 0)
	if n == 0 {
		return name
	}
	return syscall.UTF16ToString(out[:n])
}

// FinalPath is where path leads once every link and short name on the way
// is followed, for example C:\Users\Asha Rao for C:\Users\ASHARA~1.
func FinalPath(path string) (string, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := syscall.CreateFile(p, FileReadAttributes, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer syscall.CloseHandle(h)
	out := make([]uint16, 32768)
	n, _, e := procGetFinalPath.Call(uintptr(h), uintptr(unsafe.Pointer(&out[0])), uintptr(len(out)), 0)
	if n == 0 || n >= uintptr(len(out)) {
		return "", e
	}
	return strings.TrimPrefix(syscall.UTF16ToString(out[:n]), `\\?\`), nil
}
