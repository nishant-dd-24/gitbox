package logx

import (
	"bytes"
	"strings"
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
