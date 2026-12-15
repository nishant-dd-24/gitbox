//go:build integration

package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The gitbox command records a change made in a real sandbox, and
// `gitbox activity` shows it (PLAN 14.4).
func TestActivityEndToEnd(t *testing.T) {
	e := setup(t)
	base := t.TempDir()
	os.Chmod(base, 0o700)
	cfg := filepath.Join(base, "c.json")
	if err := os.WriteFile(cfg, []byte(`{"workspace_root":"`+base+`/workspaces","profile":"standard"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(base, "workspaces", "default")
	os.MkdirAll(ws, 0o700)
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"}, {"config", "user.name", "t"}, {"config", "user.email", "t@example.com"},
		{"commit", "-q", "--allow-empty", "-m", "first"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", ws}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	os.WriteFile(filepath.Join(ws, "a.txt"), []byte("hi\n"), 0o644)
	gb := func(stdin string, args ...string) string {
		t.Helper()
		c := exec.Command(e.self, append(args, "--config", cfg)...)
		c.Stdin = strings.NewReader(stdin)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("gitbox %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	if out := gb("", "activity", "default"); !strings.Contains(out, "Nothing recorded yet") {
		t.Fatalf("before: %s", out)
	}
	gb("", "git", "default", "status")
	gb("y\n", "git", "default", "save", "-m", "Add a")
	out := gb("", "activity", "default")
	if strings.Count(out, "Saved a checkpoint.") != 1 || !strings.Contains(out, "Files: a.txt") ||
		!strings.Contains(out, "on this computer only") || strings.Contains(out, "status") {
		t.Fatalf("after: %s", out)
	}
	fi, err := os.Stat(filepath.Join(base, "state", "activity", "default.jsonl"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("history file: %v %v", fi, err)
	}
}
