//go:build !windows && integration

package test

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/backend/container"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
	"github.com/nishant-dd-24/gitbox/internal/logx"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// TestMain lets the test binary act as a session supervisor in a child
// process, so a test can SIGKILL a real supervisor (SRS §8.4).
func TestMain(m *testing.M) {
	if os.Getenv("GBT_SUPERVISOR") == "1" {
		os.Exit(runChildSupervisor())
	}
	os.Exit(m.Run())
}

func childRepo() string {
	if r := os.Getenv("GBT_REPO"); r != "" {
		return r
	}
	return "octo/crash"
}

func runChildSupervisor() int {
	cfg := config.Default()
	cfg.WorkspaceRoot = os.Getenv("GBT_ROOT")
	cfg.Limits.TmpfsMiB = 16
	out, err := os.OpenFile(os.Getenv("GBT_OUT"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return 99
	}
	devnull, _ := os.Open(os.DevNull)
	var limits backend.Limits
	var be backend.SessionBackend = bwrap.Detected(os.Getenv("GBT_BWRAP"), os.Getenv("GBT_SELF"))
	if isContainer() {
		cb := container.New(backendKind(), os.Getenv("GITBOX_TEST_IMAGE"), hostcheck.Gather(), nil)
		cb.Executable = os.Getenv("GBT_SELF")
		if err := cb.Detect(context.Background()); err != nil {
			fmt.Fprintln(out, "detect:", err)
			return 97
		}
		be = cb
		l := cfg.Limits
		limits = backend.Limits{MemoryMiB: l.MemoryMiB, CPUs: l.CPUs, Pids: l.Pids}
	}
	code, err := session.Run(context.Background(), session.Params{
		Backend: be, Limits: limits, Config: cfg, Repo: childRepo(),
		Command: []string{"/bin/sh", "-c", os.Getenv("GBT_SCRIPT")}, RuntimeBase: os.Getenv("GBT_BASE"),
		Stdin: devnull, Stdout: out, Stderr: out, Log: logx.New(io.Discard, logx.LevelError),
		GitHubURL: os.Getenv("GBT_GITHUB"),
	})
	if err != nil {
		return 98
	}
	return code
}

// SIGKILL of the supervisor must take the whole sandbox with it (bwrap's
// PDEATHSIG, then the PID namespace), release the workspace lock, and
// leave only runtime state that the next start or --cleanup removes. A
// container outlives its killed supervisor (D-034 k); --cleanup, which
// every start also runs, must remove it.
func TestSupervisorSIGKILLTakesSandboxDown(t *testing.T) {
	e := setup(t)
	if isContainer() {
		containerBackend(t) // skips when no engine is configured
	}
	base, _, err := runtimedir.Base()
	if err != nil {
		t.Skip("no memory-backed runtime directory: ", err)
	}
	root := filepath.Join(filepath.Dir(e.ws), "gitbox", "workspaces")
	outPath := filepath.Join(t.TempDir(), "out")
	os.WriteFile(outPath, nil, 0o600)
	mark := strconv.Itoa(os.Getpid())
	script := fmt.Sprintf("echo unsaved > /workspace/unsaved.txt; sleep 3007.%s & setsid sleep 3008.%s & echo ready; sleep 3009.%s", mark, mark, mark)
	before, _ := runtimedir.List(base)
	gh := newFakeGitHub(t)
	gh.addRepo("octo/crash", false)

	sup := exec.Command(os.Args[0])
	sup.Env = append(os.Environ(), "GBT_SUPERVISOR=1", "GBT_ROOT="+root, "GBT_OUT="+outPath,
		"GBT_BWRAP="+setupBwrap(t), "GBT_SELF="+e.self, "GBT_BASE="+base,
		"GBT_SCRIPT="+script, "GBT_GITHUB="+gh.srv.URL)
	if err := sup.Start(); err != nil {
		t.Fatal(err)
	}
	defer sup.Process.Kill()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if b, _ := os.ReadFile(outPath); strings.Contains(string(b), "ready") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("sandboxed command never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	pattern := "^sleep 300[789]\\." + mark // the sleeps themselves, not shells or bwrap carrying the script
	// "ready" is printed before the shell starts the last sleep, so wait
	// for all three rather than counting once.
	for {
		out, _ := exec.Command("pgrep", "-f", pattern).Output()
		if len(strings.Fields(string(out))) == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected 3 sandbox processes, found %q", out)
		}
		time.Sleep(10 * time.Millisecond)
	}
	sup.Process.Signal(syscall.SIGKILL)
	sup.Wait()

	gone := func() {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			out, _ := exec.Command("pgrep", "-f", pattern).Output()
			if len(strings.TrimSpace(string(out))) == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("sandbox processes survived: %s", out)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if !isContainer() {
		gone()
	}
	m, _ := workspace.NewManager(root)
	wid, _ := workspace.ParseID("octo/crash")
	rel, err := m.Lock(wid)
	if err != nil {
		t.Fatal("workspace lock not released:", err)
	}
	rel()

	after, _ := runtimedir.List(base)
	var left []string
	for _, id := range after {
		if !contains(before, id) {
			left = append(left, id)
		}
	}
	if len(left) != 1 {
		t.Fatalf("expected the dead session's runtime directory, found %v", left)
	}
	// PLAN 9.10: the journal shows the session as interrupted, in this
	// boot.
	got, err := recovery.ScanJournals(m.StateDir)
	boot, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil || len(got) != 1 || got[0].Session != left[0] || got[0].Repo != "octo/crash" || got[0].Mode != runtimedir.ModeIsolated ||
		!got[0].SameBoot(strings.TrimSpace(string(boot))) || got[0].Dirty || got[0].Torn {
		t.Fatalf("interrupted session not found in the journal: %+v %v", got, err)
	}
	// D-071: the mode is recorded in session.json as well as the journal.
	if meta, err := runtimedir.ReadMeta(base, left[0]); err != nil || meta.Mode != runtimedir.ModeIsolated {
		t.Fatalf("session.json mode %q, want isolated: %v", meta.Mode, err)
	}
	out, err := exec.Command(e.self, "--cleanup").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "removed stale session "+left[0]) {
		t.Fatalf("%v\n%s", err, out)
	}
	if isContainer() {
		gone()
		if ps, err := exec.Command(backendKind(), "ps", "--all", "--quiet", "--filter", "name=gitbox-"+left[0]).Output(); err != nil || len(strings.TrimSpace(string(ps))) != 0 {
			t.Fatalf("container left: %q %v", ps, err)
		}
	}

	// PLAN 9.11: the next session of the workspace keeps the dead
	// session's work in a snapshot before its own sandbox starts, tells
	// the user, and resolves the journal.
	os.WriteFile(outPath, nil, 0o600)
	next := exec.Command(os.Args[0])
	next.Env = append(os.Environ(), "GBT_SUPERVISOR=1", "GBT_ROOT="+root, "GBT_OUT="+outPath,
		"GBT_BWRAP="+setupBwrap(t), "GBT_SELF="+e.self, "GBT_BASE="+base,
		"GBT_SCRIPT=echo next-ran", "GBT_GITHUB="+gh.srv.URL)
	if err := next.Run(); err != nil {
		b, _ := os.ReadFile(outPath)
		t.Fatalf("next session: %v\n%s", err, b)
	}
	b, _ := os.ReadFile(outPath)
	store, err := recovery.Open(m.StateDir, "crash")
	if err != nil {
		t.Fatal(err)
	}
	all, err := store.List()
	var kept *recovery.Manifest
	for _, in := range all {
		if in.Status == recovery.StatusOK && in.Session == left[0] {
			kept = in.Manifest
		}
	}
	if err != nil || kept == nil || kept.Reason != recovery.ReasonInterrupted || kept.Consistency != recovery.BestEffort {
		t.Fatalf("no interrupted snapshot of %s: %+v %v\n%s", left[0], all, err, b)
	}
	if snapshotFile(kept, "unsaved.txt") == nil {
		t.Fatalf("the dead session's file is not in %s", kept.ID)
	}
	msg := string(b)
	if !strings.Contains(msg, "the last session of octo/crash") || !strings.Contains(msg, "was interrupted.") ||
		!strings.Contains(msg, "recovery snapshot "+kept.ID) || !strings.Contains(msg, "next-ran") ||
		strings.Index(msg, kept.ID) > strings.Index(msg, "next-ran") {
		t.Fatalf("user not told before the command ran:\n%s", msg)
	}
	if got, err := recovery.ScanJournals(m.StateDir); err != nil || len(got) != 0 {
		t.Fatalf("journal not resolved: %+v %v", got, err)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// privateRuntimeBase is a runtime base of the test's own, so --panic
// cannot reach sessions outside the test.
func privateRuntimeBase(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/dev/shm", "gbt-panic-")
	if err != nil {
		t.Skip("no /dev/shm: ", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	os.Chmod(dir, 0o700)
	base := filepath.Join(dir, "gitbox")
	if err := os.Mkdir(base, 0o700); err != nil {
		t.Fatal(err)
	}
	return base
}

// PLAN 10.1 (D-016): --panic kills every running session at once and
// removes all runtime state, and keeps the workspaces, the recovery store
// and the journals, so the next start keeps each session's work.
func TestPanicStopsEverySession(t *testing.T) {
	e := setup(t)
	removers := map[string]backend.StaleRemover{}
	if isContainer() {
		b := containerBackend(t)
		removers[backendKind()] = b
	}
	base := privateRuntimeBase(t)
	root := filepath.Join(filepath.Dir(e.ws), "gitbox", "workspaces")
	gh := newFakeGitHub(t)
	mark := strconv.Itoa(os.Getpid())
	type child struct {
		cmd  *exec.Cmd
		out  string
		done chan error
	}
	var kids []child
	for i, repo := range []string{"octo/panic1", "octo/panic2"} {
		gh.addRepo(repo, false)
		out := filepath.Join(t.TempDir(), "out")
		os.WriteFile(out, nil, 0o600)
		script := fmt.Sprintf("echo work > /workspace/work.txt; echo ready; sleep 302%d.%s", i, mark)
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "GBT_SUPERVISOR=1", "GBT_ROOT="+root, "GBT_OUT="+out,
			"GBT_BWRAP="+setupBwrap(t), "GBT_SELF="+e.self, "GBT_BASE="+base,
			"GBT_SCRIPT="+script, "GBT_GITHUB="+gh.srv.URL, "GBT_REPO="+repo)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		k := child{cmd: c, out: out, done: make(chan error, 1)}
		go func() { k.done <- c.Wait() }()
		t.Cleanup(func() { c.Process.Kill() })
		kids = append(kids, k)
	}
	deadline := time.Now().Add(20 * time.Second)
	for _, k := range kids {
		for {
			if b, _ := os.ReadFile(k.out); strings.Contains(string(b), "ready") {
				break
			}
			if time.Now().After(deadline) {
				b, _ := os.ReadFile(k.out)
				t.Fatalf("session never started:\n%s", b)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	pattern := "^sleep 302[01]\\." + mark
	for {
		out, _ := exec.Command("pgrep", "-f", pattern).Output()
		if len(strings.Fields(string(out))) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected 2 sandboxed commands, found %q", out)
		}
		time.Sleep(20 * time.Millisecond)
	}

	killed, stale, err := session.Panic(base, removers)
	if err != nil || len(killed) != 2 {
		t.Fatalf("killed %+v err %v", killed, err)
	}
	for _, k := range killed {
		if k.Err != nil {
			t.Fatalf("session %s not stopped: %v", k.ID, k.Err)
		}
	}
	for _, st := range stale {
		if st.Err != nil {
			t.Fatalf("state of %s not removed: %v", st.ID, st.Err)
		}
	}
	for _, k := range kids {
		select {
		case <-k.done:
		case <-time.After(5 * time.Second):
			t.Fatal("a supervisor survived --panic")
		}
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		out, _ := exec.Command("pgrep", "-f", pattern).Output()
		if len(strings.TrimSpace(string(out))) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sandboxed processes survived --panic: %s", out)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if left, _ := runtimedir.List(base); len(left) != 0 {
		t.Fatalf("runtime state left: %v", left)
	}
	m, _ := workspace.NewManager(root)
	for _, name := range []string{"panic1", "panic2"} {
		if b, err := os.ReadFile(filepath.Join(root, name, "work.txt")); err != nil || string(b) != "work\n" {
			t.Fatalf("workspace %s touched: %q %v", name, b, err)
		}
	}
	if got, err := recovery.ScanJournals(m.StateDir); err != nil || len(got) != 2 {
		t.Fatalf("journals of the stopped sessions: %+v %v", got, err)
	}
}
