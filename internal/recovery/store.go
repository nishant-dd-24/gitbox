// Package recovery keeps copies of a workspace's uncommitted work on the
// host, outside every sandbox, so that work survives terminal closure,
// crashes and power loss (SRS 6.4, 6.5; addendum 6; D-021, D-045, D-046).
//
// Layout under <state>/recovery/<repo>/, every directory 0700 and every
// file 0600 (on Windows: open only to the user, the system and
// administrators):
//
//	blobs/sha256/ab/<64 hex>          file contents, stored once
//	<session>/<snapshot>/manifest.json  one snapshot
//	<session>/<snapshot>.tmp/           a snapshot being written
//
// A blob is written to a temporary name, fsynced, renamed to its hash and
// its directory fsynced. A manifest is written into <snapshot>.tmp/,
// fsynced, and the directory is renamed to <snapshot>/ and the parent
// fsynced: that rename is the commit point. A snapshot without a valid
// manifest, or whose blobs are missing or do not match, is reported as
// incomplete or corrupt and is never used to overwrite anything.
package recovery

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// ManifestVersion is the manifest format this build writes and reads.
const ManifestVersion = 1

// Limits that bound what a manifest may describe, so that reading one
// cannot exhaust memory (D-046; PLAN 9.5).
const (
	maxManifestBytes = 32 << 20
	maxEntries       = 200000
	maxPathBytes     = 4096
	// MaxNote bounds Manifest.NoTyping.
	MaxNote = 2000
)

// Reasons a snapshot was taken.
const (
	ReasonSessionEnd  = "session-end"
	ReasonPeriodic    = "periodic"
	ReasonInterrupted = "interrupted"
	// ReasonBeforeGitOp: taken before a Git operation that changes the
	// workspace (addendum §10.1, D-053).
	ReasonBeforeGitOp = "before-git-op"
	// ReasonSessionStart: taken when a Trusted session starts (D-075).
	ReasonSessionStart = "session-start"
)

// Consistency of a snapshot's contents.
const (
	// Complete: taken while nothing in the sandbox could change the files.
	Complete = "complete"
	// BestEffort: taken while the sandbox ran; files may come from
	// slightly different moments.
	BestEffort = "best-effort"
)

// Entry is one file in a snapshot. Path and Link may hold any bytes a
// Linux name can; manifest.json keeps them exactly (see jsonName).
type Entry struct {
	Path string `json:"path"` // relative, slash-separated, clean
	Type string `json:"type"` // "file" or "symlink"
	Mode uint32 `json:"mode"` // permission bits (file)
	Size int64  `json:"size"`
	Blob string `json:"blob,omitempty"`   // SHA-256 of the contents (file)
	Link string `json:"target,omitempty"` // the link's target, as data (symlink)
	// Sensitive files are kept locally but never uploaded without review
	// (addendum 6.2).
	Sensitive bool `json:"sensitive,omitempty"`
	// Unsaved: the contents are not the file's but what an editor held
	// and had not saved (WINDOWS.md §10, S2).
	Unsaved bool `json:"unsaved,omitempty"`
}

// Skipped records a file that was deliberately not captured.
type Skipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Manifest describes one snapshot.
type Manifest struct {
	Version     int       `json:"version"`
	Repo        string    `json:"repo"`
	Session     string    `json:"session"`
	ID          string    `json:"id"`
	Created     time.Time `json:"created"`
	BootID      string    `json:"boot_id,omitempty"`
	BaseCommit  string    `json:"base_commit,omitempty"`
	Branch      string    `json:"branch,omitempty"`
	Reason      string    `json:"reason"`
	Consistency string    `json:"consistency"`
	Files       []Entry   `json:"files"`
	Skipped     []Skipped `json:"skipped,omitempty"`
	TreeDigest  string    `json:"tree_digest"`
	// Changing lists files that kept changing while they were copied
	// (D-075, TR-REC-005): each was copied up to three times and the
	// last copy is kept.
	Changing []string `json:"changed_while_copying,omitempty"`
	// NoTyping says why what an editor held unsaved may be missing.
	NoTyping string `json:"unsaved_typing_missing,omitempty"`
	// Action is what the copy was made before, by the operation's name, and
	// Chosen the files that were chosen for it; "" is not known.
	Action string   `json:"before_action,omitempty"`
	Chosen []string `json:"chosen,omitempty"`
}

var (
	sessionRe  = regexp.MustCompile(`^[0-9a-f]{16}$`)
	snapshotRe = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`)
	hashRe     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	commitRe   = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	repoKeyRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// ErrTooLarge is returned by PutBlob for contents over the limit.
var ErrTooLarge = errors.New("larger than the limit")

// ErrCorrupt marks a snapshot that must not be used.
var ErrCorrupt = errors.New("recovery snapshot is corrupt")

// Store is one repository's recovery store.
type Store struct {
	dir string
}

// Open opens, creating if needed, the store for the workspace named key
// under stateDir. Every directory on the way must be private to the user.
func Open(stateDir, key string) (*Store, error) {
	if !repoKeyRe.MatchString(key) || key == "." || key == ".." {
		return nil, fmt.Errorf("recovery: bad workspace name %q", key)
	}
	dir := filepath.Join(stateDir, "recovery", key)
	for _, d := range []string{stateDir, filepath.Join(stateDir, "recovery"), dir,
		filepath.Join(dir, "blobs"), filepath.Join(dir, "blobs", "sha256")} {
		if err := ensurePrivateDir(d); err != nil {
			return nil, err
		}
	}
	return &Store{dir: dir}, nil
}

var trustedKeyRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// TrustedKey is the store key of a native repository in Trusted Mode:
// the first 16 hex digits of SHA-256 over its device, inode and path.
func TrustedKey(dev, ino uint64, path string) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%s", dev, ino, path)))
	return hex.EncodeToString(h[:8])
}

// OpenTrusted opens, creating if needed, a native repository's store,
// under recovery-trusted/: never in the same place as a workspace's,
// whatever the workspace is called (D-075).
func OpenTrusted(stateDir, key string) (*Store, error) {
	if !trustedKeyRe.MatchString(key) {
		return nil, fmt.Errorf("recovery: bad repository key %q", key)
	}
	dir := filepath.Join(stateDir, "recovery-trusted", key)
	for _, d := range []string{stateDir, filepath.Join(stateDir, "recovery-trusted"), dir,
		filepath.Join(dir, "blobs"), filepath.Join(dir, "blobs", "sha256")} {
		if err := ensurePrivateDir(d); err != nil {
			return nil, err
		}
	}
	return &Store{dir: dir}, nil
}

// Dir is the store's directory.
func (s *Store) Dir() string { return s.dir }

func ensurePrivateDir(p string) error {
	if err := fsafe.Mkdir(p); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("recovery: %w", err)
	}
	fi, err := fsafe.Lstat(p)
	if err != nil {
		return fmt.Errorf("recovery: %w", err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("recovery: %s is not a directory", p)
	}
	if !fi.Mine {
		return fmt.Errorf("recovery: %s is not owned by you", p)
	}
	if fi.Others != 0 {
		return fmt.Errorf("recovery: %s can be reached by other users (%s)", p, fi.Note())
	}
	return nil
}

func (s *Store) blobPath(h string) string {
	return filepath.Join(s.dir, "blobs", "sha256", h[:2], h)
}

// PutBlob stores r's contents, at most limit bytes, and returns their
// SHA-256. More than limit bytes is an error and stores nothing.
func (s *Store) PutBlob(r io.Reader, limit int64) (string, int64, error) {
	dir := filepath.Join(s.dir, "blobs", "sha256")
	f, err := os.CreateTemp(dir, ".put-*")
	if err != nil {
		return "", 0, err
	}
	tmp := f.Name()
	defer func() {
		if tmp != "" {
			os.Remove(tmp)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, limit+1))
	if err == nil && n > limit {
		err = fmt.Errorf("%w of %d bytes", ErrTooLarge, limit)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", 0, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	final := s.blobPath(sum)
	if err := ensurePrivateDir(filepath.Dir(final)); err != nil {
		return "", 0, err
	}
	if fi, err := os.Lstat(final); err == nil && fi.Mode().IsRegular() && fi.Size() == n {
		return sum, n, nil // already stored (verified on every read)
	}
	if err := fsafe.Replace(tmp, final); err != nil {
		return "", 0, err
	}
	tmp = ""
	if err := fsafe.SyncDir(filepath.Dir(final)); err != nil {
		return "", 0, err
	}
	return sum, n, nil
}

// OpenBlob opens a stored blob. The reader fails at the end, with
// ErrCorrupt, if the contents do not match the hash.
func (s *Store) OpenBlob(h string) (io.ReadCloser, error) {
	if !hashRe.MatchString(h) {
		return nil, fmt.Errorf("%w: bad blob name", ErrCorrupt)
	}
	f, err := fsafe.OpenFile(s.blobPath(h), os.O_RDONLY, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: blob %s is missing", ErrCorrupt, h[:12])
		}
		return nil, err
	}
	return &verifyingReader{f: f, h: sha256.New(), want: h}, nil
}

type verifyingReader struct {
	f    *os.File
	h    hash.Hash
	want string
}

func (v *verifyingReader) Read(p []byte) (int, error) {
	n, err := v.f.Read(p)
	v.h.Write(p[:n])
	if err == io.EOF && hex.EncodeToString(v.h.Sum(nil)) != v.want {
		return n, fmt.Errorf("%w: blob %s does not match its hash", ErrCorrupt, v.want[:12])
	}
	return n, err
}

func (v *verifyingReader) Close() error { return v.f.Close() }

// NewSnapshotID returns a sortable snapshot id for t.
func NewSnapshotID(t time.Time) (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return t.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:]), nil
}

// TreeDigest is a digest of what a snapshot holds: every path with its
// type, mode and contents. Two snapshots with the same digest hold the
// same work.
func TreeDigest(files []Entry) string {
	sorted := append([]Entry(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	h := sha256.New()
	for _, e := range sorted {
		fmt.Fprintf(h, "%s\x00%s\x00%o\x00%s\x00%s\x00", e.Path, e.Type, e.Mode, e.Blob, e.Link)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Commit writes m atomically. It fills ID, Version and TreeDigest, and
// checks that every blob it names is stored.
func (s *Store) Commit(m *Manifest) error {
	m.Version = ManifestVersion
	if m.Created.IsZero() {
		m.Created = time.Now().UTC()
	}
	if m.ID == "" {
		id, err := NewSnapshotID(m.Created)
		if err != nil {
			return err
		}
		m.ID = id
	}
	m.TreeDigest = TreeDigest(m.Files)
	if err := m.validate(); err != nil {
		return err
	}
	for _, e := range m.Files {
		if e.Type == "file" {
			if fi, err := os.Lstat(s.blobPath(e.Blob)); err != nil || !fi.Mode().IsRegular() || fi.Size() != e.Size {
				return fmt.Errorf("recovery: blob for %s is not stored", e.Path)
			}
		}
	}
	b, err := encodeManifest(m)
	if err != nil {
		return err
	}
	if len(b) > maxManifestBytes {
		return fmt.Errorf("recovery: manifest larger than %d bytes", maxManifestBytes)
	}
	sdir := filepath.Join(s.dir, m.Session)
	if err := ensurePrivateDir(sdir); err != nil {
		return err
	}
	tmp := filepath.Join(sdir, m.ID+".tmp")
	if err := fsafe.Mkdir(tmp); err != nil {
		return fmt.Errorf("recovery: %w", err)
	}
	if err := writeFileSync(filepath.Join(tmp, "manifest.json"), b); err != nil {
		os.RemoveAll(tmp)
		return err
	}
	if err := fsafe.SyncDir(tmp); err != nil {
		os.RemoveAll(tmp)
		return err
	}
	if err := fsafe.RenameDir(tmp, filepath.Join(sdir, m.ID)); err != nil {
		os.RemoveAll(tmp)
		return fmt.Errorf("recovery: %w", err)
	}
	if err := fsafe.SyncDir(sdir); err != nil {
		return err
	}
	return fsafe.SyncDir(s.dir)
}

func writeFileSync(p string, b []byte) error {
	f, err := fsafe.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

var actionRe = regexp.MustCompile(`^[a-z][a-z-]{0,39}$`)

// validate checks a manifest's structure. It reads nothing from disk.
func (m *Manifest) validate() error {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: %s", ErrCorrupt, fmt.Sprintf(format, a...))
	}
	if m.Version != ManifestVersion {
		return bad("unknown manifest version %d", m.Version)
	}
	if !sessionRe.MatchString(m.Session) || !snapshotRe.MatchString(m.ID) {
		return bad("bad session or snapshot id")
	}
	if m.BaseCommit != "" && !commitRe.MatchString(m.BaseCommit) {
		return bad("bad base commit")
	}
	switch m.Reason {
	case ReasonSessionEnd, ReasonPeriodic, ReasonInterrupted, ReasonBeforeGitOp, ReasonSessionStart:
	default:
		return bad("unknown reason %q", m.Reason)
	}
	if m.Consistency != Complete && m.Consistency != BestEffort {
		return bad("unknown consistency %q", m.Consistency)
	}
	if len(m.Files) > maxEntries || len(m.Skipped) > maxEntries {
		return bad("too many entries")
	}
	seen := make(map[string]bool, len(m.Files))
	for _, e := range m.Files {
		if err := ValidPath(e.Path); err != nil {
			return bad("%v", err)
		}
		if seen[foldPath(e.Path)] {
			return bad("%q listed twice", e.Path)
		}
		seen[foldPath(e.Path)] = true
		switch e.Type {
		case "file":
			if !hashRe.MatchString(e.Blob) || e.Size < 0 || e.Link != "" || e.Mode&^0o777 != 0 {
				return bad("bad file entry %q", e.Path)
			}
		case "symlink":
			if e.Blob != "" || e.Link == "" || e.Unsaved || len(e.Link) > maxPathBytes || strings.ContainsRune(e.Link, 0) {
				return bad("bad link entry %q", e.Path)
			}
		default:
			return bad("unknown type %q for %q", e.Type, e.Path)
		}
	}
	// A file may not sit below another entry: "a" and "a/b" cannot both
	// be restored.
	for p := range seen {
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			if seen[d] {
				return bad("%q is inside %q", p, d)
			}
		}
	}
	if len(m.NoTyping) > MaxNote || strings.ContainsFunc(m.NoTyping, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return bad("bad note about unsaved typing")
	}
	if m.Action != "" && !actionRe.MatchString(m.Action) {
		return bad("bad action %q", m.Action)
	}
	if len(m.Chosen) > maxEntries {
		return bad("too many chosen files")
	}
	for _, p := range m.Chosen {
		if err := ValidPath(p); err != nil {
			return bad("%v", err)
		}
	}
	if len(m.Changing) > len(m.Files) {
		return bad("too many changed files")
	}
	for _, p := range m.Changing {
		if !seen[foldPath(p)] {
			return bad("%q changed while copying but is not in the snapshot", p)
		}
	}
	if m.TreeDigest != TreeDigest(m.Files) {
		return bad("tree digest does not match the file list")
	}
	return nil
}

// errName is a name that this system reads as something else.
var errName = errors.New("not a name this system can keep")

// ValidPath accepts a relative, clean, slash-separated path that stays
// inside the workspace and does not reach into .git. On Windows every
// name in it must also be one that Windows can keep.
func ValidPath(p string) error {
	switch {
	case p == "" || len(p) > maxPathBytes:
		return fmt.Errorf("bad path length")
	case strings.ContainsRune(p, 0) || strings.HasPrefix(p, "/") || path.Clean(p) != p:
		return fmt.Errorf("path %q is not clean and relative", p)
	case p == ".." || strings.HasPrefix(p, "../"):
		return fmt.Errorf("path %q leaves the workspace", p)
	}
	for _, c := range strings.Split(p, "/") {
		if isDotGit(c) {
			return fmt.Errorf("path %q is inside .git", p)
		}
		if err := checkName(c); err != nil {
			return err
		}
	}
	return nil
}

// Load reads and checks one snapshot's manifest. It does not read blobs;
// Verify does.
func (s *Store) Load(session, id string) (*Manifest, error) {
	if !sessionRe.MatchString(session) || !snapshotRe.MatchString(id) {
		return nil, fmt.Errorf("%w: bad snapshot name", ErrCorrupt)
	}
	f, err := fsafe.OpenFile(filepath.Join(s.dir, session, id, "manifest.json"), os.O_RDONLY, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: no manifest", ErrCorrupt)
		}
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxManifestBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxManifestBytes {
		return nil, fmt.Errorf("%w: manifest too large", ErrCorrupt)
	}
	m, err := decodeManifest(b)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	if m.Session != session || m.ID != id {
		return nil, fmt.Errorf("%w: manifest names another snapshot", ErrCorrupt)
	}
	return m, nil
}

// Verify reads every blob of m and checks it against its hash.
func (s *Store) Verify(m *Manifest) error {
	for _, e := range m.Files {
		if e.Type != "file" {
			continue
		}
		r, err := s.OpenBlob(e.Blob)
		if err != nil {
			return fmt.Errorf("%s: %w", e.Path, err)
		}
		n, err := io.Copy(io.Discard, r)
		r.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", e.Path, err)
		}
		if n != e.Size {
			return fmt.Errorf("%s: %w: size %d, manifest says %d", e.Path, ErrCorrupt, n, e.Size)
		}
	}
	return nil
}

// Status of a snapshot in a listing.
const (
	StatusOK         = "ok"
	StatusIncomplete = "incomplete" // writing never finished
	StatusCorrupt    = "corrupt"
)

// Info is one snapshot in a listing.
type Info struct {
	Session, ID string
	Status      string
	Problem     string    // why it is not ok
	Manifest    *Manifest // nil unless Status is ok
}

// List returns every snapshot in the store, oldest first. Blobs are not
// read; use Verify before relying on one.
func (s *Store) List() ([]Info, error) {
	sessions, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, sd := range sessions {
		if !sessionRe.MatchString(sd.Name()) {
			continue // blobs/ and anything unexpected
		}
		snaps, err := os.ReadDir(filepath.Join(s.dir, sd.Name()))
		if err != nil {
			return nil, err
		}
		for _, e := range snaps {
			name := e.Name()
			if id, ok := strings.CutSuffix(name, ".tmp"); ok && snapshotRe.MatchString(id) {
				out = append(out, Info{Session: sd.Name(), ID: id, Status: StatusIncomplete, Problem: "writing did not finish"})
				continue
			}
			if !snapshotRe.MatchString(name) {
				continue
			}
			m, err := s.Load(sd.Name(), name)
			if err != nil {
				out = append(out, Info{Session: sd.Name(), ID: name, Status: StatusCorrupt, Problem: err.Error()})
				continue
			}
			out = append(out, Info{Session: sd.Name(), ID: name, Status: StatusOK, Manifest: m})
		}
	}
	// Oldest first. An ID names its second only, so two snapshots taken
	// in the same second are ordered by the time in their manifests.
	sort.SliceStable(out, func(i, j int) bool {
		ti, tj := out[i].when(), out[j].when()
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].Session < out[j].Session
	})
	return out, nil
}

// when is the time a snapshot was taken: its manifest's, or for one that
// cannot be read, the second its ID names.
func (i Info) when() time.Time {
	if i.Manifest != nil {
		return i.Manifest.Created
	}
	if len(i.ID) >= 16 {
		if t, err := time.Parse("20060102T150405Z", i.ID[:16]); err == nil {
			return t
		}
	}
	return time.Time{}
}

// Latest returns the newest valid snapshot of session, or nil.
func (s *Store) Latest(session string) (*Manifest, error) {
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Session == session && all[i].Status == StatusOK {
			return all[i].Manifest, nil
		}
	}
	return nil, nil
}

// Discard removes one snapshot, valid or not. Blobs stay until GC.
func (s *Store) Discard(session, id string) error {
	if !sessionRe.MatchString(session) || !snapshotRe.MatchString(id) {
		return fmt.Errorf("recovery: bad snapshot name")
	}
	sdir := filepath.Join(s.dir, session)
	for _, name := range []string{id, id + ".tmp"} {
		if err := os.RemoveAll(filepath.Join(sdir, name)); err != nil {
			return err
		}
	}
	if err := fsafe.SyncDir(sdir); err != nil {
		return err
	}
	// The session directory goes when its last snapshot does.
	if left, err := os.ReadDir(sdir); err == nil && len(left) == 0 {
		os.Remove(sdir)
	}
	return nil
}

// GC removes blobs that no valid snapshot names. The caller must hold
// the workspace lock, so no session of this repository is writing. An
// incomplete or corrupt snapshot keeps nothing alive: its blobs are only
// useful through a manifest.
func (s *Store) GC() (removed int, err error) {
	all, err := s.List()
	if err != nil {
		return 0, err
	}
	keep := map[string]bool{}
	for _, in := range all {
		if in.Status == StatusOK {
			for _, e := range in.Manifest.Files {
				keep[e.Blob] = true
			}
		}
	}
	root := filepath.Join(s.dir, "blobs", "sha256")
	fans, err := os.ReadDir(root)
	if err != nil {
		return 0, err
	}
	for _, fan := range fans {
		if !fan.IsDir() {
			// A blob write that a crash interrupted.
			if strings.HasPrefix(fan.Name(), ".put-") && os.Remove(filepath.Join(root, fan.Name())) == nil {
				removed++
			}
			continue
		}
		ents, err := os.ReadDir(filepath.Join(root, fan.Name()))
		if err != nil {
			continue
		}
		for _, b := range ents {
			if hashRe.MatchString(b.Name()) && keep[b.Name()] {
				continue
			}
			if os.Remove(filepath.Join(root, fan.Name(), b.Name())) == nil {
				removed++
			}
		}
	}
	return removed, nil
}
