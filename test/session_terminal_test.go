//go:build !windows && integration

package test

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/pty"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/session"
)

// hostTerminal is a pty standing in for the user's terminal: the session
// gets the slave as stdin/stdout, the test drives the master.
type hostTerminal struct {
	master, slave *os.File
	out           syncBuffer
}

func newHostTerminal(t *testing.T) *hostTerminal {
	m, s, err := pty.Open()
	if err != nil {
		t.Skip("no pty:", err)
	}
	// A pollable master, so Close interrupts the reader below and really
	// closes the terminal (a blocked Read would otherwise defer the close).
	fd, err := syscall.Dup(int(m.Fd()))
	m.Close()
	if err != nil {
		t.Fatal(err)
	}
	syscall.CloseOnExec(fd)
	syscall.SetNonblock(fd, true)
	m = os.NewFile(uintptr(fd), "host-terminal-master")
	h := &hostTerminal{master: m, slave: s}
	t.Cleanup(func() { m.Close(); s.Close() })
	go io.Copy(&h.out, m)
	return h
}

func (h *hostTerminal) waitFor(t *testing.T, s string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(h.out.String(), s) {
		if time.Now().After(deadline) {
			t.Fatalf("terminal never showed %q:\n%q", s, h.out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// logOnFailure shows the session's log when the test fails while the
// session still runs (waitFor gives up before Run returns).
func logOnFailure(t *testing.T, msgs fmt.Stringer) {
	t.Cleanup(func() {
		if t.Failed() {
			time.Sleep(time.Second) // let Run report how it ended
			t.Logf("session log:\n%s", msgs)
		}
	})
}

type runResult struct {
	code int
	err  error
}

func runAsync(p session.Params) chan runResult {
	ch := make(chan runResult, 1)
	go func() {
		code, err := session.Run(context.Background(), p)
		ch <- runResult{code, err}
	}()
	return ch
}

func waitRun(t *testing.T, ch chan runResult) runResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(20 * time.Second):
		t.Fatal("session did not end")
	}
	return runResult{}
}

func TestSessionTerminalRelayResizeAndRestore(t *testing.T) {
	h := newHostTerminal(t)
	pty.SetSize(h.slave.Fd(), pty.Size{Rows: 30, Cols: 100})
	before, err := pty.GetMode(h.slave.Fd())
	if err != nil {
		t.Fatal(err)
	}
	var st syscall.Stat_t
	syscall.Fstat(int(h.slave.Fd()), &st)
	host := fmt.Sprintf("%d:%d", st.Dev, st.Ino)
	p, msgs, _ := sessionParams(t, "octo/term", "/bin/sh", "-c",
		`echo "dev=$(stat -L -c %d:%i /proc/self/fd/0) size=$(stty size)"; echo ready; `+
			`while [ "$(stty size)" != "50 150" ]; do sleep 0.05; done; echo resized; read x; echo got-$x; exit 7`)
	p.Stdin, p.Stdout = h.slave, h.slave
	logOnFailure(t, msgs)
	ch := runAsync(p)
	h.waitFor(t, "ready")
	if raw, _ := pty.GetMode(h.slave.Fd()); raw.Lflag&syscall.ICANON != 0 {
		t.Error("host terminal not in raw mode while the session runs")
	}
	pty.SetSize(h.slave.Fd(), pty.Size{Rows: 50, Cols: 150})
	syscall.Kill(os.Getpid(), syscall.SIGWINCH)
	h.waitFor(t, "resized")
	h.master.Write([]byte("hello\r"))
	r := waitRun(t, ch)
	if r.err != nil || r.code != 7 {
		t.Fatalf("code %d err %v\n%s\n%q", r.code, r.err, msgs, h.out.String())
	}
	out := h.out.String()
	if !strings.Contains(out, "size=30 100") || !strings.Contains(out, "got-hello") {
		t.Errorf("terminal output:\n%q", out)
	}
	if strings.Contains(out, "dev="+host+" ") {
		t.Errorf("the sandbox got the host terminal: %q", out)
	}
	if after, _ := pty.GetMode(h.slave.Fd()); *after != *before {
		t.Error("host terminal mode not restored")
	}
	if !strings.Contains(msgs.String(), "CLEANING -> DESTROYED (cleanup verified)") {
		t.Errorf("cleanup not verified:\n%s", msgs)
	}
}

// PLAN 9.9: when the sandbox itself dies (its init killed from outside),
// the session ends, cleanup completes and the work is kept.
func TestSessionEndSnapshotAfterSandboxCrash(t *testing.T) {
	mark := "3011." + strconv.Itoa(os.Getpid())
	p, msgs, outPath := sessionParams(t, "octo/crashed", "/bin/sh", "-c", "echo draft > /workspace/draft.txt; echo ready; sleep "+mark)
	ch := runAsync(p)
	deadline := time.Now().Add(10 * time.Second)
	var init int
	for init == 0 {
		if b, _ := os.ReadFile(outPath); strings.Contains(string(b), "ready") {
			out, _ := exec.Command("pgrep", "-f", "^sleep "+mark).Output()
			if f := strings.Fields(string(out)); len(f) == 1 {
				pid, _ := strconv.Atoi(f[0])
				init = sandboxInit(pid)
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("sandbox never started, or its init not found\n%s", msgs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	syscall.Kill(init, syscall.SIGKILL)
	r := waitRun(t, ch)
	t.Logf("exit status %d", r.code)
	if r.code == 0 {
		t.Fatalf("a crashed sandbox reported success: %d %v\n%s", r.code, r.err, msgs)
	}
	if !strings.Contains(msgs.String(), "CLEANING -> DESTROYED (cleanup verified)") {
		t.Errorf("cleanup not verified:\n%s", msgs)
	}
	endSnapshotHolds(t, p, "crashed", "draft.txt")
}

// sandboxInit walks up from pid to Gitbox's init inside the sandbox.
func sandboxInit(pid int) int {
	for i := 0; i < 10 && pid > 1; i++ {
		cmd, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if strings.Contains(string(cmd), "__init") {
			return pid
		}
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			return 0
		}
		s := string(stat)
		f := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
		if len(f) < 2 {
			return 0
		}
		pid, _ = strconv.Atoi(f[1])
	}
	return 0
}

func TestSessionEndsWhenTerminalCloses(t *testing.T) {
	h := newHostTerminal(t)
	p, msgs, _ := sessionParams(t, "octo/hangup", "/bin/sh", "-c", "echo draft > /workspace/draft.txt; echo ready; sleep 300")
	p.Stdin, p.Stdout = h.slave, h.slave
	logOnFailure(t, msgs)
	ch := runAsync(p)
	h.waitFor(t, "ready")
	start := time.Now()
	h.master.Close() // the user's terminal window goes away
	r := waitRun(t, ch)
	if r.err != nil || r.code != 129 {
		t.Fatalf("code %d err %v\n%s", r.code, r.err, msgs)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("session took %v to end after terminal closure", d)
	}
	for _, want := range []string{"terminal closed", "CLEANING -> DESTROYED (cleanup verified)"} {
		if !strings.Contains(msgs.String(), want) {
			t.Errorf("missing %q in\n%s", want, msgs)
		}
	}
	// PLAN 9.9: the work is kept when the terminal goes away.
	endSnapshotHolds(t, p, "hangup", "draft.txt")
}

// endSnapshotHolds checks that the workspace's only snapshot is a
// session-end snapshot holding path.
func endSnapshotHolds(t *testing.T, p session.Params, repo, path string) {
	t.Helper()
	all, err := recoveryStore(t, p, repo).List()
	if err != nil || len(all) != 1 || all[0].Status != recovery.StatusOK ||
		all[0].Manifest.Reason != recovery.ReasonSessionEnd || snapshotFile(all[0].Manifest, path) == nil {
		t.Fatalf("no session-end snapshot holding %s: %+v %v", path, all, err)
	}
}

func TestSessionEndsOnSIGTERM(t *testing.T) {
	p, msgs, outPath := sessionParams(t, "octo/sigterm", "/bin/sh", "-c", "echo draft > /workspace/draft.txt; echo ready; sleep 300")
	ch := runAsync(p)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if b, _ := os.ReadFile(outPath); strings.Contains(string(b), "ready") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("command never started\n%s", msgs)
		}
		time.Sleep(10 * time.Millisecond)
	}
	syscall.Kill(os.Getpid(), syscall.SIGTERM)
	r := waitRun(t, ch)
	if r.err != nil || r.code != 143 {
		t.Fatalf("code %d err %v\n%s", r.code, r.err, msgs)
	}
	if !strings.Contains(msgs.String(), "CLEANING -> DESTROYED (cleanup verified)") {
		t.Errorf("cleanup not verified:\n%s", msgs)
	}
	endSnapshotHolds(t, p, "sigterm", "draft.txt")
}
