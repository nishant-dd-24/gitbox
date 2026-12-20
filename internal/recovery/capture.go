package recovery

import (
	"errors"
	"fmt"
	"os"
	"path"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// Capture limits (PLAN 9.6). A file over MaxFileBytes, or one that would
// take the snapshot over MaxSnapshotBytes, is skipped and listed with the
// reason, never dropped silently.
const (
	DefaultMaxFileBytes     = 10 << 20
	DefaultMaxSnapshotBytes = 200 << 20
	maxListEntries          = maxEntries
)

const oPath = 0o10000000 // O_PATH; not in package syscall

// CaptureOptions bound a capture. Zero values select the defaults.
type CaptureOptions struct {
	MaxFileBytes     int64
	MaxSnapshotBytes int64
	// Recheck copies a file again, up to three times in all, when its
	// size, modification time or inode changed while it was copied, and
	// lists the files that never held still in Manifest.Changing (D-075:
	// in Trusted Mode the user's own tools may write at any moment). A
	// file written just before its copy is looked at once more when it
	// has had a moment to settle: a program that empties a file and then
	// writes it leaves a file that holds still, empty, in between.
	Recheck bool
}

// afterCopy, in tests, runs after each file's contents were copied.
var afterCopy func(p string)

// copyAttempts is how many times Recheck copies a changing file.
const copyAttempts = 3

// settleTime is how long a file must have been left alone for its copy to
// count as finished work, and so at most how long each of the last looks
// of Recheck waits. Tests replace it and the wait.
var (
	settleTime = 250 * time.Millisecond
	settleWait = time.Sleep
)

// Capture copies the listed files from the workspace directory into the
// store and returns a manifest for them, not yet committed. The list comes
// from inside a sandbox (D-022) and is untrusted: every path is checked,
// and every file is opened one component at a time from a descriptor of
// the workspace without following a symbolic link, so nothing outside the
// workspace can be read whatever the sandbox wrote. Links are recorded as
// data; anything that is neither a regular file nor a link is skipped.
func Capture(s *Store, workspace string, list []string, o CaptureOptions) (*Manifest, error) {
	if o.MaxFileBytes <= 0 {
		o.MaxFileBytes = DefaultMaxFileBytes
	}
	if o.MaxSnapshotBytes <= 0 {
		o.MaxSnapshotBytes = DefaultMaxSnapshotBytes
	}
	if len(list) > maxListEntries {
		return nil, fmt.Errorf("recovery: the file list has more than %d entries", maxListEntries)
	}
	root, err := syscall.Open(workspace, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("recovery: workspace: %w", err)
	}
	defer syscall.Close(root)

	paths := append([]string(nil), list...)
	sort.Strings(paths)
	m := &Manifest{}
	var total int64
	var fresh []freshCopy // files written just before they were copied
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[p] {
			continue
		}
		seen[p] = true
		if err := ValidPath(p); err != nil {
			m.Skipped = append(m.Skipped, Skipped{Path: printable(p), Reason: "not a path inside the workspace"})
			continue
		}
		var e *Entry
		var why string
		var st syscall.Stat_t
		moving := false
		for try := 1; ; try++ {
			var changed bool
			e, why, changed, err = captureOne(s, root, p, o.MaxFileBytes, o.MaxSnapshotBytes-total, &st)
			if err != nil {
				return nil, err // the store failed; the snapshot cannot be trusted
			}
			if !o.Recheck || !changed || why != "" {
				break
			}
			if try == copyAttempts {
				m.Changing = append(m.Changing, p)
				moving = true
				break
			}
		}
		if why != "" {
			if why != "gone" {
				m.Skipped = append(m.Skipped, Skipped{Path: p, Reason: why})
			}
			continue
		}
		e.Sensitive = Sensitive(p)
		total += e.Size
		m.Files = append(m.Files, *e)
		if o.Recheck && !moving && e.Type == "file" && isFresh(&st) {
			fresh = append(fresh, freshCopy{len(m.Files) - 1, st})
		}
	}
	if err := settle(s, root, m, fresh, o, total); err != nil {
		return nil, err
	}
	// Drop entries that would sit inside another (a file replaced by a
	// directory while the list was made); the manifest forbids them.
	m.Files = dropNested(m.Files, &m.Skipped)
	return m, nil
}

// freshCopy is a file of the manifest that was written so shortly before
// its copy that its writer may not have been done.
type freshCopy struct {
	at int            // index in Manifest.Files
	st syscall.Stat_t // the file as it was copied
}

// isFresh is whether the file changed within settleTime before now. The
// change time is used, which no program can set.
func isFresh(st *syscall.Stat_t) bool {
	age := time.Since(time.Unix(st.Ctim.Unix()))
	return age < settleTime && age > -settleTime
}

// settle looks at the fresh files again once they have had time to settle
// and copies those that changed. It waits at most copyAttempts times for
// all of them together; what still moves then is kept as last copied and
// listed in m.Changing.
func settle(s *Store, root int, m *Manifest, fresh []freshCopy, o CaptureOptions, total int64) error {
	for try := 1; len(fresh) > 0; try++ {
		settleWait(settleTime)
		var again []freshCopy
		for _, f := range fresh {
			e := &m.Files[f.at]
			same, gone := unchanged(root, e.Path, &f.st)
			if same || gone {
				continue // gone: what was last there is in the copy
			}
			if try > copyAttempts-1 {
				m.Changing = append(m.Changing, e.Path)
				continue
			}
			var st syscall.Stat_t
			n, why, changed, err := captureOne(s, root, e.Path, o.MaxFileBytes, o.MaxSnapshotBytes-total+e.Size, &st)
			switch {
			case err != nil:
				return err
			case why == "gone":
				continue
			case why != "":
				// It cannot be copied any more; the earlier copy may be
				// half written, so it is not called complete.
				m.Changing = append(m.Changing, e.Path)
				continue
			}
			total += n.Size - e.Size
			n.Sensitive = e.Sensitive
			*e = *n
			if n.Type == "file" && (changed || isFresh(&st)) {
				if changed {
					st = syscall.Stat_t{} // never the same: look again
				}
				again = append(again, freshCopy{f.at, st})
			}
		}
		fresh = again
	}
	return nil
}

// unchanged is whether p is still the file st describes, untouched since,
// or is gone.
func unchanged(root int, p string, st *syscall.Stat_t) (same, gone bool) {
	dir, name := path.Split(p)
	dfd, why := openDir(root, strings.TrimSuffix(dir, "/"))
	if why != "" {
		return false, why == "gone"
	}
	if dfd != root {
		defer syscall.Close(dfd)
	}
	fd, err := syscall.Openat(dfd, name, oPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return false, errors.Is(err, syscall.ENOENT)
	}
	defer syscall.Close(fd)
	var now syscall.Stat_t
	if err := syscall.Fstat(fd, &now); err != nil {
		return false, false
	}
	return now.Ino == st.Ino && now.Dev == st.Dev && now.Size == st.Size && now.Mtim == st.Mtim, false
}

// captureOne returns the entry for p, or why it was skipped ("gone" for a
// file that no longer exists, which is not worth reporting). err is a
// failure of the store. at receives what a regular file was like when its
// copy began.
func captureOne(s *Store, root int, p string, maxFile, budget int64, at *syscall.Stat_t) (*Entry, string, bool, error) {
	dir, name := path.Split(p)
	dfd, why := openDir(root, strings.TrimSuffix(dir, "/"))
	if why != "" {
		return nil, why, false, nil
	}
	if dfd != root {
		defer syscall.Close(dfd)
	}
	fd, err := syscall.Openat(dfd, name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC|syscall.O_NOCTTY, 0)
	switch {
	case errors.Is(err, syscall.ELOOP):
		e, why, err := readLink(dfd, p, name)
		return e, why, false, err
	case errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR):
		return nil, "gone", false, nil
	case errors.Is(err, syscall.ENXIO):
		return nil, "not a regular file", false, nil // a socket
	case err != nil:
		return nil, "cannot be opened: " + errnoText(err), false, nil
	}
	f := os.NewFile(uintptr(fd), p)
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, "cannot be read: " + errnoText(err), false, nil
	}
	if !fi.Mode().IsRegular() {
		return nil, "not a regular file", false, nil
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		*at = *st
	}
	switch {
	case fi.Size() > maxFile:
		return nil, fmt.Sprintf("larger than %d MiB", maxFile>>20), false, nil
	case fi.Size() > budget:
		return nil, "the snapshot size limit was reached", false, nil
	}
	// The file can grow while it is read; never past the smaller limit.
	limit := maxFile
	if budget < limit {
		limit = budget
	}
	h, n, err := s.PutBlob(f, limit)
	if err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) && pe.Op == "read" {
			return nil, "cannot be read: " + errnoText(pe.Err), false, nil
		}
		if errors.Is(err, ErrTooLarge) {
			return nil, "grew past the size limit while it was copied", false, nil
		}
		return nil, "", false, fmt.Errorf("recovery: storing %s: %w", p, err)
	}
	if afterCopy != nil {
		afterCopy(p)
	}
	return &Entry{Path: p, Type: "file", Mode: uint32(fi.Mode().Perm()), Size: n, Blob: h}, "", changedSince(f, dfd, name, fi, n), nil
}

// changedSince reports whether the file changed while it was copied: its
// size or modification time now differ from before, fewer or more bytes
// were read than it had, or the name now leads to another file.
func changedSince(f *os.File, dfd int, name string, before os.FileInfo, read int64) bool {
	after, err := f.Stat()
	if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) || read != before.Size() {
		return true
	}
	nfd, err := syscall.Openat(dfd, name, oPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return true
	}
	defer syscall.Close(nfd)
	var st syscall.Stat_t
	if err := syscall.Fstat(nfd, &st); err != nil {
		return true
	}
	b, ok := before.Sys().(*syscall.Stat_t)
	return !ok || st.Ino != b.Ino || st.Dev != b.Dev
}

// openDir walks dir (slash-separated, "" for the root) from root, one
// component at a time, refusing links.
func openDir(root int, dir string) (int, string) {
	if dir == "" {
		return root, ""
	}
	fd := root
	for _, c := range strings.Split(dir, "/") {
		next, err := syscall.Openat(fd, c, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if fd != root {
			syscall.Close(fd)
		}
		if err != nil {
			if errors.Is(err, syscall.ENOENT) {
				return -1, "gone"
			}
			if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
				return -1, "inside a symbolic link or a file"
			}
			return -1, "cannot be opened: " + errnoText(err)
		}
		fd = next
	}
	return fd, ""
}

func readLink(dfd int, p, name string) (*Entry, string, error) {
	lfd, err := syscall.Openat(dfd, name, oPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, "gone", nil
	}
	defer syscall.Close(lfd)
	var st syscall.Stat_t
	if err := syscall.Fstat(lfd, &st); err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFLNK {
		return nil, "changed while it was read", nil
	}
	buf := make([]byte, maxPathBytes+1)
	empty := []byte{0}
	n, _, errno := syscall.Syscall6(syscall.SYS_READLINKAT, uintptr(lfd), uintptr(unsafe.Pointer(&empty[0])),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
	if errno != 0 {
		return nil, "cannot be read: " + errnoText(errno), nil
	}
	if int(n) > maxPathBytes || n == 0 {
		return nil, "link target too long", nil
	}
	target := string(buf[:n])
	if strings.ContainsRune(target, 0) {
		return nil, "link target is not text", nil
	}
	return &Entry{Path: p, Type: "symlink", Link: target}, "", nil
}

func dropNested(files []Entry, skipped *[]Skipped) []Entry {
	have := map[string]bool{}
	for _, e := range files {
		have[e.Path] = true
	}
	out := files[:0]
	for _, e := range files {
		nested := false
		for d := path.Dir(e.Path); d != "."; d = path.Dir(d) {
			if have[d] {
				nested = true
				break
			}
		}
		if nested {
			*skipped = append(*skipped, Skipped{Path: e.Path, Reason: "changed while it was read"})
			continue
		}
		out = append(out, e)
	}
	return out
}

func errnoText(err error) string {
	var en syscall.Errno
	if errors.As(err, &en) {
		return en.Error()
	}
	return "error"
}

// printable keeps a rejected path readable in a report without letting it
// carry control characters.
func printable(p string) string {
	var b strings.Builder
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			b.WriteRune('?')
		} else {
			b.WriteRune(r)
		}
		if b.Len() > 200 {
			b.WriteString("...")
			break
		}
	}
	return b.String()
}

// sensitiveNames are file names that usually hold secrets. Such files are
// kept in local snapshots, where only the user can read them, but marked
// so they are never uploaded without review (addendum 6.2, 6.6).
var sensitiveNames = []string{
	".env", ".netrc", ".npmrc", ".pypirc", ".pgpass", ".git-credentials",
	"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "credentials", "secrets",
}

var sensitiveSuffixes = []string{".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".kdbx", ".ovpn", ".tfvars", ".tfstate"}

// Sensitive reports whether a path's name suggests it holds secrets.
func Sensitive(p string) bool {
	base := strings.ToLower(path.Base(p))
	if strings.HasSuffix(base, ".pub") {
		return false // a public key
	}
	for _, n := range sensitiveNames {
		if base == n || strings.HasPrefix(base, n+".") || strings.HasPrefix(base, n+"_") {
			return true
		}
	}
	for _, s := range sensitiveSuffixes {
		if strings.HasSuffix(base, s) {
			return true
		}
	}
	return false
}
