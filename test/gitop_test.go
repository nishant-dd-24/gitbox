//go:build !windows && integration

package test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

	gitboxMakes(t, mgr.Root, "octo/ops")
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "first"}} {
		c := exec.Command("git", append([]string{"-C", ws, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	// Another owner's repository of the same name is not this workspace.
	other := p
	other.Repo = "other/ops"
	other.GitOp = &session.GitOp{Name: "status", Request: []byte("{}"), Result: new([]byte)}
	if _, err := session.Run(context.Background(), other); !errors.Is(err, workspace.ErrConflict) {
		t.Fatalf("another owner's operation: %v", err)
	}

	os.WriteFile(filepath.Join(ws, "new.txt"), []byte("x\n"), 0o644)
	st := recoveryStore(t, p, "ops")
	before, _ := st.List()

	// PLAN 15.5: the interface hears how the sandbox was taken apart.
	var teardown []session.TeardownReport
	p.Teardown = func(r session.TeardownReport) { teardown = append(teardown, r) }
	r, err := run(false)
	if err != nil {
		t.Fatalf("status: %v\n%s", err, msgs)
	}
	p.Teardown = nil
	if len(teardown) != 1 || teardown[0].What != "status" || !teardown[0].Destroyed {
		t.Fatalf("teardown %+v", teardown)
	}
	states := map[string]string{}
	for _, s := range teardown[0].Steps {
		states[s.Name] = s.State
	}
	for _, name := range []string{"terminate sandbox", "remove runtime directory", "release workspace lock"} {
		if states[name] != "done" {
			t.Errorf("teardown step %q: %q in %+v", name, states[name], teardown[0].Steps)
		}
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

	// PLAN 13.7, addendum §10.1: with no recovery snapshot possible, a
	// writing operation does not run.
	os.Chmod(st.Dir(), 0o750)
	defer os.Chmod(st.Dir(), 0o700)
	req := gitop.Request{Version: gitop.Version, Op: gitop.OpDiscard, Paths: []string{"new.txt"}}
	b, _ := json.Marshal(req)
	var out []byte
	p.GitOp = &session.GitOp{Name: "discard", Request: b, Write: true, Result: &out}
	if _, err := session.Run(context.Background(), p); err == nil || !strings.Contains(err.Error(), "not run") {
		t.Fatalf("discard with no snapshot: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws, "new.txt")); err != nil {
		t.Fatalf("a write ran without a snapshot: %v", err)
	}
	if _, err := run(false); err != nil {
		t.Fatalf("a read needs no snapshot: %v", err)
	}

	// D-060: with recovery turned off in the configuration, writes are
	// refused for the same reason, and say why; reads still run.
	os.Chmod(st.Dir(), 0o700)
	p.Config.Recovery.Enabled = false
	defer func() { p.Config.Recovery.Enabled = true }()
	p.GitOp = &session.GitOp{Name: "discard", Request: b, Write: true, Result: &out}
	if _, err := session.Run(context.Background(), p); err == nil || !strings.Contains(err.Error(), "recovery.enabled") {
		t.Fatalf("discard with recovery off: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws, "new.txt")); err != nil {
		t.Fatalf("a write ran with recovery off: %v", err)
	}
	if _, err := run(false); err != nil {
		t.Fatalf("a read with recovery off: %v", err)
	}
	if now, _ := st.List(); len(now) != len(after) {
		t.Fatalf("a snapshot was taken with recovery off")
	}
}

// PLAN 13.9 (D-059): rearranging runs git rebase in the sandbox, with
// the steps handed to Git through its sequence editor, and keeps the
// branch as it was.
func TestGitOpRearrangeInSandbox(t *testing.T) {
	p, msgs, _ := sessionParams(t, "octo/arrange")
	p.SignIn = nil
	mgr, _ := workspace.NewManager(p.Config.WorkspaceRoot)
	os.MkdirAll(mgr.StateDir, 0o700)
	ws := gitboxMakes(t, mgr.Root, "octo/arrange")
	git := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", ws, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "first")
	base := git("rev-parse", "HEAD")
	var ids []string
	for _, name := range []string{"a", "b", "c"} {
		os.WriteFile(filepath.Join(ws, name+".txt"), []byte(name+"\n"), 0o644)
		git("add", name+".txt")
		git("commit", "-q", "-m", "Add "+name)
		ids = append(ids, git("rev-parse", "HEAD"))
	}
	req := gitop.Request{Version: gitop.Version, Op: gitop.OpRebase, Rev: base,
		Identity: &gitop.Identity{Name: "t", Email: "t@example.com"},
		Steps:    []gitop.Step{{Action: gitop.StepPick, ID: ids[2]}, {Action: gitop.StepPick, ID: ids[0]}, {Action: gitop.StepFixup, ID: ids[1]}}}
	b, _ := json.Marshal(req)
	var out []byte
	p.GitOp = &session.GitOp{Name: "rebase", Request: b, Write: true, Result: &out}
	if code, err := session.Run(context.Background(), p); err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s", code, err, msgs)
	}
	r, err := gitop.ParseResult(&req, out)
	if err != nil || r.Combined.New == "" || r.Combined.Old != ids[2] {
		t.Fatalf("rebase: %+v %v\n%s", r, err, msgs)
	}
	if got := git("log", "--format=%s", base+"..HEAD"); got != "Add a\nAdd c" {
		t.Fatalf("after: %q", got)
	}
	if git("rev-parse", gitop.RewrittenRef("main", ids[2])) != ids[2] {
		t.Fatal("the branch as it was is not kept")
	}
}

// PLAN 13.4 (D-054): a network operation signs in and reaches GitHub only
// through the session's broker: an upload is never forced, the broker's
// push policy still holds, and getting the latest only fast-forwards.
func TestGitOpNetwork(t *testing.T) {
	p, msgs, _, gh := sessionParamsGH(t, "octo/net")
	p.SignIn = gh.flow(t)
	bare := filepath.Join(gh.projects, "octo/net.git")
	mgr, _ := workspace.NewManager(p.Config.WorkspaceRoot)
	os.MkdirAll(mgr.StateDir, 0o700)
	ws := gitboxMakes(t, mgr.Root, "octo/net") // empty: the host clones into it
	hostGit := func(dir string, args ...string) string {
		c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	hostGit(filepath.Dir(ws), "clone", "-q", bare, ws)

	op := func(req gitop.Request) (*gitop.Result, error) {
		t.Helper()
		req.Version = gitop.Version
		b, _ := json.Marshal(req)
		var out []byte
		p.GitOp = &session.GitOp{Name: req.Op, Request: b, Write: true, Network: true, Result: &out}
		code, err := session.Run(context.Background(), p)
		if err != nil || code != 0 {
			t.Fatalf("%s: code %d err %v\n%s", req.Op, code, err, msgs)
		}
		return gitop.ParseResult(&req, out)
	}

	os.WriteFile(filepath.Join(ws, "ours.txt"), []byte("ours\n"), 0o644)
	hostGit(ws, "add", "ours.txt")
	hostGit(ws, "commit", "-q", "-m", "ours")
	ours := hostGit(ws, "rev-parse", "HEAD")
	if r, err := op(gitop.Request{Op: gitop.OpPush, Branch: "main"}); err != nil || r.Moved.New != ours {
		t.Fatalf("upload: %+v %v\n%s", r, err, msgs)
	}
	if got := gh.git(bare, "rev-parse", "main"); got != ours {
		t.Fatalf("GitHub main %s, want %s", got, ours)
	}

	// Someone else uploads; ours is refused, theirs is fetched and taken.
	other := t.TempDir()
	hostGit(other, "clone", "-q", bare, ".")
	os.WriteFile(filepath.Join(other, "theirs.txt"), []byte("theirs\n"), 0o644)
	hostGit(other, "add", "theirs.txt")
	hostGit(other, "commit", "-q", "-m", "theirs")
	hostGit(other, "push", "-q", "origin", "main")
	theirs := hostGit(other, "rev-parse", "HEAD")
	if r, err := op(gitop.Request{Op: gitop.OpFetch}); err != nil || len(r.Branches.Branches) == 0 {
		t.Fatalf("fetch: %+v %v", r, err)
	}
	if got := hostGit(ws, "rev-parse", "origin/main"); got != theirs {
		t.Fatalf("origin/main %s after fetch, want %s", got, theirs)
	}
	if r, err := op(gitop.Request{Op: gitop.OpPull, Branch: "main"}); err != nil || r.Moved.New != theirs {
		t.Fatalf("get latest: %+v %v\n%s", r, err, msgs)
	}
	if _, err := os.Stat(filepath.Join(ws, "theirs.txt")); err != nil {
		t.Fatal("their file did not arrive")
	}

	// The broker's policy still holds for the helper's uploads.
	hostGit(ws, "branch", "gitbox/recovery/x")
	if _, err := op(gitop.Request{Op: gitop.OpPush, Branch: "gitbox/recovery/x"}); !errors.Is(err, gitop.ErrMalformed) {
		var e *gitop.Error
		if !errors.As(err, &e) || e.Kind != gitop.ErrGitFailed || !strings.Contains(e.Detail, "refused") {
			t.Fatalf("push to a recovery branch: %v", err)
		}
	} else {
		t.Fatalf("push to a recovery branch: %v", err)
	}
	if out := gh.git(bare, "branch", "--list", "gitbox/*"); out != "" {
		t.Fatalf("a recovery branch was created: %q", out)
	}
}
