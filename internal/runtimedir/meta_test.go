package runtimedir

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

func mkSession(t *testing.T, base, id string) *Dir {
	t.Helper()
	p := filepath.Join(base, id)
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	return &Dir{Path: p}
}

func deadPID(t *testing.T) int {
	t.Helper()
	c := exec.Command("true")
	if err := c.Run(); err != nil {
		t.Skip("cannot run true:", err)
	}
	return c.Process.Pid
}

func TestMetaRoundTripAndLiveness(t *testing.T) {
	base := t.TempDir()
	d := mkSession(t, base, "0123456789abcdef")
	m, err := NewMeta("0123456789abcdef", "octo/x", "bwrap")
	if err != nil {
		t.Fatal(err)
	}
	if m.ModeName() != ModeIsolated {
		t.Fatalf("mode %q before any was set, want isolated", m.ModeName())
	}
	m.Mode, m.SignIn = ModeTrusted, "every-operation"
	if err := d.WriteMeta(m); err != nil {
		t.Fatal(err)
	}
	if err := d.WriteMeta(m); err == nil {
		t.Fatal("metadata overwritten")
	}
	if fi, _ := os.Stat(d.Join(MetaFile)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", fi.Mode().Perm())
	}
	got, err := ReadMeta(base, "0123456789abcdef")
	if err != nil || got.SupervisorPID != os.Getpid() || got.Workspace != "octo/x" || got.SupervisorStart == 0 || got.ModeName() != ModeTrusted || got.SignIn != "every-operation" {
		t.Fatalf("%+v %v", got, err)
	}
	if !got.SupervisorAlive() {
		t.Fatal("own process reported dead")
	}
	got.SupervisorStart++ // same PID, different process (PID reuse)
	if got.SupervisorAlive() {
		t.Fatal("reused PID reported alive")
	}
	if (Meta{SupervisorPID: deadPID(t), SupervisorStart: 1}).SupervisorAlive() {
		t.Fatal("dead process reported alive")
	}
	if _, err := ReadMeta(base, "fedcba9876543210"); err == nil {
		t.Fatal("missing metadata read")
	}
}

func TestSweep(t *testing.T) {
	base := t.TempDir()
	os.Chmod(base, 0o700)
	live := mkSession(t, base, "aaaaaaaaaaaaaaaa")
	m, _ := NewMeta("aaaaaaaaaaaaaaaa", "", "bwrap")
	live.WriteMeta(m)

	dead := mkSession(t, base, "bbbbbbbbbbbbbbbb")
	os.WriteFile(dead.Join("sock"), nil, 0o600)
	dead.WriteMeta(Meta{SessionID: "bbbbbbbbbbbbbbbb", SupervisorPID: deadPID(t), SupervisorStart: 1})

	oldOrphan := mkSession(t, base, "cccccccccccccccc")
	past := time.Now().Add(-2 * orphanGrace)
	os.Chtimes(oldOrphan.Path, past, past)
	mkSession(t, base, "dddddddddddddddd") // being created right now
	os.Mkdir(filepath.Join(base, "not-a-session"), 0o700)

	ids := func(s []Stale) []string {
		var out []string
		for _, x := range s {
			if x.Err != nil {
				t.Errorf("%s: %v", x.ID, x.Err)
			}
			out = append(out, x.ID)
		}
		sort.Strings(out)
		return out
	}
	want := []string{"bbbbbbbbbbbbbbbb", "cccccccccccccccc"}
	found, err := Sweep(base, true)
	if err != nil || len(ids(found)) != 2 || ids(found)[0] != want[0] || ids(found)[1] != want[1] {
		t.Fatalf("dry run: %v %v", ids(found), err)
	}
	if _, err := os.Stat(dead.Path); err != nil {
		t.Fatal("dry run removed a directory")
	}
	found, err = Sweep(base, false)
	if err != nil || len(found) != 2 {
		t.Fatalf("%v %v", ids(found), err)
	}
	left, _ := List(base)
	sort.Strings(left)
	if len(left) != 2 || left[0] != "aaaaaaaaaaaaaaaa" || left[1] != "dddddddddddddddd" {
		t.Fatalf("left %v", left)
	}
	if _, err := os.Stat(filepath.Join(base, "not-a-session")); err != nil {
		t.Fatal("unrelated directory touched")
	}
}

// A stale directory the caller could not release (its container is still
// running) is reported with the reason and kept for the next sweep.
func TestSweepUnless(t *testing.T) {
	base := t.TempDir()
	os.Chmod(base, 0o700)
	for _, id := range []string{"bbbbbbbbbbbbbbbb", "eeeeeeeeeeeeeeee"} {
		d := mkSession(t, base, id)
		d.WriteMeta(Meta{SessionID: id, SupervisorPID: deadPID(t), SupervisorStart: 1})
	}
	why := errors.New("its podman container: still running")
	found, err := SweepUnless(base, false, map[string]error{"eeeeeeeeeeeeeeee": why})
	if err != nil || len(found) != 2 {
		t.Fatalf("%+v %v", found, err)
	}
	for _, st := range found {
		if (st.ID == "eeeeeeeeeeeeeeee") != errors.Is(st.Err, why) {
			t.Fatalf("%s: %v", st.ID, st.Err)
		}
	}
	if left, _ := List(base); len(left) != 1 || left[0] != "eeeeeeeeeeeeeeee" {
		t.Fatalf("left %v", left)
	}
}

// A supervisor that has exited but not been collected by its parent is
// dead, or the sweep would keep its state.
func TestProcessRunningZombie(t *testing.T) {
	c := exec.Command("sleep", "60")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	start, err := ProcessStart(c.Process.Pid)
	if err != nil || !ProcessRunning(c.Process.Pid, start) {
		t.Fatalf("live process: %v", err)
	}
	c.Process.Kill()
	deadline := time.Now().Add(5 * time.Second)
	for ProcessRunning(c.Process.Pid, start) {
		if time.Now().After(deadline) {
			t.Fatal("zombie counted as running")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := ProcessStart(c.Process.Pid); err != nil {
		t.Fatal("the zombie should still be there:", err)
	}
	c.Wait()
}
