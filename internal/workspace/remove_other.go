//go:build !windows

package workspace

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// removeTree deletes a workspace whose contents code in the sandbox
// wrote. That code can leave directories without write or search
// permission, which os.RemoveAll cannot enter (PLAN 7.4). On a permission
// error the tree's directories are made owner-accessible and the removal
// is tried once more. Directories are opened with O_NOFOLLOW and changed
// through the open descriptor, and symbolic links are never followed, so
// nothing outside the tree is touched. It runs under the workspace lock,
// when no session is using the tree.
// oPath is Linux's O_PATH (the same on amd64 and arm64); package syscall
// does not define it.
const oPath = 0o10000000

func removeTree(p string) error {
	err := os.RemoveAll(p)
	if err == nil || !errors.Is(err, fs.ErrPermission) {
		return err
	}
	if err := openUp(p); err != nil {
		return err
	}
	return os.RemoveAll(p)
}

func openUp(dir string) error {
	fd, err := syscall.Open(dir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.EACCES) {
		// No read permission on the directory itself: O_PATH needs none,
		// and fchmod through /proc/self/fd works on it.
		pfd, perr := syscall.Open(dir, oPath|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if perr != nil {
			return &fs.PathError{Op: "open", Path: dir, Err: perr}
		}
		err = os.Chmod("/proc/self/fd/"+strconv.Itoa(pfd), 0o700)
		syscall.Close(pfd)
		if err != nil {
			return err
		}
		fd, err = syscall.Open(dir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	}
	if err != nil {
		return &fs.PathError{Op: "open", Path: dir, Err: err}
	}
	f := os.NewFile(uintptr(fd), dir)
	defer f.Close()
	if err := syscall.Fchmod(fd, 0o700); err != nil {
		return &fs.PathError{Op: "chmod", Path: dir, Err: err}
	}
	entries, err := f.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Type()&fs.ModeType == fs.ModeDir {
			if err := openUp(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
