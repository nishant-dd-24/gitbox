package fsafe

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// NonBlock has no meaning here: opening a file does not wait for another
// program.
const NonBlock = 0

var errLink = errors.New("it is a link or another kind of redirection, which Gitbox does not follow")

const shareAll = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE

// OpenFile is os.OpenFile that refuses a link or junction as path. A file
// it makes with a perm that gives others nothing is private, whatever its
// folder allows.
func OpenFile(path string, flag int, perm fs.FileMode) (*os.File, error) {
	fail := func(err error) (*os.File, error) {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return fail(err)
	}
	var access uint32
	switch flag & (os.O_RDONLY | os.O_WRONLY | os.O_RDWR) {
	case os.O_RDONLY:
		access = syscall.GENERIC_READ
	case os.O_WRONLY:
		access = syscall.GENERIC_WRITE
	case os.O_RDWR:
		access = syscall.GENERIC_READ | syscall.GENERIC_WRITE
	}
	if flag&os.O_APPEND != 0 {
		// Without FILE_WRITE_DATA every write goes to the end.
		access &^= syscall.GENERIC_WRITE
		// A lock takes a handle that may read or write anywhere.
		access |= winsys.FileReadData | winsys.FileAppendData | winsys.FileWriteAttribute | winsys.FileWriteEA | winsys.ReadControl | winsys.Synchronize
		if flag&os.O_TRUNC != 0 {
			return fail(syscall.EINVAL)
		}
	}
	how := uint32(syscall.OPEN_EXISTING)
	var sa *syscall.SecurityAttributes
	if flag&os.O_CREATE != 0 {
		how = syscall.OPEN_ALWAYS
		if flag&os.O_EXCL != 0 {
			how = syscall.CREATE_NEW
		}
		if perm&0o077 == 0 {
			var release func()
			if sa, release, err = winsys.PrivateAttributes(); err != nil {
				return fail(err)
			}
			defer release()
		}
	}
	h, err := syscall.CreateFile(name, access, shareAll, sa, how, syscall.FILE_ATTRIBUTE_NORMAL|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fail(err)
	}
	if err := notALink(h); err != nil {
		syscall.CloseHandle(h)
		return fail(err)
	}
	f := os.NewFile(uintptr(h), path)
	if flag&os.O_TRUNC != 0 {
		// Only now is it sure that this is the file itself.
		if err := f.Truncate(0); err != nil {
			f.Close()
			return nil, err
		}
	}
	return f, nil
}

func notALink(h syscall.Handle) error {
	if t, err := syscall.GetFileType(h); err != nil {
		return err
	} else if t != syscall.FILE_TYPE_DISK {
		return nil // a device: the caller's check for a regular file refuses it
	}
	var d syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &d); err != nil {
		return err
	}
	if d.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errLink
	}
	return nil
}

// Mkdir makes a folder that only the user, the system and administrators
// can use, whatever the folder above it allows.
func Mkdir(path string) error {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return &fs.PathError{Op: "mkdir", Path: path, Err: err}
	}
	sa, release, err := winsys.PrivateAttributes()
	if err != nil {
		return &fs.PathError{Op: "mkdir", Path: path, Err: err}
	}
	defer release()
	if err := syscall.CreateDirectory(name, sa); err != nil {
		return &fs.PathError{Op: "mkdir", Path: path, Err: err}
	}
	return nil
}

// MkdirAll is Mkdir with the missing folders above it.
func MkdirAll(path string) error {
	path = filepath.Clean(path)
	if fi, err := os.Stat(path); err == nil {
		if fi.IsDir() {
			return nil
		}
		return &fs.PathError{Op: "mkdir", Path: path, Err: syscall.ENOTDIR}
	}
	if up := filepath.Dir(path); up != path {
		if err := MkdirAll(up); err != nil {
			return err
		}
	}
	err := Mkdir(path)
	if err != nil {
		// Another program may have made it at the same moment.
		if fi, e := os.Lstat(path); e == nil && fi.IsDir() {
			return nil
		}
	}
	return err
}

// Replace renames old to new, replacing new in one step, also while
// another program has new open.
func Replace(old, new string) error {
	fail := func(err error) error { return &os.LinkError{Op: "rename", Old: old, New: new, Err: err} }
	to, err := filepath.Abs(new)
	if err != nil {
		return fail(err)
	}
	name, err := syscall.UTF16PtrFromString(old)
	if err != nil {
		return fail(err)
	}
	h, err := syscall.CreateFile(name, winsys.Delete|winsys.FileReadAttributes|winsys.Synchronize, shareAll, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT|syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return fail(err)
	}
	err = winsys.Rename(h, to)
	syscall.CloseHandle(h)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, winsys.ErrorInvalidParam), errors.Is(err, winsys.ErrorInvalidFunc), errors.Is(err, winsys.ErrorNotSupported):
		// A file system other than NTFS.
		return os.Rename(old, new)
	}
	return fail(err)
}

// Rights by which somebody could read, or change, a file or folder.
const (
	readRights  = winsys.FileReadData | winsys.FileExecute | syscall.GENERIC_READ | winsys.GenericExecute | winsys.GenericAll
	writeRights = winsys.FileWriteData | winsys.FileAppendData | winsys.FileWriteEA | winsys.FileDeleteChild | winsys.FileWriteAttribute |
		winsys.Delete | winsys.WriteDAC | winsys.WriteOwner | syscall.GENERIC_WRITE | winsys.GenericAll
	// Rights by which somebody could put another folder in the place of
	// one, or of what is in it. Making new entries is not among them: at
	// the top of a drive Windows lets every user do that.
	moveRights = winsys.FileDeleteChild | winsys.FileWriteAttribute | winsys.Delete | winsys.WriteDAC | winsys.WriteOwner |
		syscall.GENERIC_WRITE | winsys.GenericAll
)

// trusted are the accounts that can do anything on the computer already.
var trusted = map[string]bool{
	"S-1-5-18":     true, // the system
	"S-1-5-32-544": true, // administrators
	"S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464": true, // Windows' own installer
}

// ownerRights and creator name the owner, who is looked at separately.
const (
	ownerRights = "S-1-3-4"
	creator     = "S-1-3-0"
)

// others lists the accounts, apart from me and the trusted ones, that
// have one of the rights in mask.
func others(s *winsys.Security, me string, mask uint32) []string {
	if s.Open {
		return []string{"everybody"}
	}
	var out []string
	seen := map[string]bool{}
	for _, g := range s.Grants {
		if g.Mask&mask == 0 || g.SID == me || g.SID == ownerRights || g.SID == creator || trusted[g.SID] || seen[g.SID] {
			continue
		}
		seen[g.SID] = true
		out = append(out, winsys.AccountName(g.SID))
	}
	return out
}

func info(f *os.File, fi fs.FileInfo) (*Info, error) {
	me, err := winsys.UserSID()
	if err != nil {
		return nil, err
	}
	c, err := f.SyscallConn()
	if err != nil {
		return nil, err
	}
	var s *winsys.Security
	if cerr := c.Control(func(h uintptr) { s, err = winsys.FileSecurity(syscall.Handle(h)) }); cerr != nil {
		return nil, cerr
	}
	if err != nil {
		return nil, &fs.PathError{Op: "stat", Path: f.Name(), Err: err}
	}
	// What an elevated program of the user makes belongs to the
	// administrators, who could take over any file.
	i := &Info{FileInfo: fi, Mine: s.Owner == me || trusted[s.Owner], Owner: winsys.AccountName(s.Owner)}
	r, w := others(s, me, readRights), others(s, me, writeRights)
	if len(r) > 0 {
		i.Others |= Read
	}
	if len(w) > 0 {
		i.Others |= Write
	}
	switch {
	case len(w) > 0:
		i.note = "write access for " + strings.Join(w, ", ")
	case len(r) > 0:
		i.note = "read access for " + strings.Join(r, ", ")
	default:
		i.note = "no access for others"
	}
	return i, nil
}

// Me is the user running Gitbox, as Info.Owner names it.
func Me() string {
	me, err := winsys.UserSID()
	if err != nil {
		return "you"
	}
	return winsys.AccountName(me)
}

// renameWait is how long RenameDir goes on trying.
const renameWait = 5 * time.Second

// RenameDir renames a folder; new must not exist. Windows refuses while
// any program has a file in it open, and virus scanners open every new
// file for a moment, so it tries for a while.
func RenameDir(old, new string) error {
	pause := 5 * time.Millisecond
	for end := time.Now().Add(renameWait); ; {
		err := os.Rename(old, new)
		busy := errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, winsys.ErrorSharingViolation)
		if err == nil || !busy || !time.Now().Before(end) {
			return err
		}
		if _, e := os.Lstat(new); e == nil {
			return err // something is there: waiting does not help
		}
		time.Sleep(pause)
		pause = min(2*pause, 200*time.Millisecond)
	}
}

// SyncDir waits until the names in a folder have reached the disk: new
// files, renames and deletions.
func SyncDir(path string) error {
	fail := func(err error) error { return &fs.PathError{Op: "sync", Path: path, Err: err} }
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return fail(err)
	}
	// Flushing takes a handle that may write, which for a folder means
	// making files in it.
	h, err := syscall.CreateFile(name, winsys.FileWriteData|winsys.FileAppendData|winsys.Synchronize, shareAll, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fail(err)
	}
	defer syscall.CloseHandle(h)
	if err := syscall.FlushFileBuffers(h); err != nil {
		return fail(err)
	}
	return nil
}

// LinkOnTheWay reports whether a folder between root and root/rel is a
// link of any kind. It says nothing about rel's own last part, nor about
// root. filepath.EvalSymlinks does not see junctions, which every account
// can make.
func LinkOnTheWay(root, rel string) (bool, error) {
	at := root
	parts := strings.Split(filepath.Clean(filepath.FromSlash(rel)), `\`)
	for _, part := range parts[:len(parts)-1] {
		at = filepath.Join(at, part)
		fi, err := os.Lstat(at)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
		if !ok || d.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return true, nil
		}
	}
	return false, nil
}

// DiskFull reports whether err says that the disk has no space left.
func DiskFull(err error) bool {
	return errors.Is(err, winsys.ErrorDiskFull) || errors.Is(err, winsys.ErrorHandleDiskFull)
}

// OverQuota reports whether err says that the user's share of the disk
// is used up.
func OverQuota(err error) bool {
	return errors.Is(err, winsys.ErrorNotEnoughQuota) || errors.Is(err, winsys.ErrorDiskQuotaExceeded)
}

// Hint is advice that names a command of this system; Windows has other
// commands and gets none.
func Hint(string) string { return "" }

// look opens path only to describe it.
func look(path string, flags uint32) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err == nil {
		var h syscall.Handle
		h, err = syscall.CreateFile(name, winsys.ReadControl|winsys.FileReadAttributes, shareAll, nil,
			syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS|flags, 0)
		if err == nil {
			return os.NewFile(uintptr(h), path), nil
		}
	}
	return nil, &fs.PathError{Op: "stat", Path: path, Err: err}
}

// Stat describes path, following links.
func Stat(path string) (*Info, error) { return stat(path, 0) }

// Lstat describes path itself, a link included.
func Lstat(path string) (*Info, error) { return stat(path, syscall.FILE_FLAG_OPEN_REPARSE_POINT) }

func stat(path string, flags uint32) (*Info, error) {
	f, err := look(path, flags)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Fstat(f)
}

// Fstat describes an open file.
func Fstat(f *os.File) (*Info, error) {
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return info(f, fi)
}

// Movable lists the accounts that could move the folder path, or what is
// in it, aside and put something else there. A junction on the way is
// refused: Go's path functions do not resolve it.
func Movable(path string) ([]string, error) {
	f, err := look(path, syscall.FILE_FLAG_OPEN_REPARSE_POINT)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() && fi.Mode()&fs.ModeSymlink == 0 {
		return nil, fmt.Errorf("%s is not a plain folder", path)
	}
	me, err := winsys.UserSID()
	if err != nil {
		return nil, err
	}
	s, err := winsys.FileSecurity(syscall.Handle(f.Fd()))
	if err != nil {
		return nil, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	who := others(s, me, moveRights)
	if s.Owner != me && !trusted[s.Owner] {
		who = append([]string{winsys.AccountName(s.Owner)}, who...)
	}
	return who, nil
}

func lock(f *os.File, exclusive, wait bool) error {
	c, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var busy bool
	if cerr := c.Control(func(h uintptr) { busy, err = winsys.LockFile(syscall.Handle(h), exclusive, wait) }); cerr != nil {
		return cerr
	}
	if busy {
		return ErrLocked
	}
	return err
}

// Lock waits for the exclusive lock on f; Unlock ends it, and so does the
// end of the process.
func Lock(f *os.File) error { return lock(f, true, true) }

// RLock waits for a shared lock on f.
func RLock(f *os.File) error { return lock(f, false, true) }

// TryLock is Lock that returns ErrLocked instead of waiting.
func TryLock(f *os.File) error { return lock(f, true, false) }

// TryRLock is RLock that returns ErrLocked instead of waiting.
func TryRLock(f *os.File) error { return lock(f, false, false) }

// Unlock ends the lock on f and closes it.
func Unlock(f *os.File) error {
	if c, err := f.SyscallConn(); err == nil {
		c.Control(func(h uintptr) { winsys.UnlockFile(syscall.Handle(h)) })
	}
	return f.Close()
}

// Free is nil when the file at path can be replaced or deleted, or is not
// there. Otherwise a program has it open that does not allow it, and the
// error says so.
func Free(path string) error {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := syscall.CreateFile(p, winsys.Delete, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT|syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ERROR_PATH_NOT_FOUND) {
		return nil
	}
	if err != nil {
		return &fs.PathError{Op: "replace", Path: path, Err: err}
	}
	return syscall.CloseHandle(h)
}
