//go:build !windows

package trusted

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// alive reports whether the process whose id is in file still runs.
func alive(t *testing.T, file string) bool {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	s := string(st)
	f := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	return f[0] != "Z" && f[0] != "X"
}

// TestLocalStepFinishesWhenCancelled (PLAN 18.10): a quit or a signal
// cancels the context while the user's pre-commit hook runs; the commit
// still completes, so Git leaves no lock file or half-done change.
func TestLocalStepFinishesWhenCancelled(t *testing.T) {
	n, dir := nativeRepo(t)
	n.BeforeWrite = func(context.Context, string) error { return nil }
	started := filepath.Join(t.TempDir(), "started")
	os.WriteFile(filepath.Join(dir, ".git", "hooks", "pre-commit"), []byte("#!/bin/sh\ntouch "+started+"\nsleep 1\n"), 0o755)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b\n"), 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			if _, err := os.Stat(started); err == nil {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	out, err := n.Run(ctx, "save", request(t, gitop.Request{Op: gitop.OpCommit, Message: "b", Paths: []string{"b.txt"},
		Identity: &gitop.Identity{Name: "t", Email: "t@example.com"}}), true, false)
	if err != nil {
		t.Fatal(err)
	}
	if res := result(t, out); res.Error != nil || res.Commit == nil {
		t.Fatalf("%s", out)
	}
	if ctx.Err() == nil {
		t.Fatal("the context was not cancelled during the step")
	}
	if got := hostGit(t, dir, "log", "-1", "--format=%s"); got != "b" {
		t.Fatalf("last commit %q", got)
	}
	if l, _ := GitLocks(filepath.Join(dir, ".git")); len(l) != 0 {
		t.Fatalf("lock files left: %v", l)
	}
}

// TestLocalStepLimitEndsItsGroup (D-076): a step past its time limit is
// ended with every process it started, a hook's background child
// included.
func TestLocalStepLimitEndsItsGroup(t *testing.T) {
	n, dir := nativeRepo(t)
	n.BeforeWrite = func(context.Context, string) error { return nil }
	n.Timeout = 500 * time.Millisecond
	pids := t.TempDir()
	hook := "#!/bin/sh\necho $$ > " + pids + "/hook\nsleep 60 &\necho $! > " + pids + "/child\nsleep 60\n"
	os.WriteFile(filepath.Join(dir, ".git", "hooks", "pre-commit"), []byte(hook), 0o755)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b\n"), 0o644)
	start := time.Now()
	_, err := n.Run(context.Background(), "save", request(t, gitop.Request{Op: gitop.OpCommit, Message: "b", Paths: []string{"b.txt"},
		Identity: &gitop.Identity{Name: "t", Email: "t@example.com"}}), true, false)
	if err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("got %v", err)
	}
	if time.Since(start) > 20*time.Second {
		t.Fatal("the step was not ended at its limit")
	}
	deadline := time.Now().Add(5 * time.Second)
	for _, p := range []string{"hook", "child"} {
		for alive(t, filepath.Join(pids, p)) {
			if time.Now().After(deadline) {
				t.Fatalf("the hook's %s outlived the step", p)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}
