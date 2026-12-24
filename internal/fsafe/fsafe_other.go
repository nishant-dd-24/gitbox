//go:build !windows

package fsafe

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// NonBlock makes OpenFile fail on a FIFO without a reader instead of
// waiting for one.
const NonBlock = syscall.O_NONBLOCK

// OpenFile is os.OpenFile that refuses a link as the last element of
// path. A file it makes gets perm.
func OpenFile(path string, flag int, perm fs.FileMode) (*os.File, error) {
	return os.OpenFile(path, flag|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, perm)
}

// Mkdir makes a folder that only the user can use.
func Mkdir(path string) error { return os.Mkdir(path, 0o700) }

// MkdirAll is Mkdir with the missing folders above it.
func MkdirAll(path string) error { return os.MkdirAll(path, 0o700) }

// Replace renames old to new, replacing new in one step.
func Replace(old, new string) error { return os.Rename(old, new) }

func info(fi fs.FileInfo, name string) (*Info, error) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: errors.New("its owner cannot be read")}
	}
	perm := fi.Mode().Perm()
	i := &Info{FileInfo: fi, Mine: int(st.Uid) == os.Getuid(), Owner: uid(int(st.Uid)), note: fmt.Sprintf("mode %o", perm)}
	if perm&0o055 != 0 {
		i.Others |= Read
	}
	if perm&0o022 != 0 {
		i.Others |= Write
	}
	return i, nil
}

func uid(n int) string { return "uid " + strconv.Itoa(n) }

// Me is the user running Gitbox, as Info.Owner names it.
func Me() string { return uid(os.Getuid()) }

// RenameDir renames a folder. new must not exist or, on Linux, be empty.
func RenameDir(old, new string) error { return os.Rename(old, new) }

// SyncDir waits until the names in a folder have reached the disk: new
// files, renames and deletions.
func SyncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// LinkOnTheWay reports whether a folder between root and root/rel is a
// link. It says nothing about rel's own last part, nor about root.
func LinkOnTheWay(root, rel string) (bool, error) {
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false, err
	}
	real, err := filepath.EvalSymlinks(filepath.Dir(filepath.Join(root, rel)))
	return err == nil && real != filepath.Join(base, filepath.Dir(rel)), nil
}

// DiskFull reports whether err says that the disk has no space left.
func DiskFull(err error) bool { return errors.Is(err, syscall.ENOSPC) }

// OverQuota reports whether err says that the user's share of the disk
// is used up.
func OverQuota(err error) bool { return errors.Is(err, syscall.EDQUOT) }

// Hint is advice that names a command of this system; Windows has other
// commands and gets none.
func Hint(s string) string { return s }

// Stat describes path, following links.
func Stat(path string) (*Info, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	return info(fi, path)
}

// Lstat describes path itself, a link included.
func Lstat(path string) (*Info, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	return info(fi, path)
}

// Fstat describes an open file.
func Fstat(f *os.File) (*Info, error) {
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return info(fi, f.Name())
}

// Lock waits for the exclusive lock on f; closing f ends it, and so does
// the end of the process.
func Lock(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX) }

// RLock waits for a shared lock on f.
func RLock(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_SH) }

// TryLock is Lock that returns ErrLocked instead of waiting.
func TryLock(f *os.File) error { return tryLock(f, syscall.LOCK_EX) }

// TryRLock is RLock that returns ErrLocked instead of waiting.
func TryRLock(f *os.File) error { return tryLock(f, syscall.LOCK_SH) }

func tryLock(f *os.File, how int) error {
	err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrLocked
	}
	return err
}

// Unlock closes f, which ends its lock.
func Unlock(f *os.File) error { return f.Close() }

// Free is nil when the file at path can be replaced or deleted, or is not
// there: here no program that has it open is in the way.
func Free(string) error { return nil }
