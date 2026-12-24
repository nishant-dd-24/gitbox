package recovery

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// folder is an open folder of a workspace. What is in it is opened from
// it, one name at a time and never through a link: a symbolic link, a
// junction or any other kind of redirection. Every open lets other
// programs go on reading, writing, renaming and deleting, so that a copy
// never gets in the way of the user's editor.
type folder syscall.Handle

const listFolder = winsys.FileReadData | winsys.FileExecute // list it and open what is in it

func openFolder(path string) (folder, error) {
	fail := func(err error) (folder, error) { return 0, &fs.PathError{Op: "open", Path: path, Err: err} }
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return fail(err)
	}
	h, err := syscall.CreateFile(name, listFolder|winsys.FileReadAttributes|winsys.Synchronize,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING,
		syscall.FILE_FLAG_OPEN_REPARSE_POINT|syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return fail(err)
	}
	if why := plainFolder(h); why != "" {
		syscall.CloseHandle(h)
		return fail(errors.New("not a plain folder"))
	}
	return folder(h), nil
}

func plainFolder(h syscall.Handle) string {
	s, err := winsys.Stat(h)
	switch {
	case err != nil:
		return "cannot be opened: " + errnoText(err)
	case s.Attributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0, s.Attributes&syscall.FILE_ATTRIBUTE_DIRECTORY == 0:
		return whyInsideLink
	}
	return ""
}

func (d folder) close() { syscall.CloseHandle(syscall.Handle(d)) }

// enter opens the folder name, or says why it cannot.
func (d folder) enter(name string) (folder, string) {
	h, err := winsys.OpenAt(syscall.Handle(d), name, listFolder)
	if err != nil {
		if isGone(err) {
			return 0, whyGone
		}
		return 0, "cannot be opened: " + errnoText(err)
	}
	if why := plainFolder(h); why != "" {
		syscall.CloseHandle(h)
		return 0, why
	}
	return folder(h), ""
}

// isGone: a file that was deleted while another program has it open
// stays until that program closes it, but nobody can open it any more.
func isGone(err error) bool {
	const errorDeletePending = syscall.Errno(303)
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ERROR_PATH_NOT_FOUND) || errors.Is(err, errorDeletePending)
}

// open opens the file name for reading, or says why it cannot; whyIsLink
// is for readLink. p is what the file is called in messages.
func (d folder) open(name, p string) (*os.File, string) {
	h, err := winsys.OpenAt(syscall.Handle(d), name, winsys.FileReadData)
	if err != nil {
		if isGone(err) {
			return nil, whyGone
		}
		return nil, "cannot be opened: " + errnoText(err)
	}
	s, err := winsys.Stat(h)
	switch {
	case err != nil:
		syscall.CloseHandle(h)
		return nil, whyNotRegular
	case s.Attributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0:
		syscall.CloseHandle(h)
		return nil, whyIsLink
	case s.Attributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0:
		syscall.CloseHandle(h)
		return nil, whyNotRegular
	}
	return os.NewFile(uintptr(h), p), ""
}

// readLink: a link is not kept. Git for Windows makes none unless it is
// told to, most accounts cannot make one, and what it leads to is not
// part of the project.
func (d folder) readLink(_, _ string) (*Entry, string) {
	return nil, "a link to another place; Gitbox keeps no links on Windows"
}

// stamp looks at name without reading it. ok is false when it is gone or
// cannot be looked at.
func (d folder) stamp(name string) (st stamp, gone, ok bool) {
	h, err := winsys.OpenAt(syscall.Handle(d), name, 0)
	if err != nil {
		return stamp{}, isGone(err), false
	}
	defer syscall.CloseHandle(h)
	s, err := winsys.Stat(h)
	if err != nil {
		return stamp{}, false, false
	}
	return stampFrom(s), false, true
}

// contentsOf reads f, at most limit bytes and one more, and closes it. As
// long as any program has a file open, however much it shares, others
// cannot put a new file in its place, which is how many editors save. So
// Gitbox lets go of it before the slow part, storing the copy.
func contentsOf(f *os.File, limit int64) (io.Reader, error) {
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(b), nil
}

// stampAfter: f is closed by then, and the name has to tell.
func stampAfter(*os.File) (st stamp, ok bool) { return stamp{}, false }

// stampOf is the stamp of an open file.
func stampOf(f *os.File) (stamp, error) {
	c, err := f.SyscallConn()
	if err != nil {
		return stamp{}, err
	}
	var s winsys.FileStat
	if cerr := c.Control(func(h uintptr) { s, err = winsys.Stat(syscall.Handle(h)) }); cerr != nil {
		return stamp{}, cerr
	}
	return stampFrom(s), err
}

func stampFrom(s winsys.FileStat) stamp {
	return stamp{volume: uint64(s.Volume), file: s.Index, size: s.Size, written: s.Written, changed: winsys.Time(s.Changed)}
}

// checkName refuses a name that Windows would read as something else.
// Such a file could be copied, but not restored where it was.
func checkName(c string) error {
	if why := winsys.NameTrouble(c); why != "" {
		return fmt.Errorf("%w: %q %s", errName, c, why)
	}
	return nil
}

// foldPath is p as Windows compares names: "Web.config" and "web.CONFIG"
// are the same file.
func foldPath(p string) string { return winsys.UpperName(p) }

// isDotGit is whether a name in a path is Git's own folder, under its
// short name too.
func isDotGit(name string) bool {
	return strings.EqualFold(name, ".git") || strings.EqualFold(name, "git~1")
}
