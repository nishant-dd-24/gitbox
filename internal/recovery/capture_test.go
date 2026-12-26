package recovery

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

func write(t *testing.T, p, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func TestCaptureSnapshotBudget(t *testing.T) {
	s := newStore(t)
	ws := t.TempDir()
	for _, n := range []string{"a", "b", "c"} {
		write(t, filepath.Join(ws, n), strings.Repeat(n, 600), 0o644)
	}
	m, err := Capture(s, ws, []string{"a", "b", "c"}, CaptureOptions{MaxFileBytes: 1000, MaxSnapshotBytes: 1300})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 2 || len(m.Skipped) != 1 || !strings.Contains(m.Skipped[0].Reason, "size limit") {
		t.Fatalf("files %v skipped %v", m.Files, m.Skipped)
	}
}

func TestCaptureRefusesLinkedWorkspace(t *testing.T) {
	for kind, link := range fsafetest.FolderLinks {
		t.Run(kind, func(t *testing.T) {
			ws := filepath.Join(t.TempDir(), "ws")
			link(t, t.TempDir(), ws)
			if _, err := Capture(newStore(t), ws, nil, CaptureOptions{}); err == nil {
				t.Fatal("workspace reached through a link")
			}
		})
	}
}

func TestSensitive(t *testing.T) {
	for p, want := range map[string]bool{
		".env": true, "config/.env.local": true, "id_ed25519": true, "id_ed25519.pub": false,
		"server.pem": true, "tls.KEY": true, "main.go": false, "environment.md": false,
		".npmrc": true, "credentials.json": true, "prod.tfvars": true,
		"school.PublishSettings": true, "Lab.pubxml.user": true, "Lab.pubxml": false,
	} {
		if Sensitive(p) != want {
			t.Errorf("Sensitive(%q) = %v", p, !want)
		}
	}
}

// D-075, TR-REC-005: a file that changes while it is copied is copied
// again; one that never holds still is kept as last copied and listed.
func TestCaptureRecheck(t *testing.T) {
	s := newStore(t)
	ws := t.TempDir()
	write(t, filepath.Join(ws, "once.txt"), "v1", 0o644)
	write(t, filepath.Join(ws, "busy.log"), "0", 0o644)
	write(t, filepath.Join(ws, "still.txt"), "same", 0o644)
	copies := map[string]int{}
	afterCopy = func(p string) {
		copies[p]++
		switch {
		case p == "once.txt" && copies[p] == 1:
			os.WriteFile(filepath.Join(ws, p), []byte("v2-longer"), 0o644)
		case p == "busy.log":
			f, _ := os.OpenFile(filepath.Join(ws, p), os.O_APPEND|os.O_WRONLY, 0)
			f.WriteString("+")
			f.Close()
		}
	}
	defer func() { afterCopy = nil }()
	m, err := Capture(s, ws, []string{"once.txt", "busy.log", "still.txt"}, CaptureOptions{Recheck: true})
	if err != nil {
		t.Fatal(err)
	}
	if copies["once.txt"] != 2 || copies["busy.log"] != 3 || copies["still.txt"] != 1 {
		t.Fatalf("copies %v", copies)
	}
	if len(m.Changing) != 1 || m.Changing[0] != "busy.log" {
		t.Fatalf("changing %q", m.Changing)
	}
	for _, e := range m.Files {
		if e.Path == "once.txt" {
			r, _ := s.OpenBlob(e.Blob)
			b, _ := io.ReadAll(r)
			r.Close()
			if string(b) != "v2-longer" {
				t.Fatalf("kept %q, want the copy made after the change", b)
			}
		}
	}

	// Without Recheck (Isolated Mode, where nothing else writes during a
	// complete snapshot) each file is copied once.
	copies = map[string]int{}
	if m, err = Capture(s, ws, []string{"once.txt", "busy.log"}, CaptureOptions{}); err != nil || len(m.Changing) != 0 || copies["busy.log"] != 1 {
		t.Fatalf("%v %v %v", copies, m.Changing, err)
	}
}

// A file replaced by another under the same name while it is copied
// counts as changed.
func TestCaptureRecheckReplaced(t *testing.T) {
	s := newStore(t)
	ws := t.TempDir()
	write(t, filepath.Join(ws, "a.txt"), "aa", 0o644)
	n := 0
	afterCopy = func(p string) {
		n++
		if n == 1 {
			tmp := filepath.Join(ws, "a.new")
			write(t, tmp, "bb", 0o644)
			os.Rename(tmp, filepath.Join(ws, "a.txt"))
		}
	}
	defer func() { afterCopy = nil }()
	if _, err := Capture(s, ws, []string{"a.txt"}, CaptureOptions{Recheck: true}); err != nil || n != 2 {
		t.Fatalf("copies %d %v", n, err)
	}
}

// F-18: a program that saves by emptying the file and then writing it
// leaves an empty file for a moment, and a copy made then sees nothing
// change. The copy made after the file settled is the one kept; a file
// that never settles is listed.
func TestCaptureWaitsForAFileBeingWritten(t *testing.T) {
	s := newStore(t)
	ws := t.TempDir()
	write(t, filepath.Join(ws, "saved.txt"), "", 0o644)
	write(t, filepath.Join(ws, "never.txt"), "0", 0o644)
	write(t, filepath.Join(ws, "gone.txt"), "last words", 0o644)
	old := filepath.Join(ws, "old.txt")
	write(t, old, "old", 0o644)
	copies := map[string]int{}
	afterCopy = func(p string) { copies[p]++ }
	// The writers go on while Capture waits. No real time passes, and every
	// file counts as just written, however slow the computer is.
	waits, oldTime, oldWait := 0, settleTime, settleWait
	settleTime = time.Hour
	settleWait = func(time.Duration) {
		waits++
		write(t, filepath.Join(ws, "never.txt"), strings.Repeat("x", waits+1), 0o644)
		if waits == 1 {
			write(t, filepath.Join(ws, "saved.txt"), "the whole document", 0o644)
			os.Remove(filepath.Join(ws, "gone.txt"))
		}
	}
	defer func() { afterCopy, settleTime, settleWait = nil, oldTime, oldWait }()
	m, err := Capture(s, ws, []string{"saved.txt", "never.txt", "gone.txt", "old.txt"}, CaptureOptions{Recheck: true})
	if err != nil {
		t.Fatal(err)
	}
	if waits != copyAttempts {
		t.Errorf("waited %d times", waits)
	}
	got := map[string]string{}
	for _, e := range m.Files {
		r, err := s.OpenBlob(e.Blob)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r)
		r.Close()
		if int64(len(b)) != e.Size {
			t.Errorf("%s: size %d recorded, %d kept", e.Path, e.Size, len(b))
		}
		got[e.Path] = string(b)
	}
	if got["saved.txt"] != "the whole document" || got["gone.txt"] != "last words" || got["old.txt"] != "old" {
		t.Errorf("kept %q", got)
	}
	if len(m.Changing) != 1 || m.Changing[0] != "never.txt" {
		t.Errorf("changing %q", m.Changing)
	}
	if copies["saved.txt"] != 2 || copies["never.txt"] != copyAttempts || copies["gone.txt"] != 1 || copies["old.txt"] != 1 {
		t.Errorf("copies %v", copies)
	}
}

// Only a file changed shortly before now is looked at again.
func TestIsFresh(t *testing.T) {
	for age, want := range map[time.Duration]bool{
		0: true, settleTime / 2: true, 2 * settleTime: false, time.Hour: false,
		-time.Hour: false, // the clock was set back
	} {
		if got := isFresh(stamp{changed: time.Now().Add(-age)}); got != want {
			t.Errorf("changed %v ago: %v", age, got)
		}
	}
}

func TestOpenTrusted(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	os.Mkdir(state, 0o700)
	k := TrustedKey(1, 2, "/home/me/app")
	if len(k) != 16 || k != TrustedKey(1, 2, "/home/me/app") || k == TrustedKey(1, 3, "/home/me/app") {
		t.Fatalf("key %q", k)
	}
	s, err := OpenTrusted(state, k)
	if err != nil || s.Dir() != filepath.Join(state, "recovery-trusted", k) {
		t.Fatalf("%v %v", s, err)
	}
	// A workspace named "recovery-trusted" or "trusted" never shares it.
	w, err := Open(state, "trusted")
	if err != nil || strings.HasPrefix(w.Dir(), filepath.Join(state, "recovery-trusted")) {
		t.Fatalf("%v %v", w, err)
	}
	for _, bad := range []string{"", "../x", "0123456789ABCDEF", "0123456789abcde", "0123456789abcdef0"} {
		if _, err := OpenTrusted(state, bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// What an editor holds unsaved is kept in place of the file, under the
// same rules, and says so.
func TestCaptureTyped(t *testing.T) {
	s := newStore(t)
	ws := t.TempDir()
	write(t, filepath.Join(ws, "Default.aspx"), "saved", 0o644)
	write(t, filepath.Join(ws, ".env"), "KEY=1", 0o600)
	fsafetest.Link(t, t.TempDir(), filepath.Join(ws, "link"))
	typed := map[string][]byte{
		"Default.aspx": []byte("typed"), ".env": []byte("KEY=2"), "gone/New.aspx": []byte("only in the editor"),
		"link/x": []byte("x"), "big": make([]byte, 101), ".git/config": []byte("x"),
	}
	list := []string{"Default.aspx", ".env", "gone/New.aspx", "link/x", "big", ".git/config"}
	m, err := Capture(s, ws, list, CaptureOptions{Recheck: true, MaxFileBytes: 100, Typed: typed})
	if err != nil {
		t.Fatal(err)
	}
	m.Session, m.Repo, m.Reason, m.Consistency = strings.Repeat("a", 16), "octo/web", ReasonPeriodic, BestEffort
	m.NoTyping = "Style.css: it is open in a designer"
	if err := s.Commit(m); err != nil {
		t.Fatal(err)
	}
	all, err := s.List()
	if err != nil || len(all) != 1 || all[0].Status != StatusOK {
		t.Fatalf("%v %+v", err, all)
	}
	m = all[0].Manifest
	got := map[string]string{}
	for _, e := range m.Files {
		b, _, err := s.ReadBlob(&e, 100)
		if err != nil || !e.Unsaved || e.Sensitive != (e.Path == ".env") {
			t.Errorf("%+v %v", e, err)
		}
		got[e.Path] = string(b)
	}
	if len(got) != 3 || got["Default.aspx"] != "typed" || got[".env"] != "KEY=2" || got["gone/New.aspx"] != "only in the editor" {
		t.Errorf("kept %q", got)
	}
	if len(m.Skipped) != 3 || m.NoTyping == "" {
		t.Errorf("skipped %v, note %q", m.Skipped, m.NoTyping)
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "Default.aspx")); string(b) != "saved" {
		t.Errorf("the file now has %q", b)
	}
	m.NoTyping, m.ID = "two\nlines", ""
	if err := s.Commit(m); err == nil {
		t.Error("a note of two lines was accepted")
	}
}
