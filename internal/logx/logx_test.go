package logx

import (
	"bytes"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestRedact(t *testing.T) {
	cases := []struct {
		in       string
		mustNot  string
		mustHave string
	}{
		{"token ghp_abcdefghijklmnopqrstuvwxyz0123456789 used", "ghp_abcdef", "[REDACTED-TOKEN]"},
		{"ghu_AAAAAAAAAAAAAAAAAAAAAAAA", "ghu_AAAA", "[REDACTED-TOKEN]"},
		{"github_pat_11ABCDEFG0123456789_abcdefghijklmnop", "github_pat_11", "[REDACTED-TOKEN]"},
		{"Authorization: Bearer s3cr3tvalue", "s3cr3tvalue", "[REDACTED]"},
		{"authorization=Basic eDpz", "eDpz", "[REDACTED]"},
		{"fetch https://x-access-token:abc123@github.com/o/r.git", "abc123", "https://[REDACTED]@github.com"},
		{`{"access_token":"tok123","token_type":"bearer"}`, "tok123", "[REDACTED]"},
		{"device_code=dc9999&client_id=Iv1.abc", "dc9999", "client_id=Iv1.abc"},
		{"refresh_token: r-xyz", "r-xyz", "[REDACTED]"},
	}
	for _, c := range cases {
		got := Redact(c.in)
		if strings.Contains(got, c.mustNot) {
			t.Errorf("Redact(%q) = %q still contains %q", c.in, got, c.mustNot)
		}
		if !strings.Contains(got, c.mustHave) {
			t.Errorf("Redact(%q) = %q, want it to contain %q", c.in, got, c.mustHave)
		}
	}
}

func TestRedactLeavesOrdinaryTextAlone(t *testing.T) {
	in := "session 1a2b selected backend bwrap; memory=2GiB pids=256"
	if got := Redact(in); got != in {
		t.Fatalf("Redact changed ordinary text: %q", got)
	}
}

func TestLoggerLevelsAndRedaction(t *testing.T) {
	var buf bytes.Buffer
	l := New(&buf, LevelInfo).WithSession("s1")
	l.Debugf("hidden %s", "x")
	l.Infof("token %s", "gho_0123456789abcdefghijkl")
	l.Errorf("boom")
	out := buf.String()
	if strings.Contains(out, "hidden") {
		t.Error("debug line printed at info level")
	}
	if strings.Contains(out, "gho_0123") {
		t.Error("token not redacted")
	}
	if !strings.Contains(out, "[s1]") || !strings.Contains(out, "ERROR boom") {
		t.Errorf("unexpected output: %q", out)
	}
}

func TestNilLoggerIsSafe(t *testing.T) {
	var l *Logger
	l.Infof("no panic")
}

func TestAddSinkLevels(t *testing.T) {
	var a, b strings.Builder
	l := New(&a, LevelError)
	l.AddSink(&b, LevelDebug)
	s := l.WithSession("s2")
	s.Debugf("detail ghp_%s", strings.Repeat("A", 36))
	s.Errorf("bad")
	if strings.Contains(a.String(), "detail") || !strings.Contains(a.String(), "bad") {
		t.Errorf("stderr sink: %q", a.String())
	}
	if !strings.Contains(b.String(), "DEBUG detail") || !strings.Contains(b.String(), "bad") || strings.Contains(b.String(), "AAAA") {
		t.Errorf("file sink: %q", b.String())
	}
}

func TestOpenFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "log")
	f, err := OpenFile(p)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", fi.Mode().Perm())
	}
	if f, err = OpenFile(p); err != nil { // appending to own private file is fine
		t.Fatal(err)
	}
	f.Close()
	os.Chmod(p, 0o644)
	if _, err := OpenFile(p); err == nil {
		t.Error("readable-by-others log accepted")
	}
	os.Symlink(p, filepath.Join(dir, "link"))
	if _, err := OpenFile(filepath.Join(dir, "link")); err == nil {
		t.Error("symlink accepted")
	}
	if _, err := OpenFile(dir); err == nil {
		t.Error("directory accepted")
	}
	fifo := filepath.Join(dir, "fifo")
	if syscall.Mkfifo(fifo, 0o600) == nil {
		if _, err := OpenFile(fifo); err == nil {
			t.Error("fifo accepted")
		}
	}
}

// D-042: text from the sandbox cannot act on the terminal or forge a log
// entry through the logger.
func TestLoggerShowsHostileText(t *testing.T) {
	var buf bytes.Buffer
	l := New(&buf, LevelInfo)
	for _, h := range textsafe.Hostile {
		l.Infof("git broker: refused push %s", h)
	}
	if textsafe.HasControl(buf.String()) {
		t.Fatalf("control characters reached the log:\n%q", buf.String())
	}
	for _, line := range strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n") {
		if !strings.HasPrefix(line, "    ") && !strings.Contains(line, " INFO  git broker: refused push ") {
			t.Fatalf("line poses as an entry: %q", line)
		}
	}
}
