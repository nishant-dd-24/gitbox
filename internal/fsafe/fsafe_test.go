package fsafe

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func open(t *testing.T, path string, flag int) *os.File {
	t.Helper()
	f, err := OpenFile(path, flag, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestNewFilesAndFoldersArePrivate(t *testing.T) {
	dir := filepath.Join(openFolder(t), "a", "b")
	if err := MkdirAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAll(dir); err != nil {
		t.Errorf("MkdirAll of an existing folder: %v", err)
	}
	if err := Mkdir(dir); !errors.Is(err, os.ErrExist) {
		t.Errorf("Mkdir of an existing folder: %v", err)
	}
	f := open(t, filepath.Join(openFolder(t), "log"), os.O_WRONLY|os.O_CREATE)
	byHandle, err := Fstat(f)
	if err != nil {
		t.Fatal(err)
	}
	above, err := Lstat(filepath.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	below, err := Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	for what, i := range map[string]*Info{"file": byHandle, "folder": below, "folder above": above} {
		if !i.Mine || i.Others != 0 {
			t.Errorf("%s: mine %v (%s), others %b (%s); want mine and nothing for others", what, i.Mine, i.Owner, i.Others, i.Note())
		}
	}
	if !byHandle.Mode().IsRegular() || !below.IsDir() {
		t.Errorf("kinds: %v, %v", byHandle.Mode(), below.Mode())
	}
}

func TestOpenFileFlags(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if _, err := OpenFile(p, os.O_RDONLY, 0); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
	a := open(t, p, os.O_RDWR|os.O_CREATE|os.O_APPEND)
	b := open(t, p, os.O_WRONLY|os.O_CREATE|os.O_APPEND)
	for _, w := range []struct {
		f *os.File
		s string
	}{{a, "one\n"}, {b, "two\n"}, {a, "three\n"}} {
		if _, err := io.WriteString(w.f, w.s); err != nil {
			t.Fatal(err)
		}
	}
	if got := read(t, p); got != "one\ntwo\nthree\n" {
		t.Errorf("appending from two openings gave %q", got)
	}
	if _, err := a.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(a); err != nil || string(got) != "one\ntwo\nthree\n" {
		t.Errorf("reading back: %q, %v", got, err)
	}
	if _, err := OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); !errors.Is(err, os.ErrExist) {
		t.Errorf("O_EXCL on an existing file: %v", err)
	}
	open(t, p, os.O_WRONLY|os.O_TRUNC)
	if got := read(t, p); got != "" {
		t.Errorf("after O_TRUNC: %q", got)
	}
}

func TestLinksAreRefused(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "target"), filepath.Join(dir, "link")
	write(t, target, "keep")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no links here: %v", err)
	}
	for _, flag := range []int{os.O_RDONLY, os.O_WRONLY | os.O_TRUNC, os.O_RDWR | os.O_CREATE, os.O_WRONLY | os.O_CREATE | os.O_APPEND} {
		if f, err := OpenFile(link, flag, 0o600); err == nil {
			f.Close()
			t.Errorf("a link was opened with flags %#x", flag)
		}
	}
	// A link to nothing must not make its target.
	gone, lost := filepath.Join(dir, "gone"), filepath.Join(dir, "lost")
	if err := os.Symlink(gone, lost); err != nil {
		t.Fatal(err)
	}
	if f, err := OpenFile(lost, os.O_RDWR|os.O_CREATE, 0o600); err == nil {
		f.Close()
		t.Error("a link to nothing was opened")
	}
	if _, err := os.Lstat(gone); err == nil {
		t.Error("the target of a link was made")
	}
	if got := read(t, target); got != "keep" {
		t.Errorf("the target now holds %q", got)
	}
	l, err := Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Stat(link)
	if err != nil {
		t.Fatal(err)
	}
	if l.Mode()&os.ModeSymlink == 0 || !s.Mode().IsRegular() {
		t.Errorf("Lstat %v, Stat %v", l.Mode(), s.Mode())
	}
}

func TestLocks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lock")
	a, b := open(t, p, os.O_RDWR|os.O_CREATE), open(t, p, os.O_RDWR|os.O_CREATE)
	if err := Lock(a); err != nil {
		t.Fatal(err)
	}
	if err := TryLock(b); !errors.Is(err, ErrLocked) {
		t.Errorf("a second lock: %v; want ErrLocked", err)
	}
	// The lock keeps other Gitboxes out, not other programs' reading.
	if _, err := a.WriteString("text"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, p); got != "text" {
		t.Errorf("reading a locked file: %q", got)
	}
	got := make(chan error, 1)
	go func() { got <- Lock(b) }()
	select {
	case err := <-got:
		t.Fatalf("Lock did not wait: %v", err)
	default:
	}
	if err := Unlock(a); err != nil {
		t.Fatal(err)
	}
	if err := <-got; err != nil {
		t.Errorf("Lock after the unlock: %v", err)
	}
	if err := Unlock(b); err != nil {
		t.Fatal(err)
	}
	c, d := open(t, p, os.O_RDONLY), open(t, p, os.O_RDONLY)
	if err := RLock(c); err != nil {
		t.Fatal(err)
	}
	if err := RLock(d); err != nil {
		t.Errorf("a second shared lock: %v", err)
	}
	if err := TryLock(open(t, p, os.O_RDWR)); !errors.Is(err, ErrLocked) {
		t.Errorf("an exclusive lock beside shared ones: %v", err)
	}
}

// Another program may have the file open, as Gitbox itself has while it
// shortens a history it holds locked.
func TestReplaceWhileOpen(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "new"), filepath.Join(dir, "current")
	write(t, from, "new text")
	write(t, to, "old text")
	f := open(t, to, os.O_RDWR)
	if err := Lock(f); err != nil {
		t.Fatal(err)
	}
	if err := Replace(from, to); err != nil {
		t.Fatal(err)
	}
	if got := read(t, to); got != "new text" {
		t.Errorf("after Replace: %q", got)
	}
	if got, err := io.ReadAll(f); err != nil || string(got) != "old text" {
		t.Errorf("the open file now reads %q, %v", got, err)
	}
	a, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Lstat(to)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(a, b) {
		t.Error("the open file and the replaced one are said to be the same")
	}
	if _, err := os.Lstat(from); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the old name is still there: %v", err)
	}
	if err := Replace(from, to); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Replace of a missing file: %v", err)
	}
}
