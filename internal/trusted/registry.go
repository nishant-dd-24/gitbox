//go:build !windows

package trusted

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// The registry of native repositories opened in Trusted Mode (D-074):
// state/trusted.json, 0600. It never holds a credential.

// RegistryFile is the registry's name in the state directory.
const RegistryFile = "trusted.json"

// maxRegistryBytes bounds what is read back.
const maxRegistryBytes = 4 << 20

// Entry is what the registry knows of one repository.
type Entry struct {
	Path   string    `json:"path"`
	Dev    uint64    `json:"dev"`
	Ino    uint64    `json:"ino"`
	UID    int       `json:"uid"`
	GitHub string    `json:"github"` // OWNER/REPO, or "" for local only
	Opened time.Time `json:"opened"`
}

type registryFile struct {
	Repos []Entry `json:"repos"`
}

// Registry reads and writes the registry in a state directory.
type Registry struct{ StateDir string }

func (g Registry) path() string { return filepath.Join(g.StateDir, RegistryFile) }

// Change is why an open needs the user's confirmation.
type Change int

const (
	Same       Change = iota
	New               // never opened before
	Replaced          // the path now names another directory (device or inode)
	OriginMove        // origin names another GitHub repository, or none
)

// Lookup compares r and its GitHub repository with the registry.
func (g Registry) Lookup(r *Repo, github string) (Change, *Entry, error) {
	var out Change
	var found *Entry
	err := g.withLock(syscall.LOCK_SH, func() error {
		rf, err := g.load()
		if err != nil {
			return err
		}
		for i := range rf.Repos {
			e := rf.Repos[i]
			if e.Path != r.Path {
				continue
			}
			found = &e
			switch {
			case e.Dev != r.Dev || e.Ino != r.Ino || e.UID != os.Getuid():
				out = Replaced
			case e.GitHub != github:
				out = OriginMove
			default:
				out = Same
			}
			return nil
		}
		out = New
		return nil
	})
	return out, found, err
}

// Record stores r with the GitHub repository the user confirmed,
// replacing any entry for the same path.
func (g Registry) Record(r *Repo, github string, now time.Time) error {
	return g.withLock(syscall.LOCK_EX, func() error {
		rf, err := g.load()
		if err != nil {
			return err
		}
		keep := rf.Repos[:0]
		for _, e := range rf.Repos {
			if e.Path != r.Path {
				keep = append(keep, e)
			}
		}
		rf.Repos = append(keep, Entry{Path: r.Path, Dev: r.Dev, Ino: r.Ino, UID: os.Getuid(), GitHub: github, Opened: now.UTC()})
		return g.save(rf)
	})
}

// Entries returns the repositories Gitbox has opened in Trusted Mode,
// as the user confirmed them.
func (g Registry) Entries() ([]Entry, error) {
	var rf *registryFile
	err := g.withLock(syscall.LOCK_SH, func() (err error) {
		rf, err = g.load()
		return err
	})
	if err != nil {
		return nil, err
	}
	return rf.Repos, nil
}

// checkStateDir creates the state directory if needed, and makes sure
// that only the user can write in it or put another in its place.
func (g Registry) checkStateDir() error {
	err := ensurePrivateDir(g.StateDir)
	if err == nil {
		err = workspace.CheckAncestors(g.StateDir)
	}
	if err != nil {
		return fmt.Errorf("state directory: %w", err)
	}
	return nil
}

func (g Registry) withLock(how int, fn func() error) error {
	if err := g.checkStateDir(); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(g.StateDir, ".trusted.lock"), os.O_CREATE|os.O_RDWR|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		return err
	}
	return fn()
}

func (g Registry) load() (*registryFile, error) {
	f, err := os.OpenFile(g.path(), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return &registryFile{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", g.path(), err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !fi.Mode().IsRegular() || !ok || int(st.Uid) != os.Getuid() || fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s must be a regular file of yours that only you can read and write; Gitbox will not use it", g.path())
	}
	b, err := io.ReadAll(io.LimitReader(f, maxRegistryBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxRegistryBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", g.path(), maxRegistryBytes)
	}
	var rf registryFile
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rf); err != nil {
		return nil, fmt.Errorf("%s: %w", g.path(), err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%s: data after the registry", g.path())
	}
	return &rf, nil
}

func (g Registry) save(rf *registryFile) error {
	b, err := json.MarshalIndent(rf, "", "  ")
	if err != nil {
		return err
	}
	tmp := g.path() + ".tmp"
	os.Remove(tmp) // a leftover of an interrupted save; the lock is held
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, g.path())
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// Lock is Gitbox's own lock on one native repository, kept in the state
// directory and never in the repository (D-074).
type Lock struct{ f *os.File }

// ErrBusy means another Gitbox Trusted session has the repository open.
var ErrBusy = errors.New("another Gitbox Trusted session has this repository open")

// LockRepo takes Gitbox's lock on r without waiting.
func (g Registry) LockRepo(r *Repo) (*Lock, error) { return g.lock(r.Dev, r.Ino, r.Path) }

// LockEntry takes the lock a Trusted session of e's folder holds, without
// waiting, so that its recovery store can be tidied while no session
// writes to it.
func (g Registry) LockEntry(e Entry) (*Lock, error) { return g.lock(e.Dev, e.Ino, e.Path) }

func (g Registry) lock(dev, ino uint64, path string) (*Lock, error) {
	dir := filepath.Join(g.StateDir, "trusted-locks")
	if err := g.checkStateDir(); err != nil {
		return nil, err
	}
	if err := ensurePrivateDir(dir); err != nil {
		return nil, fmt.Errorf("lock directory: %w", err)
	}
	name := strconv.FormatUint(dev, 10) + "-" + strconv.FormatUint(ino, 10) + ".lock"
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_RDWR|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%s: %w", path, ErrBusy)
		}
		return nil, err
	}
	return &Lock{f: f}, nil
}

// Release gives the lock up. An exit of any kind releases it too.
func (l *Lock) Release() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

// ensurePrivateDir creates dir 0700 if needed and checks it is a real
// directory of the user's that nobody else can write.
func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	switch {
	case fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir():
		return fmt.Errorf("%s is not a directory", dir)
	case !ok || int(st.Uid) != os.Getuid():
		return fmt.Errorf("%s belongs to another user", dir)
	case fi.Mode().Perm()&0o022 != 0:
		return fmt.Errorf("%s is writable by others (mode %o)", dir, fi.Mode().Perm())
	}
	return nil
}
