//go:build !windows

package cgroup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

var ctlFiles = []string{"cgroup.procs", "cgroup.subtree_control", "cgroup.events", "cgroup.kill",
	"memory.max", "memory.swap.max", "memory.oom.group", "pids.max", "cpu.max"}

// fakeKernel makes mkcg create the control files a kernel would, and rmcg
// remove the whole fake directory.
func fakeKernel(t *testing.T, omit ...string) {
	t.Helper()
	om := map[string]bool{}
	for _, o := range omit {
		om[o] = true
	}
	oldMk, oldRm, oldSwaps := mkcg, rmcg, swapsFile
	t.Cleanup(func() { mkcg, rmcg, swapsFile = oldMk, oldRm, oldSwaps })
	mkcg = func(p string) error {
		if err := os.Mkdir(p, 0o755); err != nil {
			return err
		}
		for _, f := range ctlFiles {
			if !om[f] {
				os.WriteFile(filepath.Join(p, f), nil, 0o644)
			}
		}
		return nil
	}
	rmcg = os.RemoveAll
	swapsFile = filepath.Join(t.TempDir(), "swaps")
	os.WriteFile(swapsFile, []byte("Filename Type Size Used Priority\n"), 0o644)
}

func fakeBase(t *testing.T, controllers, procs string) string {
	base := t.TempDir()
	os.WriteFile(filepath.Join(base, "cgroup.controllers"), []byte(controllers+"\n"), 0o644)
	os.WriteFile(filepath.Join(base, "cgroup.procs"), []byte(procs), 0o644)
	os.WriteFile(filepath.Join(base, "cgroup.subtree_control"), nil, 0o644)
	return base
}

func TestPrepare(t *testing.T) {
	fakeKernel(t)
	self := strconv.Itoa(os.Getpid())
	base := fakeBase(t, "cpuset cpu io memory pids", self+"\n")
	if err := Prepare(base); err != nil {
		t.Fatal(err)
	}
	if v, _ := read(filepath.Join(base, SupervisorLeaf, "cgroup.procs")); v != self {
		t.Fatalf("supervisor not moved: %q", v)
	}
	if v, _ := read(filepath.Join(base, "cgroup.subtree_control")); v != "+memory +pids +cpu" {
		t.Fatalf("subtree_control %q", v)
	}

	if err := Prepare(fakeBase(t, "cpu pids", "")); err == nil || !strings.Contains(err.Error(), "memory") {
		t.Fatalf("missing controller accepted: %v", err)
	}
	if err := Prepare(fakeBase(t, "cpu memory pids", self+"\n1\n")); err == nil || !strings.Contains(err.Error(), "other processes") {
		t.Fatalf("shared cgroup accepted: %v", err)
	}
}

func TestCreateWritesAndChecksLimits(t *testing.T) {
	fakeKernel(t)
	base := t.TempDir()
	l := Limits{MemoryBytes: 512 << 20, Pids: 64, CPUs: 1.5}
	s, err := Create(base, "abc", l)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Remove()
	want := map[string]string{"memory.max": "536870912", "memory.swap.max": "0", "pids.max": "64",
		"cpu.max": "150000 100000", "memory.oom.group": "1"}
	for f, v := range want {
		if got, _ := read(filepath.Join(s.Path, f)); got != v {
			t.Errorf("%s = %q, want %q", f, got, v)
		}
	}
	if s.FD() < 0 {
		t.Fatal("no directory descriptor")
	}
	if err := s.Kill(); err != nil {
		t.Fatal(err)
	}
	if v, _ := read(filepath.Join(s.Path, "cgroup.kill")); v != "1" {
		t.Fatalf("cgroup.kill %q", v)
	}
	if err := s.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Path); !os.IsNotExist(err) {
		t.Fatal("cgroup not removed")
	}
}

func TestCreateRefusals(t *testing.T) {
	fakeKernel(t, "memory.swap.max")
	base := t.TempDir()
	l := Limits{MemoryBytes: 512 << 20, Pids: 64, CPUs: 1}
	// No swap accounting but the host has swap.
	os.WriteFile(swapsFile, []byte("Filename Type\n/swapfile file\n"), 0o644)
	if _, err := Create(base, "a", l); err == nil || !strings.Contains(err.Error(), "swap") {
		t.Fatalf("unbounded swap accepted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(base, "gitbox-a")); !os.IsNotExist(err) {
		t.Fatal("failed cgroup left behind")
	}
	// Without swap the missing file is fine.
	os.WriteFile(swapsFile, []byte("Filename Type\n"), 0o644)
	s, err := Create(base, "b", l)
	if err != nil {
		t.Fatal(err)
	}
	s.Remove()
	for _, bad := range []Limits{{}, {MemoryBytes: 1 << 30, Pids: 0, CPUs: 1}, {MemoryBytes: 1 << 30, Pids: 1, CPUs: 0}} {
		if _, err := Create(base, "c", bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestCheckLimitsDetectsMismatch(t *testing.T) {
	fakeKernel(t)
	l := Limits{MemoryBytes: 512 << 20, Pids: 64, CPUs: 1}
	s, err := Create(t.TempDir(), "x", l)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Remove()
	os.WriteFile(filepath.Join(s.Path, "pids.max"), []byte("max\n"), 0o644)
	if err := s.CheckLimits(l); err == nil {
		t.Fatal("pids.max=max accepted")
	}
}

func TestOutOfMemory(t *testing.T) {
	s := &Session{Path: t.TempDir()}
	if oom, err := s.OutOfMemory(); oom || err == nil {
		t.Errorf("without the file: %v %v", oom, err)
	}
	for text, want := range map[string]bool{
		"low 0\nhigh 0\nmax 12\noom 1\noom_kill 0\noom_group_kill 0\n": false,
		"low 0\nhigh 0\nmax 12\noom 1\noom_kill 3\noom_group_kill 1\n": true,
	} {
		os.WriteFile(filepath.Join(s.Path, "memory.events"), []byte(text), 0o644)
		if oom, err := s.OutOfMemory(); oom != want || err != nil {
			t.Errorf("%q: %v %v", text, oom, err)
		}
	}
}

func TestWaitEmpty(t *testing.T) {
	dir := t.TempDir()
	s := &Session{Path: dir}
	os.WriteFile(filepath.Join(dir, "cgroup.events"), []byte("populated 1\nfrozen 0\n"), 0o644)
	if err := s.WaitEmpty(50 * time.Millisecond); err == nil {
		t.Fatal("populated cgroup reported empty")
	}
	os.WriteFile(filepath.Join(dir, "cgroup.events"), []byte("populated 0\nfrozen 0\n"), 0o644)
	if err := s.WaitEmpty(time.Second); err != nil {
		t.Fatal(err)
	}
}

// TestRealCgroup runs against a real cgroup v2 directory the test may
// create children in (GITBOX_TEST_CGROUP). It needs no controllers: it
// checks CLONE_INTO_CGROUP placement, cgroup.kill and cgroup.events.
func TestRealCgroup(t *testing.T) {
	base := os.Getenv("GITBOX_TEST_CGROUP")
	if base == "" {
		t.Skip("UNVERIFIED here: set GITBOX_TEST_CGROUP to a writable cgroup v2 directory")
	}
	info, err := Discover()
	if err != nil || info.Mount == "" {
		t.Fatalf("discover: %v %+v", err, info)
	}
	path := filepath.Join(base, "gitbox-test-"+strconv.Itoa(os.Getpid()))
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s := &Session{Path: path, Hier: filepath.Join(info.Path, filepath.Base(path)), dir: d}
	defer func() {
		s.Kill()
		s.WaitEmpty(5 * time.Second)
		if err := s.Remove(); err != nil {
			t.Errorf("remove: %v", err)
		}
	}()
	cmd := exec.Command("/bin/sh", "-c", "sleep 300 & sleep 300 & wait")
	cmd.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: s.FD()}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ok, err := s.Contains(cmd.Process.Pid)
	if err != nil || !ok {
		t.Fatalf("child not started in the session cgroup: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if procs, _ := read(filepath.Join(path, "cgroup.procs")); len(strings.Fields(procs)) != 3 {
		t.Fatalf("cgroup.procs %q, want the shell and two sleeps", procs)
	}
	// A stale-session sweep finds the cgroup still populated and must
	// empty and remove it.
	if err := RemoveStale(path, "wrong"); err == nil {
		t.Fatal("foreign cgroup accepted")
	}
	if err := RemoveStale(path, "test-"+strconv.Itoa(os.Getpid())); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("stale cgroup not removed")
	}
}

func TestRemoveStaleRefusesOtherFilesystems(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gitbox-abc")
	os.Mkdir(dir, 0o755)
	if err := RemoveStale(dir, "abc"); err == nil || !strings.Contains(err.Error(), "cgroup2") {
		t.Fatalf("non-cgroup directory accepted: %v", err)
	}
	if err := RemoveStale(filepath.Join(t.TempDir(), "gitbox-gone"), "gone"); err != nil {
		t.Fatalf("missing cgroup: %v", err)
	}
}
