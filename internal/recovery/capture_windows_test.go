package recovery

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

func contents(t *testing.T, s *Store, m *Manifest) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, e := range m.Files {
		r, err := s.OpenBlob(e.Blob)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[e.Path] = string(b)
	}
	return out
}

func skipped(m *Manifest) map[string]string {
	out := map[string]string{}
	for _, s := range m.Skipped {
		out[s.Path] = s.Reason
	}
	return out
}

// PLAN 19.4: whatever is in the workspace and in the list, Capture reads
// only plain files inside the workspace and says what it left out.
func TestCaptureHostileWorkspace(t *testing.T) {
	s := newStore(t)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret"), "somebody else's", 0o600)
	write(t, filepath.Join(outside, "in", "deep"), "somebody else's", 0o600)
	ws := t.TempDir()
	write(t, filepath.Join(ws, "Default.aspx"), "<%@ Page %>", 0o644)
	write(t, filepath.Join(ws, "Sub", "Deep.txt"), "deep", 0o644)
	write(t, filepath.Join(ws, "read only.txt"), "read only", 0o444)
	write(t, filepath.Join(ws, "हिन्दी.txt"), "namaste", 0o644)
	write(t, filepath.Join(ws, ".env"), "TOKEN=abc", 0o600)
	write(t, filepath.Join(ws, "big.bin"), strings.Repeat("x", 2048), 0o644)
	// Names that only the \\?\ form of a path can make.
	raw := `\\?\` + ws + `\`
	for _, n := range []string{"NUL", "aux.txt", "dot.", "space "} {
		write(t, raw+n, "made on purpose", 0o644)
	}
	write(t, filepath.Join(ws, "streams.txt"), "seen", 0o644)
	write(t, filepath.Join(ws, "streams.txt:hidden"), "in an alternate stream", 0o644)
	for kind, link := range fsafetest.FolderLinks {
		t.Run("link/"+kind, func(t *testing.T) { link(t, outside, filepath.Join(ws, "to "+kind)) })
	}
	if err := os.Link(filepath.Join(outside, "secret"), filepath.Join(ws, "hard.txt")); err != nil {
		t.Fatal(err)
	}

	list := []string{
		"Default.aspx", "Sub/Deep.txt", "read only.txt", "हिन्दी.txt", ".env", "big.bin", "streams.txt",
		"DEFAULT.ASPX", "sub/deep.TXT", // the same files again
		"to junction", "to junction/secret", "to junction/in/deep",
		"to symbolic link", "to symbolic link/secret",
		"NUL", "aux.txt", "dot.", "space ", "Sub/con", "com1.log",
		"streams.txt:hidden", "streams.txt::$DATA", "Sub:$I30:$INDEX_ALLOCATION/Deep.txt",
		`..\` + filepath.Base(outside) + `\secret`, `Sub\Deep.txt`, `C:\Windows\win.ini`, `\\?\C:\Windows\win.ini`,
		"/Windows/win.ini", "../" + filepath.Base(outside) + "/secret",
		".git/config", ".GIT/config", "Sub/.Git/config", "GIT~1/config",
		"missing.txt", "missing/file.txt", "Default.aspx/x", "Sub",
	}
	m, err := Capture(s, ws, list, CaptureOptions{MaxFileBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	got := contents(t, s, m)
	// Which of two spellings is kept depends on the order of the list.
	want := map[string]string{"DEFAULT.ASPX": "<%@ Page %>", "Sub/Deep.txt": "deep", "read only.txt": "read only",
		"हिन्दी.txt": "namaste", ".env": "TOKEN=abc", "streams.txt": "seen"}
	for p, data := range want {
		if got[p] != data {
			t.Errorf("%s: %q, want %q", p, got[p], data)
		}
	}
	if len(got) != len(want) {
		t.Errorf("captured %q", got)
	}
	why := skipped(m)
	const name, path = "a name that Windows does not allow", "not a path inside the workspace"
	for p, reason := range map[string]string{
		"big.bin": "larger than", "Default.aspx": "the same file as DEFAULT.ASPX", "sub/deep.TXT": "the same file as Sub/Deep.txt",
		"to junction": "a link", "to junction/secret": whyInsideLink, "to junction/in/deep": whyInsideLink,
		"NUL": name, "aux.txt": name, "dot.": name, "space ": name, "Sub/con": name, "com1.log": name,
		"streams.txt:hidden": name, "streams.txt::$DATA": name, "Sub:$I30:$INDEX_ALLOCATION/Deep.txt": name,
		`..\` + filepath.Base(outside) + `\secret`: name, `Sub\Deep.txt`: name, `C:\Windows\win.ini`: name, `\\?\C:\Windows\win.ini`: name,
		"/Windows/win.ini": path, "../" + filepath.Base(outside) + "/secret": path,
		".git/config": path, ".GIT/config": path, "Sub/.Git/config": path, "GIT~1/config": path,
		"Default.aspx/x": whyInsideLink, "Sub": whyNotRegular,
	} {
		if !strings.Contains(why[p], reason) {
			t.Errorf("%s: left out for %q, want %q", p, why[p], reason)
		}
	}
	for _, p := range []string{"missing.txt", "missing/file.txt"} {
		if r, ok := why[p]; ok {
			t.Errorf("%s is gone and was reported: %s", p, r)
		}
	}
	m.Session, m.Reason, m.Consistency = sess, ReasonSessionEnd, Complete
	if err := s.Commit(m); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "restored")
	if err := s.Restore(m, dest); err != nil {
		t.Fatal(err)
	}
	for p, data := range want {
		if b, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(p))); err != nil || string(b) != data {
			t.Errorf("restored %s: %q %v", p, b, err)
		}
	}
}

// openShared opens p as a program does that lets others do share.
func openShared(t *testing.T, p string, access, share uint32) *os.File {
	t.Helper()
	name, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(name, access, share, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(h), p)
	t.Cleanup(func() { f.Close() })
	return f
}

// A file that a program keeps to itself, as LocalDB does with a database,
// is named and does not cost the user the rest of the snapshot.
func TestCaptureFileInUse(t *testing.T) {
	s := newStore(t)
	ws := t.TempDir()
	write(t, filepath.Join(ws, "App_Data", "Shop.mdf"), "pages", 0o644)
	write(t, filepath.Join(ws, "a.cs"), "class A {}", 0o644)
	openShared(t, filepath.Join(ws, "App_Data", "Shop.mdf"), syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0)
	m, err := Capture(s, ws, []string{"App_Data/Shop.mdf", "a.cs"}, CaptureOptions{Recheck: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 1 || m.Files[0].Path != "a.cs" || !strings.Contains(skipped(m)["App_Data/Shop.mdf"], "being used by another process") {
		t.Fatalf("files %v, skipped %v", m.Files, m.Skipped)
	}
}

// While Gitbox copies a file, the user's editor can write, rename and
// delete it.
func TestCaptureDoesNotGetInTheWay(t *testing.T) {
	s := newStore(t)
	ws := t.TempDir()
	p := filepath.Join(ws, "Sub", "a.cs")
	write(t, p, "class A {}", 0o644)
	tried := false
	afterCopy = func(string) { // the file and its folder are still open
		if tried {
			return
		}
		tried = true
		if err := os.WriteFile(p, []byte("class B {}"), 0o644); err != nil {
			t.Errorf("write: %v", err)
		}
		if err := os.Rename(p, p+".old"); err != nil {
			t.Errorf("rename: %v", err)
		}
		write(t, p, "class C {}", 0o644)
		if err := os.Remove(p + ".old"); err != nil {
			t.Errorf("delete: %v", err)
		}
	}
	defer func() { afterCopy = nil }()
	m, err := Capture(s, ws, []string{"Sub/a.cs"}, CaptureOptions{Recheck: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := contents(t, s, m); got["Sub/a.cs"] != "class C {}" {
		t.Fatalf("kept %q", got)
	}
}

// A program that writes into a file and keeps it open: Windows sets the
// file's times late, but the change must be noticed all the same.
func TestCaptureNoticesAnOpenWriter(t *testing.T) {
	s := newStore(t)
	ws := t.TempDir()
	p := filepath.Join(ws, "a.txt")
	write(t, p, "0000", 0o644)
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(p, past, past); err != nil {
		t.Fatal(err)
	}
	w := openShared(t, p, syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE)
	copies := 0
	afterCopy = func(string) {
		if copies++; copies == 1 {
			// The same length, so that only the time tells.
			if _, err := w.WriteAt([]byte("1111"), 0); err != nil {
				t.Error(err)
			}
		}
	}
	defer func() { afterCopy = nil }()
	m, err := Capture(s, ws, []string{"a.txt"}, CaptureOptions{Recheck: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := contents(t, s, m); got["a.txt"] != "1111" {
		t.Fatalf("kept %q after %d copies; the writer's change was missed", got["a.txt"], copies)
	}
}

func TestCompareWorkspace(t *testing.T) {
	s := newStore(t)
	ws := t.TempDir()
	for _, p := range []string{"same.txt", "edit.txt", "gone.txt", "Case.txt", "dir/inner.txt"} {
		write(t, filepath.Join(ws, p), p, 0o644)
	}
	m, err := Capture(s, ws, []string{"same.txt", "edit.txt", "gone.txt", "Case.txt", "dir/inner.txt"}, CaptureOptions{})
	if err != nil || len(m.Files) != 5 {
		t.Fatalf("%v %v", m, err)
	}
	write(t, filepath.Join(ws, "edit.txt"), "new", 0o644)
	os.Remove(filepath.Join(ws, "gone.txt"))
	if err := os.Rename(filepath.Join(ws, "Case.txt"), filepath.Join(ws, "CASE.txt")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	write(t, filepath.Join(outside, "inner.txt"), "dir/inner.txt", 0o644)
	os.RemoveAll(filepath.Join(ws, "dir"))
	fsafetest.FolderLinks["junction"](t, outside, filepath.Join(ws, "dir"))
	cs, err := CompareWorkspace(m, ws)
	if err != nil {
		t.Fatal(err)
	}
	got := kinds(cs)
	for p, k := range map[string]string{"same.txt": Same, "edit.txt": Changed, "gone.txt": Missing, "Case.txt": Same, "dir/inner.txt": Unknown} {
		if got[p] != k {
			t.Errorf("%s: %s, want %s", p, got[p], k)
		}
	}
	for _, p := range []string{"dir/inner.txt", "../x", "nope", "same.txt:x", `dir\inner.txt`} {
		if _, _, err := ReadWorkspaceFile(ws, p, 100); err == nil {
			t.Errorf("%s read", p)
		}
	}
	if b, ok, err := ReadWorkspaceFile(ws, "edit.txt", 100); err != nil || !ok || string(b) != "new" {
		t.Errorf("read: %q %v %v", b, ok, err)
	}
	// Two snapshots that spell a name differently hold the same file.
	a := &Manifest{Files: []Entry{{Path: "Web.config", Type: "file", Blob: "1"}}}
	b := &Manifest{Files: []Entry{{Path: "web.CONFIG", Type: "file", Blob: "1"}}}
	if cs := CompareSnapshots(a, b); len(cs) != 1 || cs[0].Kind != Same {
		t.Errorf("another spelling: %+v", cs)
	}
}

// A folder that a virus scanner or the user looks into is renamed once
// they are done.
func TestCommitWaitsForAnOpenFile(t *testing.T) {
	s := newStore(t)
	h, n := put(t, s, "x")
	m := &Manifest{Session: sess, Reason: ReasonPeriodic, Consistency: Complete, Files: []Entry{{Path: "a", Type: "file", Size: n, Blob: h}}}
	dir := filepath.Join(s.Dir(), sess)
	done := make(chan bool)
	go func() {
		defer close(done)
		for i := 0; i < 5000; i++ {
			if l, _ := filepath.Glob(filepath.Join(dir, "*.tmp", "manifest.json")); len(l) == 1 {
				if f, err := os.Open(l[0]); err == nil {
					time.Sleep(300 * time.Millisecond)
					f.Close()
					return
				}
			}
			time.Sleep(time.Millisecond)
		}
	}()
	if err := s.Commit(m); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(sess, m.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
	}
}

// Git's short name for .git, where the volume makes short names.
func TestShortNameOfDotGit(t *testing.T) {
	ws := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", ws).CombinedOutput(); err != nil {
		t.Skipf("git: %v %s", err, out)
	}
	m, err := Capture(newStore(t), ws, []string{".git/config", "GIT~1/config", "git~1/HEAD"}, CaptureOptions{})
	if err != nil || len(m.Files) != 0 {
		t.Fatalf("captured %v %v", m.Files, err)
	}
}
