//go:build !windows

package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestToolchainPaths(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(dir, "go")
	if err := os.MkdirAll(filepath.Join(real, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	link, gone := filepath.Join(dir, "link"), filepath.Join(dir, "gone")
	for l, target := range map[string]string{link: real, gone: filepath.Join(dir, "nothing")} {
		if err := os.Symlink(target, l); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkToolchain([]string{real, filepath.Join(real, "bin")}); err != nil {
		t.Errorf("real folders: %v", err)
	}
	for p, want := range map[string]string{
		link:                       "symbolic link to",
		filepath.Join(link, "bin"): "symbolic link to",
		gone:                       "does not exist",
		filepath.Join(dir, "none"): "does not exist",
	} {
		if err := checkToolchain([]string{real, p}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", p, err, want)
		}
	}
}
