package recovery

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// Restore writes the files of a verified snapshot into dest, a directory
// that must not exist yet (PLAN 9.12). Nothing in a workspace is
// overwritten: the user compares and copies what they want. The files are
// written into a private temporary directory beside dest, which is renamed
// to dest only when every file was written and matched its hash; a failed
// restore leaves nothing at dest.
func (s *Store) Restore(m *Manifest, dest string) error {
	if err := m.validate(); err != nil {
		return err
	}
	if err := s.Verify(m); err != nil {
		return err
	}
	dest = filepath.Clean(dest)
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("%s already exists; restore writes only into a new directory", dest)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var rnd [4]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tmp := dest + ".restoring-" + hex.EncodeToString(rnd[:])
	if err := fsafe.Mkdir(tmp); err != nil {
		return err
	}
	if err := s.writeFiles(m, tmp); err != nil {
		os.RemoveAll(tmp)
		return err
	}
	// Rename refuses a non-empty directory; an empty one made meanwhile
	// would be replaced, which loses nothing.
	if _, err := os.Lstat(dest); err == nil {
		os.RemoveAll(tmp)
		return fmt.Errorf("%s appeared while restoring", dest)
	}
	if err := fsafe.RenameDir(tmp, dest); err != nil {
		os.RemoveAll(tmp)
		return err
	}
	return fsafe.SyncDir(filepath.Dir(dest))
}

func (s *Store) writeFiles(m *Manifest, root string) error {
	for _, e := range m.Files {
		// The manifest forbids an entry inside another, so no entry's
		// parent is a link written here; the parents are directories
		// this function made, in a directory only the user can reach.
		p := filepath.Join(root, filepath.FromSlash(e.Path))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		switch e.Type {
		case "symlink":
			if err := os.Symlink(e.Link, p); err != nil {
				return err
			}
		case "file":
			if err := s.writeFile(e, p); err != nil {
				return fmt.Errorf("%s: %w", e.Path, err)
			}
		default:
			return fmt.Errorf("%s: unknown entry type %q", e.Path, e.Type)
		}
	}
	return nil
}

func (s *Store) writeFile(e Entry, p string) error {
	r, err := s.OpenBlob(e.Blob)
	if err != nil {
		return err
	}
	defer r.Close()
	f, err := fsafe.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, os.FileMode(e.Mode&0o777))
	if err != nil {
		return err
	}
	n, err := io.Copy(f, r)
	if err == nil && n != e.Size {
		err = fmt.Errorf("%w: size %d, manifest says %d", ErrCorrupt, n, e.Size)
	}
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// Find returns the snapshot named id in the store, or nil.
func (s *Store) Find(id string) (*Info, error) {
	if !snapshotRe.MatchString(id) {
		return nil, fmt.Errorf("%q is not a snapshot id", id)
	}
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	var found *Info
	for i := range all {
		if all[i].ID == id {
			if found != nil {
				return nil, fmt.Errorf("snapshot id %s is ambiguous", id)
			}
			found = &all[i]
		}
	}
	return found, nil
}

// TrustedPrefix marks a Trusted repository's store among the stores
// AllStores returns: no workspace key has a colon.
const TrustedPrefix = "trusted:"

// AllStores is Stores with each Trusted repository's store added under
// TrustedPrefix and its key (D-075), so that a snapshot id is found
// whichever mode took it.
func AllStores(stateDir string) (map[string]*Store, error) {
	out, err := Stores(stateDir)
	if err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(filepath.Join(stateDir, "recovery-trusted"))
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]*Store{}
	}
	for _, e := range ents {
		if !e.IsDir() || !trustedKeyRe.MatchString(e.Name()) {
			continue
		}
		s, err := OpenTrusted(stateDir, e.Name())
		if err != nil {
			return nil, err
		}
		out[TrustedPrefix+e.Name()] = s
	}
	return out, nil
}

// TrustedStoreExists reports whether a Trusted repository has a store,
// without making one.
func TrustedStoreExists(stateDir, key string) bool {
	fi, err := os.Lstat(filepath.Join(stateDir, "recovery-trusted", key))
	return err == nil && fi.IsDir()
}

// Stores opens the recovery store of every workspace under stateDir that
// has one, by workspace name.
func Stores(stateDir string) (map[string]*Store, error) {
	ents, err := os.ReadDir(filepath.Join(stateDir, "recovery"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]*Store{}
	for _, e := range ents {
		if !e.IsDir() || !repoKeyRe.MatchString(e.Name()) || e.Name() == "." || strings.HasPrefix(e.Name(), "..") {
			continue
		}
		s, err := Open(stateDir, e.Name())
		if err != nil {
			return nil, err
		}
		out[e.Name()] = s
	}
	return out, nil
}
