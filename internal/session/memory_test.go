//go:build !windows

package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/auth"

	"github.com/nishant-dd-24/gitbox/internal/cgroup"
)

// F-10: a session the kernel ended for its memory said nothing but
// "status 137".
func TestMemoryNotice(t *testing.T) {
	dir := t.TempDir()
	cg := &cgroup.Session{Path: dir}
	events := func(n string) {
		os.WriteFile(filepath.Join(dir, "memory.events"), []byte("oom 1\noom_kill "+n+"\n"), 0o644)
	}
	events("2")
	if got := memoryNotice(cg, false, 137, 512); !strings.Contains(got, "512 MiB") || !strings.Contains(got, "limits.memory_mib") {
		t.Errorf("killed for its memory: %q", got)
	}
	events("0")
	if got := memoryNotice(cg, false, 137, 512); got != "" {
		t.Errorf("killed for something else: %q", got)
	}
	os.Remove(filepath.Join(dir, "memory.events"))
	if got := memoryNotice(cg, false, 137, 512); got != "" {
		t.Errorf("count unreadable: %q", got)
	}
	if got := memoryNotice(nil, true, 137, 512); !strings.Contains(got, "most likely") || !strings.Contains(got, "512 MiB") {
		t.Errorf("container: %q", got)
	}
	for _, code := range []int{0, 1, 143} {
		if got := memoryNotice(nil, true, code, 512); got != "" {
			t.Errorf("container, status %d: %q", code, got)
		}
	}
	if got := memoryNotice(nil, false, 137, 512); got != "" {
		t.Errorf("no limit applied: %q", got)
	}
}

// F-23: scopes beyond repo are named before the sign-in.
func TestWiderScopes(t *testing.T) {
	for _, s := range [][]string{nil, {"repo"}, {"public_repo"}} {
		if got := auth.WiderScopes(s); got != "" {
			t.Errorf("%v: %q", s, got)
		}
	}
	if got := auth.WiderScopes([]string{"repo", "delete_repo", "admin:org"}); !strings.Contains(got, "delete_repo, admin:org") {
		t.Errorf("%q", got)
	}
}
