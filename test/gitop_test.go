//go:build integration

package test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// PLAN 13.1 (D-053): a Git operation runs in its own verified sandbox
// with no network and no sign-in; the host reads a strictly parsed
// answer. A read-only operation leaves the workspace read-only and takes
// no snapshot; a writing one is preceded by a recovery snapshot. An
// operation never creates a workspace.
func TestGitOpInSandbox(t *testing.T) {
	p, msgs, _ := sessionParams(t, "octo/ops")
	p.SignIn = nil
	mgr, _ := workspace.NewManager(p.Config.WorkspaceRoot)
	os.MkdirAll(mgr.StateDir, 0o700)
	ws := filepath.Join(mgr.Root, "ops")

	run := func(write bool) (*gitop.Result, error) {
		req := gitop.Request{Version: gitop.Version, Op: gitop.OpStatus}
		b, _ := json.Marshal(req)
		var out []byte
		p.GitOp = &session.GitOp{Name: "status", Request: b, Write: write, Result: &out}
		code, err := session.Run(context.Background(), p)
		if err != nil || code != 0 {
			t.Fatalf("code %d err %v\n%s", code, err, msgs)
		}
		return gitop.ParseResult(&req, out)
	}

	p.GitOp = &session.GitOp{Name: "status", Request: []byte("{}"), Result: new([]byte)}
	if _, err := session.Run(context.Background(), p); !errors.Is(err, session.ErrNoWorkspace) {
		t.Fatalf("no workspace: %v", err)
	}
	if _, err := os.Stat(ws); !os.IsNotExist(err) {
		t.Fatalf("an operation made a workspace: %v", err)
	}

	os.MkdirAll(ws, 0o700)
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "first"}} {
		c := exec.Command("git", append([]string{"-C", ws, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	os.WriteFile(filepath.Join(ws, "new.txt"), []byte("x\n"), 0o644)
	st := recoveryStore(t, p, "ops")
	before, _ := st.List()

	r, err := run(false)
	if err != nil {
		t.Fatalf("status: %v\n%s", err, msgs)
	}
	if r.Status.Branch != "main" || len(r.Status.Files) != 1 || r.Status.Files[0].Path != "new.txt" {
		t.Fatalf("status = %+v", r.Status)
	}
	if after, _ := st.List(); len(after) != len(before) {
		t.Fatalf("a read-only operation took a snapshot")
	}

	if _, err := run(true); err != nil {
		t.Fatalf("status with write: %v\n%s", err, msgs)
	}
	after, _ := st.List()
	if len(after) != len(before)+1 || after[len(after)-1].Manifest == nil || after[len(after)-1].Manifest.Reason != "before-git-op" {
		t.Fatalf("snapshots before %d after %+v", len(before), after)
	}
}
