//go:build !windows

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

func TestUIRecovery(t *testing.T) {
	cfg, base, m := recoverFixture(t)
	mgr, err := workspace.NewManager(filepath.Join(base, "workspaces"))
	if err != nil {
		t.Fatal(err)
	}
	// Another workspace's snapshot is never shown or reached.
	other, err := recovery.Open(mgr.StateDir, "world")
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	os.WriteFile(filepath.Join(ws, "a"), []byte("a"), 0o644)
	om, err := recovery.Capture(other, ws, []string{"a"}, recovery.CaptureOptions{})
	if err != nil {
		t.Fatal(err)
	}
	om.Repo, om.Session, om.Reason, om.Consistency = "octo/world", "1a2b3c4d5e6f7080", recovery.ReasonInterrupted, recovery.Complete
	if err := other.Commit(om); err != nil {
		t.Fatal(err)
	}

	var notes bytes.Buffer
	u := uiRecoveryOf(mgr, "hello", Env{Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &notes})
	st, err := u.State()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Snapshots) != 1 || st.Snapshots[0].ID != m.ID || !st.Snapshots[0].Usable ||
		st.Snapshots[0].Why != "taken when a session ended" || !strings.HasPrefix(st.Snapshots[0].Summary, "2 files, ") ||
		!strings.Contains(st.Snapshots[0].Summary, "1 look like secrets") {
		t.Fatalf("state %+v", st.Snapshots)
	}
	if _, err := u.Details(om.ID); err == nil {
		t.Fatal("another workspace's snapshot was reached")
	}
	d, err := u.Details(m.ID)
	if err != nil || !strings.Contains(strings.Join(d, "\n"), "src/main.go") {
		t.Fatalf("details %q %v", d, err)
	}
	dest, err := u.Restore(m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "src/main.go")); err != nil || string(b) != "package main\n" {
		t.Fatalf("restored %q %v", b, err)
	}
	if _, err := u.Restore(m.ID); err == nil {
		t.Fatal("restored over an existing folder")
	}
	if err := u.Discard(om.ID); err == nil {
		t.Fatal("another workspace's snapshot was discarded")
	}
	if err := u.Discard(m.ID); err != nil {
		t.Fatal(err)
	}
	if st, _ := u.State(); len(st.Snapshots) != 0 {
		t.Fatalf("still listed: %+v", st.Snapshots)
	}
	_, out, _ := runIn(t, "", "activity", "octo/hello", "--config", cfg)
	if !strings.Contains(out, "Restored recovery snapshot") || !strings.Contains(out, "Discarded recovery snapshot") {
		t.Fatalf("activity %q", out)
	}
	if notes.Len() != 0 {
		t.Errorf("notes %q", notes.String())
	}
}
