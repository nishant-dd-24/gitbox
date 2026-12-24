//go:build !windows

package fsafetest

import (
	"os"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// Allow lets every account do what to path, and nothing else.
func Allow(t testing.TB, path string, what fsafe.Access) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	mode := os.FileMode(0o600)
	if what&fsafe.Read != 0 {
		mode |= 0o044
	}
	if what&fsafe.Write != 0 {
		mode |= 0o022
	}
	if fi.IsDir() {
		mode |= 0o100
		if what&fsafe.Read != 0 {
			mode |= 0o011
		}
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// DenyWrite stops this account from making files in the folder dir until
// allow is called.
func DenyWrite(t testing.TB, dir string) (allow func()) {
	t.Helper()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	allow = func() { os.Chmod(dir, 0o700) }
	t.Cleanup(allow)
	return allow
}

// FolderLinks are the ways to make a link to a folder.
var FolderLinks = map[string]func(t testing.TB, target, link string){"symbolic link": Link}

// Link makes link lead to target, as a folder or as a file.
func Link(t testing.TB, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}
