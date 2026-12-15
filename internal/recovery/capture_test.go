package recovery

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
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
