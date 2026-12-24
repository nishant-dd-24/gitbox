//go:build !windows && integration

package test

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

func recoveryStore(t *testing.T, p session.Params, repo string) *recovery.Store {
	t.Helper()
	m, err := workspace.NewManager(p.Config.WorkspaceRoot)
	if err != nil {
		t.Fatal(err)
	}
	s, err := recovery.Open(m.StateDir, repo)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func snapshotFile(m *recovery.Manifest, path string) *recovery.Entry {
	for i := range m.Files {
		if m.Files[i].Path == path {
			return &m.Files[i]
		}
	}
	return nil
}

// PLAN 9.6–9.7: when a session ends, the work in its workspace is copied
// into the recovery store. The list comes from git inside a read-only
// sandbox; links are kept as links, ignored and special files are not
// copied, likely secrets are flagged, and the base commit is recorded.
func TestSessionEndSnapshot(t *testing.T) {
	script := `
set -e
cd /workspace
echo work > notes.txt
echo changed >> README
echo SECRET=1 > .env
echo '*.log' > .gitignore
echo noise > build.log
ln -s /etc/passwd outside
mkfifo pipe
mkdir -p src && echo 'package x' > src/x.go
`
	p, msgs, _ := sessionParams(t, "octo/snap", "/bin/sh", "-c", script)
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s", code, err, msgs)
	}
	store := recoveryStore(t, p, "snap")
	all, err := store.List()
	if err != nil || len(all) != 1 || all[0].Status != recovery.StatusOK {
		t.Fatalf("%+v %v\n%s", all, err, msgs)
	}
	m := all[0].Manifest
	if err := store.Verify(m); err != nil {
		t.Fatal(err)
	}
	if m.Reason != recovery.ReasonSessionEnd || m.Consistency != recovery.Complete || m.Repo != "octo/snap" || m.Branch != "main" || len(m.BaseCommit) != 40 {
		t.Fatalf("%+v", m)
	}
	for _, want := range []string{"notes.txt", "README", ".gitignore", "src/x.go"} {
		if snapshotFile(m, want) == nil {
			t.Errorf("%s not captured", want)
		}
	}
	e := snapshotFile(m, "notes.txt")
	if e != nil {
		r, err := store.OpenBlob(e.Blob)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil || string(b) != "work\n" {
			t.Fatalf("notes.txt holds %q %v", b, err)
		}
	}
	if l := snapshotFile(m, "outside"); l == nil || l.Type != "symlink" || l.Link != "/etc/passwd" || l.Blob != "" {
		t.Fatalf("link captured as %+v", l)
	}
	if s := snapshotFile(m, ".env"); s == nil || !s.Sensitive {
		t.Fatalf(".env captured as %+v", s)
	}
	if snapshotFile(m, "build.log") != nil {
		t.Error("ignored file captured")
	}
	// git does not list special files.
	if snapshotFile(m, "pipe") != nil {
		t.Error("FIFO captured")
	}
	if !strings.Contains(msgs.String(), "recovery snapshot "+m.ID) {
		t.Errorf("snapshot not logged:\n%s", msgs)
	}
	if !strings.Contains(msgs.String(), "CLEANING -> DESTROYED (cleanup verified)") {
		t.Errorf("cleanup not verified:\n%s", msgs)
	}
	// A session that ended cleanly leaves no journal (PLAN 9.10).
	wm, _ := workspace.NewManager(p.Config.WorkspaceRoot)
	if ents, err := os.ReadDir(recovery.JournalDir(wm.StateDir)); err != nil || len(ents) != 0 {
		t.Fatalf("journals left: %v %v", ents, err)
	}
}

// The default workspace has no repository: its files are walked.
func TestSessionEndSnapshotWithoutRepository(t *testing.T) {
	p, msgs, _ := sessionParams(t, "", "/bin/sh", "-c", "echo draft > /workspace/draft.txt; mkfifo /workspace/pipe; ln -s /etc/shadow /workspace/shadow")
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s", code, err, msgs)
	}
	all, err := recoveryStore(t, p, workspace.DefaultName).List()
	if err != nil || len(all) != 1 || all[0].Status != recovery.StatusOK {
		t.Fatalf("%+v %v\n%s", all, err, msgs)
	}
	m := all[0].Manifest
	if snapshotFile(m, "draft.txt") == nil || m.BaseCommit != "" || m.Repo != workspace.DefaultName {
		t.Fatalf("%+v", m)
	}
	if l := snapshotFile(m, "shadow"); l == nil || l.Type != "symlink" || l.Link != "/etc/shadow" {
		t.Fatalf("link captured as %+v", l)
	}
	// The walk lists the FIFO; the host refuses to read it.
	skipped := false
	for _, s := range m.Skipped {
		skipped = skipped || s.Path == "pipe"
	}
	if snapshotFile(m, "pipe") != nil || !skipped {
		t.Fatalf("FIFO: %+v", m)
	}
}

// D-060: recovery.enabled false keeps no copies, and says so.
func TestSessionRecoveryOff(t *testing.T) {
	p, msgs, _ := sessionParams(t, "", "/bin/sh", "-c", "echo draft > /workspace/draft.txt")
	p.Config.Recovery.Enabled = false
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s", code, err, msgs)
	}
	all, err := recoveryStore(t, p, workspace.DefaultName).List()
	if err != nil || len(all) != 0 {
		t.Fatalf("snapshots %+v %v", all, err)
	}
	if !strings.Contains(msgs.String(), "recovery.enabled is false") {
		t.Fatalf("not told:\n%s", msgs)
	}
}

// A lister that fails leaves the session's result alone: the work is still
// in the workspace, and the user is told that no copy was saved.
func TestSessionEndSnapshotFailureReported(t *testing.T) {
	// A .git directory that git cannot read makes the lister fail.
	p, msgs, _ := sessionParams(t, "", "/bin/sh", "-c", "mkdir -p /workspace/.git && echo x > /workspace/f && echo junk > /workspace/.git/HEAD")
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s", code, err, msgs)
	}
	if !strings.Contains(msgs.String(), "gitbox: recovery snapshot NOT saved: listing the workspace:") {
		t.Fatalf("failure not reported:\n%s", msgs)
	}
	if all, _ := recoveryStore(t, p, workspace.DefaultName).List(); len(all) != 0 {
		t.Fatalf("%+v", all)
	}
	if !strings.Contains(msgs.String(), "CLEANING -> DESTROYED (cleanup verified)") {
		t.Errorf("cleanup not verified:\n%s", msgs)
	}
}

// With the session cgroup, the lister starts in it after the session's
// processes were killed, and the cgroup is still removed afterwards.
func TestSessionEndSnapshotInCgroup(t *testing.T) {
	p, _ := cgroupParams(t, "/bin/sh", "-c", "echo kept > /workspace/kept.txt")
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v", code, err)
	}
	all, err := recoveryStore(t, p, workspace.DefaultName).List()
	if err != nil || len(all) != 1 || all[0].Status != recovery.StatusOK || snapshotFile(all[0].Manifest, "kept.txt") == nil {
		t.Fatalf("%+v %v", all, err)
	}
}

// PLAN 9.8: while the command runs, the workspace is copied periodically
// (best-effort, since files may change meanwhile); a copy equal to the
// previous one is not written, and the copy at the end is skipped when
// nothing changed since the last periodic one.
func TestPeriodicSnapshots(t *testing.T) {
	script := `
echo one > /workspace/f
sleep 1.5
echo two > /workspace/f
sleep 1.5
`
	p, msgs, _ := sessionParams(t, "", "/bin/sh", "-c", script)
	// The interval comes from the configuration (D-060); Validate keeps
	// a real one at 30s or more, so it is set directly here.
	p.Config.Recovery.SnapshotInterval = "400ms"
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s", code, err, msgs)
	}
	all, err := recoveryStore(t, p, workspace.DefaultName).List()
	if err != nil {
		t.Fatal(err)
	}
	var periodic []*recovery.Manifest
	for _, i := range all {
		if i.Status != recovery.StatusOK {
			t.Fatalf("%+v", i)
		}
		switch i.Manifest.Reason {
		case recovery.ReasonPeriodic:
			if i.Manifest.Consistency != recovery.BestEffort {
				t.Fatalf("periodic snapshot marked %s", i.Manifest.Consistency)
			}
			periodic = append(periodic, i.Manifest)
		case recovery.ReasonSessionEnd:
			t.Fatalf("end snapshot written although nothing changed after the last periodic one:\n%s", msgs)
		}
	}
	// About seven ticks over two contents: a snapshot only when the
	// content changed (two, or more if a tick met a write half-done).
	if len(periodic) < 2 || len(periodic) > 4 {
		t.Fatalf("%d periodic snapshots:\n%s", len(periodic), msgs)
	}
	for i := 1; i < len(periodic); i++ {
		if periodic[i].TreeDigest == periodic[i-1].TreeDigest {
			t.Fatalf("unchanged snapshot written:\n%s", msgs)
		}
	}
}
