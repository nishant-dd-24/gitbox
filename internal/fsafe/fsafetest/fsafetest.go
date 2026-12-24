// Package fsafetest changes and checks access rights in tests, the same
// way on Linux and on Windows.
package fsafetest

import (
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// CheckPrivate fails the test unless path belongs to the user and
// nobody else can use it.
func CheckPrivate(t testing.TB, path string) {
	t.Helper()
	i, err := fsafe.Lstat(path)
	if err != nil {
		t.Error(err)
		return
	}
	if !i.Mine || i.Others != 0 {
		t.Errorf("%s belongs to %s and has %s; want a private one", path, i.Owner, i.Note())
	}
}
