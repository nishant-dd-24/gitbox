package recovery

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"syscall"
)

// Change kinds, as `gitbox recover diff` shows them.
const (
	Same     = "same"
	Changed  = "changed" // contents differ
	ModeOnly = "mode"    // same contents, other permission bits
	TypeDiff = "type"    // a file on one side, a link on the other
	Missing  = "missing" // in the snapshot, not on the other side
	Added    = "added"   // not in the snapshot, on the other side (snapshot against snapshot only)
	Unknown  = "unknown" // could not be read; Detail says why
)

// Change is the state of one path between a snapshot and something else.
type Change struct {
	Path   string
	Kind   string
	Detail string
	A, B   *Entry // either may be nil
}

// CompareSnapshots compares two snapshots path by path. a is the older
// side: Missing means in a and not in b, Added the reverse.
func CompareSnapshots(a, b *Manifest) []Change {
	in := map[string]*Entry{}
	for i := range b.Files {
		in[b.Files[i].Path] = &b.Files[i]
	}
	var out []Change
	seen := map[string]bool{}
	for i := range a.Files {
		ea := &a.Files[i]
		seen[ea.Path] = true
		out = append(out, classify(ea, in[ea.Path], ""))
	}
	for i := range b.Files {
		if eb := &b.Files[i]; !seen[eb.Path] {
			out = append(out, Change{Path: eb.Path, Kind: Added, B: eb})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func classify(a, b *Entry, why string) Change {
	c := Change{A: a, B: b}
	if a != nil {
		c.Path = a.Path
	} else {
		c.Path = b.Path
	}
	switch {
	case b == nil && why != "" && why != "gone":
		c.Kind, c.Detail = Unknown, why
	case b == nil:
		c.Kind = Missing
	case a.Type != b.Type:
		c.Kind = TypeDiff
	case a.Type == "symlink" && a.Link != b.Link:
		c.Kind = Changed
	case a.Type == "file" && a.Blob != b.Blob:
		c.Kind = Changed
	case a.Type == "file" && a.Mode != b.Mode:
		c.Kind, c.Detail = ModeOnly, fmt.Sprintf("%04o -> %04o", a.Mode, b.Mode)
	default:
		c.Kind = Same
	}
	return c
}

// CompareWorkspace compares a snapshot with the workspace as it is now,
// for each file in the snapshot. Files created in the workspace since are
// not listed: knowing which of them Git would keep needs Git, which never
// runs on the host (D-022). The workspace is read the way Capture reads
// it: one directory at a time, never through a symbolic link, and only
// regular files and links. Nothing is stored.
func CompareWorkspace(m *Manifest, workspace string) ([]Change, error) {
	root, err := syscall.Open(workspace, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("workspace %s: %w", workspace, err)
	}
	defer syscall.Close(root)
	out := make([]Change, 0, len(m.Files))
	for i := range m.Files {
		e := &m.Files[i]
		cur, why := statWorkspace(root, e.Path)
		out = append(out, classify(e, cur, why))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// statWorkspace describes p in the workspace as an Entry whose Blob is
// the SHA-256 of its contents (computed, not stored), or says why it
// cannot ("gone" when it does not exist).
func statWorkspace(root int, p string) (*Entry, string) {
	f, link, why := openWorkspace(root, p)
	if why != "" {
		return nil, why
	}
	if link != nil {
		return link, ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, "cannot be read: " + errnoText(err)
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return nil, "cannot be read: " + errnoText(err)
	}
	return &Entry{Path: p, Type: "file", Mode: uint32(fi.Mode().Perm()), Size: n, Blob: hex.EncodeToString(h.Sum(nil))}, ""
}

// openWorkspace opens p for reading if it is a regular file, or returns
// its Entry if it is a link.
func openWorkspace(root int, p string) (*os.File, *Entry, string) {
	if err := ValidPath(p); err != nil {
		return nil, nil, "not a valid path"
	}
	dir, name := path.Split(p)
	dfd, why := openDir(root, strings.TrimSuffix(dir, "/"))
	if why != "" {
		return nil, nil, why
	}
	if dfd != root {
		defer syscall.Close(dfd)
	}
	fd, err := syscall.Openat(dfd, name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC|syscall.O_NOCTTY, 0)
	switch {
	case errors.Is(err, syscall.ELOOP):
		e, why, _ := readLink(dfd, p, name)
		return nil, e, why
	case errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR):
		return nil, nil, "gone"
	case errors.Is(err, syscall.ENXIO):
		return nil, nil, "not a regular file"
	case err != nil:
		return nil, nil, "cannot be opened: " + errnoText(err)
	}
	f := os.NewFile(uintptr(fd), p)
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, nil, "not a regular file"
	}
	return f, nil, ""
}

// ReadWorkspaceFile reads at most limit bytes of the regular file p in
// workspace, the same safe way. ok is false if it is longer than limit.
func ReadWorkspaceFile(workspace, p string, limit int64) (data []byte, ok bool, err error) {
	root, err := syscall.Open(workspace, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, false, fmt.Errorf("workspace %s: %w", workspace, err)
	}
	defer syscall.Close(root)
	f, link, why := openWorkspace(root, p)
	if why != "" || link != nil {
		if link != nil {
			why = "a symbolic link"
		}
		return nil, false, fmt.Errorf("%s: %s", p, why)
	}
	defer f.Close()
	return readLimited(f, limit)
}

// ReadBlob reads at most limit bytes of a file entry's contents, checked
// against its hash when read whole.
func (s *Store) ReadBlob(e *Entry, limit int64) (data []byte, ok bool, err error) {
	if e == nil || e.Type != "file" {
		return nil, false, errors.New("not a file")
	}
	if e.Size > limit {
		return nil, false, nil
	}
	r, err := s.OpenBlob(e.Blob)
	if err != nil {
		return nil, false, err
	}
	defer r.Close()
	return readLimited(r, limit)
}

func readLimited(r io.Reader, limit int64) ([]byte, bool, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(b)) > limit {
		return nil, false, nil
	}
	return b, true, nil
}
