// Package runtimedir manages the per-session runtime directory: a 0700
// directory on a memory-backed filesystem that holds sockets, generated
// files and session metadata (SRS §8.4; DESIGN §6). Nothing in it may
// survive the session.
package runtimedir

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// checkPrivateDir verifies path is a real directory (not a symlink) owned
// by the caller with no group/other permissions.
func checkPrivateDir(path string) error {
	fi, err := fsafe.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", path)
	}
	if !fi.Mine {
		return fmt.Errorf("%s is not owned by %s", path, fsafe.Me())
	}
	if fi.Others != 0 {
		return fmt.Errorf("%s has %s%s", path, fi.Note(), fsafe.Hint("; want 0700"))
	}
	return nil
}

// ensurePrivateDir creates path with mode 0700 if missing and verifies it.
func ensurePrivateDir(path string) error {
	if err := fsafe.Mkdir(path); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return checkPrivateDir(path)
}

// Candidate describes one possible base location and why it was rejected.
type Candidate struct {
	Path   string
	Reason string // empty if usable
}

var sessionIDRe = regexp.MustCompile(`^[a-f0-9]{16}$`)

// ValidSessionID reports whether id has the expected form.
func ValidSessionID(id string) bool { return sessionIDRe.MatchString(id) }

// NewSessionID returns a random session id: 16 hex digits.
func NewSessionID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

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
	if err := fsafe.Mkdir(p); err != nil {
		return nil, err
	}
	if err := checkPrivateDir(p); err != nil {
		return nil, err
	}
	if err := checkMemory(p); err != nil {
		_ = os.RemoveAll(p)
		return nil, err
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
