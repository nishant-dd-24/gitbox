//go:build integration

package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A deleted branch's last checkpoint is kept, listed by `git kept`, and
// let go by `git forget-kept` once its count is typed (D-064).
func TestKeptEndToEnd(t *testing.T) {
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
		{"checkout", "-q", "-b", "idea"}, {"commit", "-q", "--allow-empty", "-m", "Half an idea"},
		{"checkout", "-q", "main"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", ws}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	gb := func(stdin string, args ...string) (string, error) {
		t.Helper()
		c := exec.Command(e.self, append(args, "--config", cfg)...)
		c.Stdin = strings.NewReader(stdin)
		out, err := c.CombinedOutput()
		return string(out), err
	}
	must := func(stdin string, args ...string) string {
		t.Helper()
		out, err := gb(stdin, args...)
		if err != nil {
			t.Fatalf("gitbox %v: %v\n%s", args, err, out)
		}
		return out
	}
	if out := must("", "git", "default", "kept"); !strings.Contains(out, "keeps no old checkpoints") {
		t.Fatalf("before: %s", out)
	}
	must("y\nidea\n", "git", "default", "delete-branch", "idea")
	out := must("", "git", "default", "kept")
	if !strings.Contains(out, "Half an idea") || !strings.Contains(out, "deleted branch") || !strings.Contains(out, "holds 1 checkpoint") {
		t.Fatalf("kept: %s", out)
	}
	if out, err := gb("2\n", "git", "default", "forget-kept", "1"); err == nil || !strings.Contains(out, "nothing was forgotten") {
		t.Fatalf("forgot with the wrong count: %v\n%s", err, out)
	}
	if out := must("", "git", "default", "kept"); !strings.Contains(out, "Half an idea") {
		t.Fatalf("lost after a wrong count: %s", out)
	}
	if out := must("1\n", "git", "default", "forget-kept", "--all"); !strings.Contains(out, "no longer keeps 1 checkpoint") {
		t.Fatalf("forget: %s", out)
	}
	if out := must("", "git", "default", "kept"); !strings.Contains(out, "keeps no old checkpoints") {
		t.Fatalf("after: %s", out)
	}
}
