//go:build !windows

package session

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
)

func startSleep(t *testing.T) *exec.Cmd {
	t.Helper()
	c := exec.Command("sleep", "60")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { c.Wait(); close(done) }()
	t.Cleanup(func() { c.Process.Kill(); <-done })
	return c
}

func TestKillSupervisor(t *testing.T) {
	c := startSleep(t)
	start, err := runtimedir.ProcessStart(c.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	m := runtimedir.Meta{SupervisorPID: c.Process.Pid, SupervisorStart: start}
	if err := killSupervisor(m, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if runtimedir.ProcessRunning(c.Process.Pid, start) {
		t.Fatal("still running")
	}
}

// A PID whose start time differs from the record belongs to another
// process now: it is never signalled.
func TestKillSupervisorReusedPID(t *testing.T) {
	c := startSleep(t)
	start, _ := runtimedir.ProcessStart(c.Process.Pid)
	m := runtimedir.Meta{SupervisorPID: c.Process.Pid, SupervisorStart: start + 1}
	if err := killSupervisor(m, time.Second); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if !runtimedir.ProcessRunning(c.Process.Pid, start) {
		t.Fatal("an unrelated process was killed")
	}
}

func TestKillSupervisorGone(t *testing.T) {
	c := exec.Command("true")
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	if err := killSupervisor(runtimedir.Meta{SupervisorPID: c.Process.Pid, SupervisorStart: 1}, time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestProcessUID(t *testing.T) {
	if uid, err := processUID(os.Getpid()); err != nil || uid != os.Getuid() {
		t.Fatalf("%d %v", uid, err)
	}
}
