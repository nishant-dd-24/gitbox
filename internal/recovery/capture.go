package recovery

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Capture limits (PLAN 9.6). A file over MaxFileBytes, or one that would
// take the snapshot over MaxSnapshotBytes, is skipped and listed with the
// reason, never dropped silently.
const (
	DefaultMaxFileBytes     = 10 << 20
	DefaultMaxSnapshotBytes = 200 << 20
	maxListEntries          = maxEntries
)

// Why a file could not be opened or copied, where the code asks too.
const (
	whyGone       = "gone" // it no longer exists, which is not worth reporting
	whyIsLink     = "a link"
	whyInsideLink = "inside a symbolic link or a file"
	whyNotRegular = "not a regular file"
	whyChanged    = "changed while it was read"
)

// stamp tells whether a file is still the one it was, untouched since.
type stamp struct {
	volume, file uint64
	size         int64
	written      int64
	changed      time.Time // its last change of any kind; not compared
}

// same is whether nothing says that the file changed between two stamps.
// The zero stamp is the same as none.
func (a stamp) same(b stamp) bool {
	return a.file != 0 && a.volume == b.volume && a.file == b.file && a.size == b.size && a.written == b.written
}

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
	// Typed are the contents of files, by their names in the list, as an
	// editor holds them and has not saved them. They are kept in place of
	// what is on the disk, under the same rules, and marked
	// Entry.Unsaved. The file itself need not be there any more.
	Typed map[string][]byte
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
	root, err := openFolder(workspace)
	if err != nil {
		return nil, fmt.Errorf("recovery: workspace: %w", err)
	}
	defer root.close()

	paths := append([]string(nil), list...)
	sort.Strings(paths)
	m := &Manifest{}
	var total int64
	var fresh []freshCopy // files written just before they were copied
	seen := map[string]string{}
	for _, p := range paths {
		if err := ValidPath(p); err != nil {
			why := "not a path inside the workspace"
			if errors.Is(err, errName) {
				why = "a name that Windows does not allow"
			}
			m.Skipped = append(m.Skipped, Skipped{Path: printable(p), Reason: why})
			continue
		}
		key := foldPath(p)
		if first, ok := seen[key]; ok {
			if first != p {
				m.Skipped = append(m.Skipped, Skipped{Path: p, Reason: "the same file as " + first})
			}
			continue
		}
		seen[key] = p
		var e *Entry
		var why string
		var st stamp
		moving := false
		text, typed := o.Typed[p]
		if typed {
			if e, why, err = captureTyped(s, root, p, text, o.MaxFileBytes, o.MaxSnapshotBytes-total); err != nil {
				return nil, err
			}
		}
		for try := 1; !typed; try++ {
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
			if why != whyGone {
				m.Skipped = append(m.Skipped, Skipped{Path: p, Reason: why})
			}
			continue
		}
		e.Sensitive = Sensitive(p)
		total += e.Size
		m.Files = append(m.Files, *e)
		if o.Recheck && !moving && !typed && e.Type == "file" && isFresh(st) {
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
	at int   // index in Manifest.Files
	st stamp // the file as it was copied
}

// isFresh is whether the file changed within settleTime before now. The
// change time is used, which no program can set.
func isFresh(st stamp) bool {
	age := time.Since(st.changed)
	return age < settleTime && age > -settleTime
}

// settle looks at the fresh files again once they have had time to settle
// and copies those that changed. It waits at most copyAttempts times for
// all of them together; what still moves then is kept as last copied and
// listed in m.Changing.
func settle(s *Store, root folder, m *Manifest, fresh []freshCopy, o CaptureOptions, total int64) error {
	for try := 1; len(fresh) > 0; try++ {
		settleWait(settleTime)
		var again []freshCopy
		for _, f := range fresh {
			e := &m.Files[f.at]
			same, gone := unchanged(root, e.Path, f.st)
			if same || gone {
				continue // gone: what was last there is in the copy
			}
			if try > copyAttempts-1 {
				m.Changing = append(m.Changing, e.Path)
				continue
			}
			var st stamp
			n, why, changed, err := captureOne(s, root, e.Path, o.MaxFileBytes, o.MaxSnapshotBytes-total+e.Size, &st)
			switch {
			case err != nil:
				return err
			case why == whyGone:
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
			if n.Type == "file" && (changed || isFresh(st)) {
				if changed {
					st = stamp{} // never the same: look again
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
func unchanged(root folder, p string, st stamp) (same, gone bool) {
	dir, name := path.Split(p)
	d, why := openDir(root, strings.TrimSuffix(dir, "/"))
	if why != "" {
		return false, why == whyGone
	}
	if d != root {
		defer d.close()
	}
	now, gone, ok := d.stamp(name)
	return ok && now.same(st), gone
}

// captureOne returns the entry for p, or why it was skipped (whyGone for
// a file that no longer exists, which is not worth reporting). err is a
// failure of the store. at receives what a regular file was like when its
// copy began.
func captureOne(s *Store, root folder, p string, maxFile, budget int64, at *stamp) (*Entry, string, bool, error) {
	dir, name := path.Split(p)
	d, why := openDir(root, strings.TrimSuffix(dir, "/"))
	if why != "" {
		return nil, why, false, nil
	}
	if d != root {
		defer d.close()
	}
	f, why := d.open(name, p)
	if why == whyIsLink {
		e, why := d.readLink(name, p)
		return e, why, false, nil
	}
	if why != "" {
		return nil, why, false, nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, "cannot be read: " + errnoText(err), false, nil
	}
	if !fi.Mode().IsRegular() {
		return nil, whyNotRegular, false, nil
	}
	if *at, err = stampOf(f); err != nil {
		return nil, "cannot be read: " + errnoText(err), false, nil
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
	src, err := contentsOf(f, limit)
	if err != nil {
		return nil, "cannot be read: " + errnoText(err), false, nil
	}
	h, n, err := s.PutBlob(src, limit)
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
	return &Entry{Path: p, Type: "file", Mode: uint32(fi.Mode().Perm()), Size: n, Blob: h}, "", changedSince(f, d, name, *at, n), nil
}

// captureTyped keeps text as the contents of p, where captureOne would
// keep the file's. A file that is gone or cannot be read now is no reason
// to leave it out; one that is a link, or behind one, is.
func captureTyped(s *Store, root folder, p string, text []byte, maxFile, budget int64) (*Entry, string, error) {
	mode := uint32(0o666)
	dir, name := path.Split(p)
	d, why := openDir(root, strings.TrimSuffix(dir, "/"))
	if why != "" && why != whyGone {
		return nil, why, nil
	}
	if why == "" {
		if d != root {
			defer d.close()
		}
		f, why := d.open(name, p)
		switch why {
		case "":
			if fi, err := f.Stat(); err == nil {
				mode = uint32(fi.Mode().Perm())
			}
			f.Close()
		case whyIsLink, whyNotRegular:
			return nil, why, nil
		}
	}
	switch size := int64(len(text)); {
	case size > maxFile:
		return nil, fmt.Sprintf("larger than %d MiB", maxFile>>20), nil
	case size > budget:
		return nil, "the snapshot size limit was reached", nil
	}
	h, n, err := s.PutBlob(bytes.NewReader(text), maxFile)
	if err != nil {
		return nil, "", fmt.Errorf("recovery: storing %s: %w", p, err)
	}
	return &Entry{Path: p, Type: "file", Mode: mode, Size: n, Blob: h, Unsaved: true}, "", nil
}

// changedSince reports whether the file changed while it was copied: its
// size or modification time now differ from before, fewer or more bytes
// were read than it had, or the name now leads to another file.
func changedSince(f *os.File, d folder, name string, before stamp, read int64) bool {
	if after, ok := stampAfter(f); read != before.size || ok && !after.same(before) {
		return true
	}
	now, _, ok := d.stamp(name)
	return !ok || !now.same(before)
}

// openDir walks dir (slash-separated, "" for the root) from root, one
// component at a time, refusing links.
func openDir(root folder, dir string) (folder, string) {
	if dir == "" {
		return root, ""
	}
	d := root
	for _, c := range strings.Split(dir, "/") {
		next, why := d.enter(c)
		if d != root {
			d.close()
		}
		if why != "" {
			return next, why
		}
		d = next
	}
	return d, ""
}

func dropNested(files []Entry, skipped *[]Skipped) []Entry {
	have := map[string]bool{}
	for _, e := range files {
		have[foldPath(e.Path)] = true
	}
	out := files[:0]
	for _, e := range files {
		nested := false
		for d := path.Dir(foldPath(e.Path)); d != "."; d = path.Dir(d) {
			if have[d] {
				nested = true
				break
			}
		}
		if nested {
			*skipped = append(*skipped, Skipped{Path: e.Path, Reason: whyChanged})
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

var sensitiveSuffixes = []string{".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".kdbx", ".ovpn", ".tfvars", ".tfstate", ".publishsettings", ".pubxml.user"}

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
