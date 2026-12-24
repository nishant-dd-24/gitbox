//go:build !windows && integration

package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
)

// A runtime directory whose supervisor was SIGKILLed is removed by
// `gitbox --cleanup`; a live session's directory is left alone.
func TestCleanupRemovesStaleSessionState(t *testing.T) {
	e := setup(t)
	base, _, err := runtimedir.Base()
	if err != nil {
		t.Skip("no memory-backed runtime directory: ", err)
	}
	// A real process stands in for a crashed supervisor.
	victim := exec.Command("sleep", "300")
	if err := victim.Start(); err != nil {
		t.Fatal(err)
	}
	start, err := runtimedir.ProcessStart(victim.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	staleID, liveID := "5a1e5a1e5a1e5a1e", "11fe11fe11fe11fe"
	for _, id := range []string{staleID, liveID} {
		os.RemoveAll(filepath.Join(base, id))
		d, err := runtimedir.Create(base, id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Remove() })
	}
	stale := &runtimedir.Dir{Path: filepath.Join(base, staleID)}
	stale.WriteMeta(runtimedir.Meta{SessionID: staleID, SupervisorPID: victim.Process.Pid, SupervisorStart: start, Created: time.Now()})
	os.WriteFile(stale.Join("egress.sock"), nil, 0o600)
	live := &runtimedir.Dir{Path: filepath.Join(base, liveID)}
	m, _ := runtimedir.NewMeta(liveID, "", "bwrap")
	live.WriteMeta(m)

	out, err := exec.Command(e.self, "--cleanup").CombinedOutput()
	if err != nil || strings.Contains(string(out), staleID) {
		t.Fatalf("while the supervisor runs: %v\n%s", err, out)
	}
	if _, err := os.Stat(stale.Path); err != nil {
		t.Fatal("state of a running supervisor was removed")
	}

	victim.Process.Kill()
	victim.Wait()
	out, err = exec.Command(e.self, "--cleanup").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "removed stale session "+staleID) {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(stale.Path); !os.IsNotExist(err) {
		t.Fatalf("stale state survived: %v", err)
	}
	if _, err := os.Stat(live.Path); err != nil {
		t.Fatal("live session state removed")
	}
}
