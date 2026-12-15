// Package runtimedir manages the per-session runtime directory: a 0700
// directory on a memory-backed filesystem that holds sockets, generated
// files and session metadata (SRS §8.4; DESIGN §6). Nothing in it may
// survive the session.
package runtimedir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
)

const (
	tmpfsMagic = 0x01021994
	ramfsMagic = 0x858458f6
)

// shmParent and memoryBacked are replaced in tests.
var (
	shmParent    = "/dev/shm"
	memoryBacked = IsMemoryBacked
)

// IsMemoryBacked reports whether path lives on tmpfs or ramfs.
func IsMemoryBacked(path string) (bool, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return false, err
	}
	return st.Type == tmpfsMagic || st.Type == ramfsMagic, nil
}

// checkPrivateDir verifies path is a real directory (not a symlink) owned
// by the caller with no group/other permissions.
func checkPrivateDir(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", path)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%s is not owned by uid %d", path, os.Getuid())
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s has mode %o; want 0700", path, fi.Mode().Perm())
	}
	return nil
}

// ensurePrivateDir creates path with mode 0700 if missing and verifies it.
func ensurePrivateDir(path string) error {
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return checkPrivateDir(path)
}

// Candidate describes one possible base location and why it was rejected.
type Candidate struct {
	Path   string
	Reason string // empty if usable
}

// Base returns the base directory for session runtime dirs, creating it if
// needed. Order: $XDG_RUNTIME_DIR/gitbox, then /dev/shm/gitbox-<uid>. Each
// candidate must be memory-backed and private; otherwise Base fails closed.
// The returned candidates explain the choice.
func Base() (string, []Candidate, error) {
	var cands []Candidate
	try := func(parent, name string, parentMustBePrivate bool) (string, bool) {
		if parent == "" {
			return "", false
		}
		if parentMustBePrivate {
			if err := checkPrivateDir(parent); err != nil {
				cands = append(cands, Candidate{parent, err.Error()})
				return "", false
			}
		}
		mem, err := memoryBacked(parent)
		if err != nil {
			cands = append(cands, Candidate{parent, err.Error()})
			return "", false
		}
		if !mem {
			cands = append(cands, Candidate{parent, "not on tmpfs/ramfs"})
			return "", false
		}
		p := filepath.Join(parent, name)
		if err := ensurePrivateDir(p); err != nil {
			cands = append(cands, Candidate{p, err.Error()})
			return "", false
		}
		cands = append(cands, Candidate{p, ""})
		return p, true
	}
	if x := os.Getenv("XDG_RUNTIME_DIR"); x != "" && filepath.IsAbs(x) {
		if p, ok := try(x, "gitbox", true); ok {
			return p, cands, nil
		}
	} else {
		cands = append(cands, Candidate{"$XDG_RUNTIME_DIR", "not set"})
	}
	if p, ok := try(shmParent, "gitbox-"+strconv.Itoa(os.Getuid()), false); ok {
		return p, cands, nil
	}
	return "", cands, errors.New("no private memory-backed directory available for session state")
}

var sessionIDRe = regexp.MustCompile(`^[a-f0-9]{16}$`)

// ValidSessionID reports whether id has the expected form.
func ValidSessionID(id string) bool { return sessionIDRe.MatchString(id) }

// Dir is one session's runtime directory.
type Dir struct {
	Path string
}

// Create makes base/<id> (0700) and verifies it is memory-backed.
func Create(base, id string) (*Dir, error) {
	if !ValidSessionID(id) {
		return nil, fmt.Errorf("invalid session id %q", id)
	}
	if err := checkPrivateDir(base); err != nil {
		return nil, err
	}
	p := filepath.Join(base, id)
	if err := os.Mkdir(p, 0o700); err != nil {
		return nil, err
	}
	if err := checkPrivateDir(p); err != nil {
		return nil, err
	}
	if mem, err := IsMemoryBacked(p); err != nil || !mem {
		_ = os.RemoveAll(p)
		return nil, fmt.Errorf("%s is not memory-backed", p)
	}
	return &Dir{Path: p}, nil
}

// Join returns a path inside the directory.
func (d *Dir) Join(elem ...string) string {
	return filepath.Join(append([]string{d.Path}, elem...)...)
}

// Remove deletes the directory tree and verifies it is gone.
func (d *Dir) Remove() error {
	if d == nil || d.Path == "" {
		return nil
	}
	if err := os.RemoveAll(d.Path); err != nil {
		return err
	}
	if _, err := os.Lstat(d.Path); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("runtime dir %s still exists after removal", d.Path)
	}
	return nil
}

// List returns the session IDs present under base.
func List(base string) ([]string, error) {
	ents, err := os.ReadDir(base)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range ents {
		if e.IsDir() && ValidSessionID(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	return ids, nil
}
