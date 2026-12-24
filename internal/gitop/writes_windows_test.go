package gitop

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// hold opens a file as a database or a build does: others may read it,
// and nobody may delete or replace it.
func hold(t *testing.T, path string) (letGo func()) {
	t.Helper()
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return func() { syscall.CloseHandle(h) }
}

// A file that another program holds open stops an operation before it
// changes anything.
func TestManagedFileInUse(t *testing.T) {
	for name, req := range map[string]Request{
		"pull": {Op: OpPull, Branch: "main"}, "switch": {Op: OpSwitch, Branch: "side"}, "merge": {Op: OpMerge, Rev: "side"},
		"cherry-pick": {Op: OpCopy, Rev: "side"}, "reset": {Op: OpReset, Rev: "side", Mode: ResetHard},
		"discard": {Op: OpDiscard, Paths: []string{"a.txt", "gone.txt"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newManagedRig(t)
			letGo := hold(t, filepath.Join(r.files, "gone.txt"))
			defer letGo()
			err := r.do(req)
			if err == nil || err.Kind != ErrInUse || !strings.Contains(err.Detail, "gone.txt") {
				t.Fatalf("%+v", err)
			}
			r.is(onMain)
		})
	}
}

// A program that opens a file after the check still stops Git half way;
// then everything is as before.
func TestManagedStoppedHalfWay(t *testing.T) {
	for name, req := range map[string]Request{"pull": {Op: OpPull, Branch: "main"}} {
		t.Run(name, func(t *testing.T) {
			r := newManagedRig(t)
			var letGo func()
			afterReady = func() { letGo = hold(t, filepath.Join(r.files, "a.txt")) }
			defer func() { afterReady = nil }()
			err := r.do(req)
			if letGo == nil {
				t.Fatalf("the check was not reached: %+v", err)
			}
			letGo()
			if err == nil || err.Kind != ErrInUse {
				t.Errorf("%+v", err)
			}
			r.is(onMain)
			if got := r.git("status", "--porcelain"); got != "" {
				t.Errorf("left behind: %s", got)
			}
			if got := r.git("rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
				t.Errorf("on %s", got)
			}
			afterReady = nil
			if err := r.do(req); err != nil {
				t.Errorf("once it is free: %+v", err)
			}
		})
	}
}

// Git goes on when it cannot delete a file, and when it switches also when
// it cannot replace one. The old file would come back with the next
// checkpoint.
func TestManagedLeftOver(t *testing.T) {
	defer func() { afterReady = nil }()
	for _, file := range []string{"gone.txt", "a.txt"} {
		r := newManagedRig(t)
		var letGo func()
		afterReady = func() { letGo = hold(t, filepath.Join(r.files, file)); time.AfterFunc(700*time.Millisecond, letGo) }
		if err := r.do(Request{Op: OpSwitch, Branch: "side"}); err != nil {
			t.Fatalf("%s: %+v", file, err)
		}
		if got := r.git("status", "--porcelain"); got != "" {
			t.Errorf("%s, held for a moment: left behind: %s", file, got)
		}
	}
	r := newManagedRig(t)
	var letGo func()
	afterReady = func() { letGo = hold(t, filepath.Join(r.files, "a.txt")) }
	err := r.do(Request{Op: OpSwitch, Branch: "side"})
	letGo()
	if err == nil || err.Kind != ErrLeftOver || err.Detail != "a.txt" {
		t.Errorf("held all the time: %+v", err)
	}
}
