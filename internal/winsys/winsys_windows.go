// Package winsys declares the Windows calls that Gitbox needs and Go's
// syscall package does not have. They are kept in one place so that they
// can be read in one sitting: packages that enforce something use no
// third-party module (D-002). Only DLLs that Windows itself always loads
// from its system directory are named here (the KnownDLLs).
package winsys

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

var (
	advapi32 = syscall.NewLazyDLL("advapi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procGetSecurityInfo      = advapi32.NewProc("GetSecurityInfo")
	procStringToSD           = advapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	procLockFileEx           = kernel32.NewProc("LockFileEx")
	procUnlockFileEx         = kernel32.NewProc("UnlockFileEx")
	procSetFileInfoByHandle  = kernel32.NewProc("SetFileInformationByHandle")
	errNoSecurityDescription = errors.New("the file system keeps no owner and no access rights")
)

// Access rights that the syscall package does not name.
const (
	Delete             = 0x00010000
	ReadControl        = 0x00020000
	WriteDAC           = 0x00040000
	WriteOwner         = 0x00080000
	Synchronize        = 0x00100000
	GenericAll         = 0x10000000
	GenericExecute     = 0x20000000
	FileReadData       = 0x0001
	FileWriteData      = 0x0002
	FileAppendData     = 0x0004
	FileWriteEA        = 0x0010
	FileExecute        = 0x0020
	FileDeleteChild    = 0x0040
	FileReadAttributes = 0x0080
	FileWriteAttribute = 0x0100

	ProcessQueryLimitedInformation = 0x1000
)

// Errors that the syscall package does not name.
const (
	ErrorSharingViolation  = syscall.Errno(32)
	ErrorHandleDiskFull    = syscall.Errno(39)
	ErrorDiskFull          = syscall.Errno(112)
	ErrorDiskQuotaExceeded = syscall.Errno(1295)
	ErrorNotEnoughQuota    = syscall.Errno(1816)
)

// Grant is one entry that allows something in an access list.
type Grant struct {
	SID  string // "S-1-5-32-545"; "" when the entry's kind is not known
	Mask uint32
}

// Security is who owns an object and who is allowed what.
type Security struct {
	Owner string
	// Open: there is no access list at all, so everybody may do anything.
	Open   bool
	Grants []Grant
}

type aclHeader struct {
	Revision, _ byte
	Size        uint16
	Count       uint16
	_           uint16
}

type aceHeader struct {
	Type, Flags byte
	Size        uint16
	Mask        uint32
	// The SID follows in the kinds of entry read here.
}

const (
	seFileObject        = 1
	ownerInformation    = 1
	daclInformation     = 4
	inheritOnlyACE      = 0x08
	aceAllowed          = 0
	aceDenied           = 1
	aceDeniedObject     = 6
	aceAllowedCallback  = 9
	aceDeniedCallback   = 10
	aceDeniedCallbackOb = 12
)

// FileSecurity reads the owner and the access list of an open file or
// folder; the handle needs READ_CONTROL. Entries that deny are left out,
// so the answer never says less access than there is. Entries that only
// new files inherit do not count for the object itself.
func FileSecurity(h syscall.Handle) (*Security, error) {
	var owner *syscall.SID
	var acl *aclHeader
	var sd syscall.Handle
	r, _, _ := procGetSecurityInfo.Call(uintptr(h), seFileObject, ownerInformation|daclInformation,
		uintptr(unsafe.Pointer(&owner)), 0, uintptr(unsafe.Pointer(&acl)), 0, uintptr(unsafe.Pointer(&sd)))
	if r != 0 {
		return nil, fmt.Errorf("reading the owner and access rights: %w", syscall.Errno(r))
	}
	defer syscall.LocalFree(sd)
	if owner == nil {
		return nil, errNoSecurityDescription
	}
	s := &Security{}
	var err error
	if s.Owner, err = owner.String(); err != nil {
		return nil, fmt.Errorf("reading the owner: %w", err)
	}
	if acl == nil {
		s.Open = true
		return s, nil
	}
	p := unsafe.Add(unsafe.Pointer(acl), unsafe.Sizeof(*acl))
	end := unsafe.Add(unsafe.Pointer(acl), uintptr(acl.Size))
	for i := 0; i < int(acl.Count); i++ {
		if uintptr(p)+unsafe.Sizeof(aceHeader{}) > uintptr(end) {
			return nil, errors.New("reading the access rights: the list is damaged")
		}
		a := (*aceHeader)(p)
		if uintptr(a.Size) < unsafe.Sizeof(*a) || uintptr(p)+uintptr(a.Size) > uintptr(end) {
			return nil, errors.New("reading the access rights: the list is damaged")
		}
		next := unsafe.Add(p, uintptr(a.Size))
		switch {
		case a.Flags&inheritOnlyACE != 0:
		case a.Type == aceDenied, a.Type == aceDeniedObject, a.Type == aceDeniedCallback, a.Type == aceDeniedCallbackOb:
		case a.Type == aceAllowed, a.Type == aceAllowedCallback:
			sid, err := (*syscall.SID)(unsafe.Add(p, unsafe.Sizeof(*a))).String()
			if err != nil {
				return nil, fmt.Errorf("reading the access rights: %w", err)
			}
			s.Grants = append(s.Grants, Grant{SID: sid, Mask: a.Mask})
		default:
			// A kind of entry not known here may allow anything.
			s.Grants = append(s.Grants, Grant{Mask: GenericAll})
		}
		p = next
	}
	return s, nil
}

// UserSID is the account this process runs as.
func UserSID() (string, error) {
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String()
}

// AccountName is the name of an account for messages, or the SID itself
// when it has none.
func AccountName(sid string) string {
	if sid == "" {
		return "an account that cannot be read"
	}
	s, err := syscall.StringToSid(sid)
	if err != nil {
		return sid
	}
	name, domain, _, err := s.LookupAccount("")
	switch {
	case err != nil || name == "":
		return sid
	case domain == "":
		return name
	}
	return domain + `\` + name
}

// PrivateAttributes describe a new file or folder that only the user,
// the system and administrators can use, whatever its parent allows, and
// that passes the same on to what is made inside it. release frees them.
func PrivateAttributes() (sa *syscall.SecurityAttributes, release func(), err error) {
	me, err := UserSID()
	if err != nil {
		return nil, nil, err
	}
	return Attributes("O:" + me + "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + me + ")")
}

// Attributes describe a new object by an owner and access list in
// Windows' text form (SDDL). release frees them.
func Attributes(sddl string) (sa *syscall.SecurityAttributes, release func(), err error) {
	text, err := syscall.UTF16PtrFromString(sddl)
	if err != nil {
		return nil, nil, err
	}
	var sd syscall.Handle
	if r, _, e := procStringToSD.Call(uintptr(unsafe.Pointer(text)), 1, uintptr(unsafe.Pointer(&sd)), 0); r == 0 {
		return nil, nil, fmt.Errorf("access rights %q: %w", sddl, e)
	}
	sa = &syscall.SecurityAttributes{SecurityDescriptor: uintptr(sd)}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	return sa, func() { syscall.LocalFree(sd) }, nil
}

const (
	lockFailImmediately = 1
	lockExclusive       = 2
	errorLockViolation  = syscall.Errno(33)
	// Windows refuses other programs access to a locked range, so the
	// locked byte lies far behind the end of any file of Gitbox's.
	lockOffsetHigh = 0x40000000
)

// LockFile locks an open file until it is unlocked or closed. busy means
// that wait is false and another handle holds it.
func LockFile(h syscall.Handle, exclusive, wait bool) (busy bool, err error) {
	flags := uintptr(0)
	if exclusive {
		flags |= lockExclusive
	}
	if !wait {
		flags |= lockFailImmediately
	}
	o := syscall.Overlapped{OffsetHigh: lockOffsetHigh}
	r, _, e := procLockFileEx.Call(uintptr(h), flags, 0, 1, 0, uintptr(unsafe.Pointer(&o)))
	switch {
	case r != 0:
		return false, nil
	case !wait && errors.Is(e, errorLockViolation):
		return true, nil
	}
	return false, e
}

// UnlockFile ends LockFile. Closing the file does too, but only at a
// moment that Windows chooses.
func UnlockFile(h syscall.Handle) error {
	o := syscall.Overlapped{OffsetHigh: lockOffsetHigh}
	if r, _, e := procUnlockFileEx.Call(uintptr(h), 0, 1, 0, uintptr(unsafe.Pointer(&o))); r == 0 {
		return e
	}
	return nil
}

type renameInfo struct {
	Flags  uint32
	Root   syscall.Handle
	Length uint32
	Name   [1]uint16
}

const (
	fileRenameInfoEx  = 22
	renameReplace     = 0x1
	renamePOSIX       = 0x2
	ErrorNotSupported = syscall.Errno(50)
	ErrorInvalidFunc  = syscall.Errno(1)
	ErrorInvalidParam = syscall.Errno(87)
)

// Rename gives the open file h (opened with DELETE) the full path to and
// replaces what is there in one step, also while other programs have it
// open: they keep the old file.
func Rename(h syscall.Handle, to string) error {
	name, err := syscall.UTF16FromString(to)
	if err != nil {
		return err
	}
	off := unsafe.Offsetof(renameInfo{}.Name)
	// uint64 keeps the buffer aligned for the handle inside it.
	buf := make([]uint64, (off+uintptr(len(name))*2)/8+1)
	ri := (*renameInfo)(unsafe.Pointer(&buf[0]))
	ri.Flags = renameReplace | renamePOSIX
	ri.Length = uint32((len(name) - 1) * 2)
	copy(unsafe.Slice((*uint16)(unsafe.Add(unsafe.Pointer(ri), off)), len(name)), name)
	r, _, e := procSetFileInfoByHandle.Call(uintptr(h), fileRenameInfoEx, uintptr(unsafe.Pointer(ri)), uintptr(len(buf)*8))
	if r == 0 {
		return e
	}
	return nil
}
