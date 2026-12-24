// Package fsafe holds the checks Gitbox makes on its own files and
// folders before it trusts them: that a path is not a link, that the file
// belongs to the user, that no other account can read or change it, that
// one Gitbox at a time writes it. Linux and Windows answer these
// questions differently; the packages that ask them do not have to know.
package fsafe

import (
	"errors"
	"io/fs"
)

// Access is what accounts other than the owner may do. On Windows,
// administrators and the system itself are not counted: like root, they
// can always do everything.
type Access uint8

const (
	Read  Access = 1 << iota // read it, or list or enter a folder
	Write                    // change or remove it, or change its rights
)

// Info describes a file or folder.
type Info struct {
	fs.FileInfo
	Mine   bool   // it belongs to the user running Gitbox
	Owner  string // whom it belongs to, for messages
	Others Access
	note   string
}

// Note is what others may do, for messages: "mode 644" on Linux, the
// accounts on Windows.
func (i *Info) Note() string { return i.note }

// ErrLocked is returned by TryLock when another process holds the lock.
var ErrLocked = errors.New("locked by another process")
