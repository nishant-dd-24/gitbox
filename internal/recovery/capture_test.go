package recovery

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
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

// PLAN 9.6: whatever the sandbox put in the workspace and in the list,
// Capture reads only regular files inside the workspace, records links as
// data and reports what it left out.
func TestCaptureHostileWorkspace(t *testing.T) {
	s := newStore(t)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret"), "host secret", 0o600)
	ws := t.TempDir()
	write(t, filepath.Join(ws, "main.go"), "package main", 0o644)
	write(t, filepath.Join(ws, "run.sh"), "#!/bin/sh", 0o755)
	write(t, filepath.Join(ws, "sub", "deep.txt"), "deep", 0o644)
	write(t, filepath.Join(ws, "big.bin"), strings.Repeat("x", 2048), 0o644)
	write(t, filepath.Join(ws, ".env"), "TOKEN=abc", 0o600)
	os.Symlink(filepath.Join(outside, "secret"), filepath.Join(ws, "link-out"))
	os.Symlink(outside, filepath.Join(ws, "dir-out"))
	if err := syscall.Mkfifo(filepath.Join(ws, "fifo"), 0o644); err != nil {
		t.Fatal(err)
	}

	list := []string{
		"main.go", "run.sh", "sub/deep.txt", "big.bin", ".env",
		"link-out",       // recorded as a link, never followed
		"dir-out/secret", // through a link: refused
		"fifo",           // not a file
		"missing.txt",    // gone: not reported
		"../" + outside,  // outside
		"/etc/passwd",    // absolute
		".git/config",    // never
		"main.go",        // duplicate
		"sub/../main.go", // unclean
		"main.go/x",      // below a file
	}
	m, err := Capture(s, ws, list, CaptureOptions{MaxFileBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]Entry{}
	for _, e := range m.Files {
		files[e.Path] = e
	}
	if len(files) != 5 {
		t.Fatalf("captured %v", m.Files)
	}
	if e := files["run.sh"]; e.Type != "file" || e.Mode != 0o755 {
		t.Errorf("run.sh: %+v", e)
	}
	if e := files["link-out"]; e.Type != "symlink" || e.Link != filepath.Join(outside, "secret") || e.Blob != "" {
		t.Errorf("link-out: %+v", e)
	}
	if !files[".env"].Sensitive || files["main.go"].Sensitive {
		t.Error("sensitive marking wrong")
	}
	r, err := s.OpenBlob(files["sub/deep.txt"].Blob)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	r.Close()
	if string(b) != "deep" {
		t.Fatalf("contents %q", b)
	}
	reasons := map[string]string{}
	for _, sk := range m.Skipped {
		reasons[sk.Path] = sk.Reason
	}
	for p, want := range map[string]string{
		"big.bin":        "larger than",
		"dir-out/secret": "inside a symbolic link",
		"fifo":           "not a regular file",
		"/etc/passwd":    "not a path inside",
		".git/config":    "not a path inside",
		"sub/../main.go": "not a path inside",
		"main.go/x":      "inside a symbolic link or a file",
	} {
		if !strings.Contains(reasons[p], want) {
			t.Errorf("%s: reason %q, want %q", p, reasons[p], want)
		}
	}
	if _, ok := reasons["missing.txt"]; ok {
		t.Error("a file that is gone was reported")
	}
	// Nothing from outside the workspace was stored.
	filepath.Walk(filepath.Join(s.Dir(), "blobs"), func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			if b, _ := os.ReadFile(p); string(b) == "host secret" {
				t.Errorf("host file stored: %s", p)
			}
		}
		return nil
	})
	// The result commits as a valid snapshot.
	m.Session, m.Reason, m.Consistency = sess, ReasonSessionEnd, Complete
	if err := s.Commit(m); err != nil {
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
	ws := t.TempDir()
	link := filepath.Join(t.TempDir(), "ws")
	os.Symlink(ws, link)
	if _, err := Capture(newStore(t), link, nil, CaptureOptions{}); err == nil {
		t.Fatal("workspace reached through a link")
	}
}

func TestSensitive(t *testing.T) {
	for p, want := range map[string]bool{
		".env": true, "config/.env.local": true, "id_ed25519": true, "id_ed25519.pub": false,
		"server.pem": true, "tls.KEY": true, "main.go": false, "environment.md": false,
		".npmrc": true, "credentials.json": true, "prod.tfvars": true,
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
		st := syscall.Stat_t{Ctim: syscall.NsecToTimespec(time.Now().Add(-age).UnixNano())}
		if got := isFresh(&st); got != want {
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
