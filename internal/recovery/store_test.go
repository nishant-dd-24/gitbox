package recovery

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

const sess = "0123456789abcdef"

func newStore(t *testing.T) *Store {
	t.Helper()
	state := filepath.Join(t.TempDir(), "state")
	if err := fsafe.Mkdir(state); err != nil {
		t.Fatal(err)
	}
	s, err := Open(state, "hello")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func put(t *testing.T, s *Store, data string) (string, int64) {
	t.Helper()
	h, n, err := s.PutBlob(strings.NewReader(data), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return h, n
}

func snapshot(t *testing.T, s *Store, files map[string]string) *Manifest {
	t.Helper()
	m := &Manifest{Repo: "octo/hello", Session: sess, Reason: ReasonSessionEnd, Consistency: Complete}
	for p, data := range files {
		h, n := put(t, s, data)
		m.Files = append(m.Files, Entry{Path: p, Type: "file", Mode: 0o644, Size: n, Blob: h})
	}
	if err := s.Commit(m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestStoreRoundTrip(t *testing.T) {
	s := newStore(t)
	m := snapshot(t, s, map[string]string{"a.txt": "alpha", "dir/b.txt": "beta"})
	m.Files = append(m.Files[:0:0], m.Files...)
	got, err := s.Load(sess, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TreeDigest != m.TreeDigest || len(got.Files) != 2 {
		t.Fatalf("%+v", got)
	}
	if err := s.Verify(got); err != nil {
		t.Fatal(err)
	}
	for _, e := range got.Files {
		r, err := s.OpenBlob(e.Blob)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil || (e.Path == "a.txt" && string(b) != "alpha") {
			t.Fatalf("%s: %q %v", e.Path, b, err)
		}
	}
	// Same contents twice: one blob.
	h1, _ := put(t, s, "same")
	h2, _ := put(t, s, "same")
	if h1 != h2 {
		t.Fatal("same contents stored under two names")
	}
	// Permissions: private.
	filepath.Walk(s.Dir(), func(p string, fi os.FileInfo, err error) error {
		if err == nil {
			fsafetest.CheckPrivate(t, p)
		}
		return err
	})
}

func TestPutBlobLimit(t *testing.T) {
	s := newStore(t)
	if _, _, err := s.PutBlob(bytes.NewReader(make([]byte, 11)), 10); err == nil {
		t.Fatal("oversized blob stored")
	}
	ents, _ := os.ReadDir(filepath.Join(s.Dir(), "blobs", "sha256"))
	if len(ents) != 0 {
		t.Fatalf("left behind: %v", ents)
	}
}

// PLAN 9.5: a damaged snapshot is reported, never trusted.
func TestIntegrity(t *testing.T) {
	s := newStore(t)
	good := snapshot(t, s, map[string]string{"keep.txt": "kept"})
	time.Sleep(1100 * time.Millisecond) // a later snapshot id
	bad := snapshot(t, s, map[string]string{"x.txt": "original"})

	// A blob whose contents changed fails Verify and reading.
	var blob string
	for _, e := range bad.Files {
		blob = e.Blob
	}
	p := filepath.Join(s.Dir(), "blobs", "sha256", blob[:2], blob)
	os.Chmod(p, 0o600)
	if err := os.WriteFile(p, []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(bad); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("tampered blob: %v", err)
	}
	if err := s.Verify(good); err != nil {
		t.Fatalf("good snapshot affected: %v", err)
	}
	// A missing blob too.
	os.Remove(p)
	if err := s.Verify(bad); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("missing blob: %v", err)
	}

	// An unfinished write is listed as incomplete.
	tmp := filepath.Join(s.Dir(), sess, "20261215T120000Z-00000000.tmp")
	if err := os.Mkdir(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	// A manifest that was edited is corrupt.
	mp := filepath.Join(s.Dir(), sess, good.ID, "manifest.json")
	b, _ := os.ReadFile(mp)
	os.Chmod(mp, 0o600)
	os.WriteFile(mp, bytes.Replace(b, []byte("keep.txt"), []byte("evil.txt"), 1), 0o600)

	all, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]string{}
	for _, in := range all {
		status[in.ID] = in.Status
	}
	if status["20261215T120000Z-00000000"] != StatusIncomplete || status[good.ID] != StatusCorrupt || status[bad.ID] != StatusOK {
		t.Fatalf("statuses %v", status)
	}
	if m, err := s.Latest(sess); err != nil || m == nil || m.ID != bad.ID {
		t.Fatalf("latest %v %v", m, err)
	}
}

func TestManifestValidation(t *testing.T) {
	h := strings.Repeat("a", 64)
	base := func() *Manifest {
		m := &Manifest{Version: ManifestVersion, Session: sess, ID: "20261215T120000Z-00000000",
			Reason: ReasonPeriodic, Consistency: BestEffort,
			Files: []Entry{{Path: "a", Type: "file", Size: 1, Blob: h}}}
		m.TreeDigest = TreeDigest(m.Files)
		return m
	}
	if err := base().validate(); err != nil {
		t.Fatal(err)
	}
	// What a copy was made before may be one that this Gitbox does not know.
	m := base()
	m.Action, m.Chosen = "from-a-newer-gitbox", []string{"dir/a.txt"}
	if err := m.validate(); err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]func(*Manifest){
		"absolute path":   func(m *Manifest) { m.Files[0].Path = "/etc/passwd" },
		"dot-dot":         func(m *Manifest) { m.Files[0].Path = "../x" },
		"unclean":         func(m *Manifest) { m.Files[0].Path = "a/./b" },
		"inside .git":     func(m *Manifest) { m.Files[0].Path = "sub/.git/config" },
		"duplicate":       func(m *Manifest) { m.Files = append(m.Files, m.Files[0]) },
		"nested":          func(m *Manifest) { m.Files = append(m.Files, Entry{Path: "a/b", Type: "file", Blob: h}) },
		"device":          func(m *Manifest) { m.Files[0].Type = "device" },
		"setuid":          func(m *Manifest) { m.Files[0].Mode = 0o4755 },
		"bad blob":        func(m *Manifest) { m.Files[0].Blob = "../../x" },
		"bad session":     func(m *Manifest) { m.Session = "../x" },
		"bad reason":      func(m *Manifest) { m.Reason = "whim" },
		"empty link":      func(m *Manifest) { m.Files[0] = Entry{Path: "a", Type: "symlink"} },
		"digest mismatch": func(m *Manifest) { m.TreeDigest = h },
		"bad action":      func(m *Manifest) { m.Action = "Discard; x" },
		"bad chosen file": func(m *Manifest) { m.Chosen = []string{"../x"} },
	} {
		m := base()
		f(m)
		if name != "digest mismatch" {
			m.TreeDigest = TreeDigest(m.Files)
		}
		if err := m.validate(); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s accepted: %v", name, err)
		}
	}
}

func TestCommitNeedsBlobs(t *testing.T) {
	s := newStore(t)
	m := &Manifest{Session: sess, Reason: ReasonPeriodic, Consistency: BestEffort,
		Files: []Entry{{Path: "a", Type: "file", Size: 1, Blob: strings.Repeat("b", 64)}}}
	if err := s.Commit(m); err == nil {
		t.Fatal("manifest naming a missing blob committed")
	}
}

func TestOpenRefusesSharedDir(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	if err := fsafe.MkdirAll(filepath.Join(state, "recovery")); err != nil {
		t.Fatal(err)
	}
	fsafetest.Allow(t, filepath.Join(state, "recovery"), fsafe.Read)
	if _, err := Open(state, "hello"); err == nil {
		t.Fatal("a recovery directory others can read was accepted")
	}
	if _, err := Open(t.TempDir(), "../x"); err == nil {
		t.Fatal("bad workspace name accepted")
	}
}

func TestDiscardAndGC(t *testing.T) {
	s := newStore(t)
	a := snapshot(t, s, map[string]string{"shared": "same", "only-a": "a"})
	time.Sleep(1100 * time.Millisecond)
	b := snapshot(t, s, map[string]string{"shared": "same"})
	os.WriteFile(filepath.Join(s.Dir(), "blobs", "sha256", ".put-crash"), nil, 0o600)
	if err := s.Discard(sess, a.ID); err != nil {
		t.Fatal(err)
	}
	n, err := s.GC()
	if err != nil || n != 2 { // only-a's blob and the crashed write
		t.Fatalf("removed %d, %v", n, err)
	}
	if err := s.Verify(b); err != nil {
		t.Fatalf("GC removed a live blob: %v", err)
	}
	if err := s.Discard(sess, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir(), sess)); !os.IsNotExist(err) {
		t.Fatal("empty session directory kept")
	}
}

func TestManifestChangingMustBeInFiles(t *testing.T) {
	m := &Manifest{Version: ManifestVersion, Session: "0123456789abcdef", ID: "20261216T120000Z-0123abcd",
		Reason: ReasonSessionStart, Consistency: BestEffort,
		Files:    []Entry{{Path: "a", Type: "file", Blob: strings.Repeat("0", 64)}},
		Changing: []string{"a"}}
	m.TreeDigest = TreeDigest(m.Files)
	if err := m.validate(); err != nil {
		t.Fatal(err)
	}
	m.Changing = []string{"b"}
	if err := m.validate(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("%v", err)
	}
}

// Two snapshots taken in the same second: the later one is the latest,
// whatever the random part of their IDs.
func TestLatestWithinOneSecond(t *testing.T) {
	s := newStore(t)
	second := time.Date(2026, 12, 16, 4, 53, 31, 0, time.UTC)
	h, n := put(t, s, "x")
	for _, c := range []struct {
		id   string
		when time.Time
		why  string
	}{
		{"20261216T045331Z-ffffffff", second.Add(100 * time.Millisecond), ReasonSessionStart},
		{"20261216T045331Z-00000000", second.Add(900 * time.Millisecond), ReasonBeforeGitOp},
	} {
		m := &Manifest{Repo: "octo/hello", Session: sess, ID: c.id, Created: c.when, Reason: c.why, Consistency: Complete,
			Files: []Entry{{Path: "a", Type: "file", Mode: 0o644, Size: n, Blob: h}}}
		if err := s.Commit(m); err != nil {
			t.Fatal(err)
		}
	}
	m, err := s.Latest(sess)
	if err != nil || m == nil || m.Reason != ReasonBeforeGitOp {
		t.Fatalf("%+v %v", m, err)
	}
	all, _ := s.List()
	if len(all) != 2 || all[0].ID != "20261216T045331Z-ffffffff" {
		t.Fatalf("%+v", all)
	}
}
