//go:build !windows

package recovery

import (
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const oPath = 0o10000000 // O_PATH; not in package syscall

// folder is an open folder of a workspace. What is in it is opened from
// it, one name at a time and never through a link.
type folder int

func openFolder(path string) (folder, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	return folder(fd), err
}

func (d folder) close() { syscall.Close(int(d)) }

// enter opens the folder name, or says why it cannot.
func (d folder) enter(name string) (folder, string) {
	fd, err := syscall.Openat(int(d), name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	switch {
	case err == nil:
		return folder(fd), ""
	case errors.Is(err, syscall.ENOENT):
		return -1, whyGone
	case errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR):
		return -1, whyInsideLink
	}
	return -1, "cannot be opened: " + errnoText(err)
}

// open opens the file name for reading, or says why it cannot; whyIsLink
// is for readLink. p is what the file is called in messages.
func (d folder) open(name, p string) (*os.File, string) {
	fd, err := syscall.Openat(int(d), name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC|syscall.O_NOCTTY, 0)
	switch {
	case err == nil:
		return os.NewFile(uintptr(fd), p), ""
	case errors.Is(err, syscall.ELOOP):
		return nil, whyIsLink
	case errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR):
		return nil, whyGone
	case errors.Is(err, syscall.ENXIO):
		return nil, whyNotRegular // a socket
	}
	return nil, "cannot be opened: " + errnoText(err)
}

// readLink returns the target of the link name as an entry for p.
func (d folder) readLink(name, p string) (*Entry, string) {
	lfd, err := syscall.Openat(int(d), name, oPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, whyGone
	}
	defer syscall.Close(lfd)
	var st syscall.Stat_t
	if err := syscall.Fstat(lfd, &st); err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFLNK {
		return nil, whyChanged
	}
	buf := make([]byte, maxPathBytes+1)
	empty := []byte{0}
	n, _, errno := syscall.Syscall6(syscall.SYS_READLINKAT, uintptr(lfd), uintptr(unsafe.Pointer(&empty[0])),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
	if errno != 0 {
		return nil, "cannot be read: " + errnoText(errno)
	}
	if int(n) > maxPathBytes || n == 0 {
		return nil, "link target too long"
	}
	target := string(buf[:n])
	if strings.ContainsRune(target, 0) {
		return nil, "link target is not text"
	}
	return &Entry{Path: p, Type: "symlink", Link: target}, ""
}

// stamp looks at name without reading it. ok is false when it is gone or
// cannot be looked at.
func (d folder) stamp(name string) (st stamp, gone, ok bool) {
	fd, err := syscall.Openat(int(d), name, oPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return stamp{}, errors.Is(err, syscall.ENOENT), false
	}
	defer syscall.Close(fd)
	var s syscall.Stat_t
	if err := syscall.Fstat(fd, &s); err != nil {
		return stamp{}, false, false
	}
	return stampFrom(&s), false, true
}

// contentsOf is where the contents of f are read from, at most limit
// bytes and one more.
func contentsOf(f *os.File, _ int64) (io.Reader, error) { return f, nil }

// stampAfter is the stamp of f once its contents were read; ok is false
// when it cannot be had, and then the name has to tell.
func stampAfter(f *os.File) (st stamp, ok bool) {
	st, err := stampOf(f)
	if err != nil {
		return stamp{}, true // the same as none
	}
	return st, true
}

// stampOf is the stamp of an open file.
func stampOf(f *os.File) (stamp, error) {
	fi, err := f.Stat()
	if err != nil {
		return stamp{}, err
	}
	s, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return stamp{}, errors.New("no file information")
	}
	return stampFrom(s), nil
}

func stampFrom(s *syscall.Stat_t) stamp {
	return stamp{volume: uint64(s.Dev), file: s.Ino, size: s.Size, written: time.Unix(s.Mtim.Unix()).UnixNano(), changed: time.Unix(s.Ctim.Unix())}
}

// checkName: Linux allows every name that a clean path can have.
func checkName(string) error { return nil }

// foldPath: names that differ are different files.
func foldPath(p string) string { return p }

// isDotGit is whether a name in a path is Git's own folder.
func isDotGit(name string) bool { return name == ".git" }
