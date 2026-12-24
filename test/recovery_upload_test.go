//go:build !windows && integration

package test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/broker"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// PLAN 12.7 (D-052): an upload session rebuilds the planned commit in
// the sandbox and creates its recovery branch through the broker, with
// the user's workspace nowhere in reach; a second upload is recognised
// and an existing branch is never moved.
func TestRecoveryUploadThroughBroker(t *testing.T) {
	p, msgs, outPath, gh := sessionParamsGH(t, "octo/rescue")
	p.SignIn = gh.flow(t)
	bare := filepath.Join(gh.projects, "octo/rescue.git")
	base := gh.git(bare, "rev-parse", "main")

	mgr, _ := workspace.NewManager(p.Config.WorkspaceRoot)
	os.MkdirAll(mgr.StateDir, 0o700)
	st := recoveryStore(t, p, "rescue")
	ws := t.TempDir()
	os.WriteFile(filepath.Join(ws, "README"), []byte("rescued work\n"), 0o644)
	os.WriteFile(filepath.Join(ws, ".env"), []byte("TOKEN=secret\n"), 0o600)
	os.MkdirAll(filepath.Join(ws, "src"), 0o700)
	os.WriteFile(filepath.Join(ws, "src/new.go"), []byte("package src\n"), 0o644)
	m, err := recovery.Capture(st, ws, []string{"README", ".env", "src/new.go"}, recovery.CaptureOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m.Repo, m.Session, m.Reason, m.Consistency, m.BaseCommit = "octo/rescue", "1a2b3c4d5e6f7089", recovery.ReasonInterrupted, recovery.BestEffort, base
	m.Created = time.Now().UTC()
	if err := st.Commit(m); err != nil {
		t.Fatal(err)
	}
	u, err := recovery.PlanUpload(st, m)
	if err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(t.TempDir(), "upload")
	if err := u.Stage(st, stage); err != nil {
		t.Fatal(err)
	}
	p.Upload = &session.Upload{Dir: stage, Grant: broker.Grant{Ref: u.Ref, Old: strings.Repeat("0", 40), New: string(u.Commit)}}
	before, _ := st.List()

	code, err := session.Run(context.Background(), p)
	out, _ := os.ReadFile(outPath)
	if err != nil || code != recovery.PushDone {
		t.Fatalf("upload: code %d err %v\n%s\n%s", code, err, out, msgs)
	}
	if got := gh.git(bare, "rev-parse", u.Ref); got != string(u.Commit) {
		t.Fatalf("GitHub has %s, planned %s", got, u.Commit)
	}
	if got := gh.git(bare, "ls-tree", "-r", "--name-only", u.Ref); got != "README\nsrc/new.go" {
		t.Fatalf("uploaded files: %q", got)
	}
	if got := gh.git(bare, "rev-parse", "main"); got != base {
		t.Fatal("main moved")
	}
	// No workspace was made and no snapshot taken for the upload.
	if _, err := os.Stat(filepath.Join(mgr.Root, "rescue")); !os.IsNotExist(err) {
		t.Fatalf("an upload session made a workspace: %v", err)
	}
	if after, _ := st.List(); len(after) != len(before) {
		t.Fatalf("snapshots before %d after %d", len(before), len(after))
	}

	// Again: the branch is there with this commit.
	code, err = session.Run(context.Background(), p)
	if err != nil || code != recovery.PushAlready {
		t.Fatalf("second upload: code %d err %v\n%s", code, err, msgs)
	}
	// The branch holding something else is left as it is.
	gh.git(bare, "update-ref", u.Ref, base)
	code, err = session.Run(context.Background(), p)
	if err != nil || code != recovery.PushExists {
		t.Fatalf("over an existing branch: code %d err %v\n%s", code, err, msgs)
	}
	if got := gh.git(bare, "rev-parse", u.Ref); got != base {
		t.Fatal("an existing recovery branch was moved")
	}
}
