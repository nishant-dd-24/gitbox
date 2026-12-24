//go:build !windows

package recovery

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "HOME="+dir,
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// uploadFixture: a remote with one commit, and a snapshot of a workspace
// that started from it.
func uploadFixture(t *testing.T) (st *Store, m *Manifest, remote string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	src := t.TempDir()
	runGit(t, src, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(src, "README"), []byte("hello\n"), 0o644)
	os.WriteFile(filepath.Join(src, ".env"), []byte("TRACKED=1\n"), 0o644)
	runGit(t, src, "add", "README", ".env")
	runGit(t, src, "commit", "-q", "-m", "first")
	base := runGit(t, src, "rev-parse", "HEAD")
	remote = filepath.Join(t.TempDir(), "remote.git")
	runGit(t, src, "clone", "-q", "--bare", src, remote)

	st, err := Open(filepath.Join(t.TempDir(), "state"), "hello")
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	write := func(p, s string, mode os.FileMode) {
		os.MkdirAll(filepath.Dir(filepath.Join(ws, p)), 0o700)
		os.WriteFile(filepath.Join(ws, p), []byte(s), mode)
		os.Chmod(filepath.Join(ws, p), mode)
	}
	write("README", "hello, changed\n", 0o644)
	write(".env", "TOKEN=secret\n", 0o600)
	write("src/main.go", "package main\n", 0o644)
	write("bin/run", "#!/bin/sh\n", 0o755)
	write("bad\x1bname", "x\n", 0o644)
	write(".GIT. /x", "y\n", 0o644)
	os.Symlink("README", filepath.Join(ws, "link"))
	os.Symlink("README", filepath.Join(ws, ".gitmodules"))
	m, err = Capture(st, ws, []string{"README", ".env", "src/main.go", "bin/run", "bad\x1bname", ".GIT. /x", "link", ".gitmodules"}, CaptureOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m.Repo, m.Session, m.Reason, m.Consistency, m.BaseCommit = "octo/hello", "1a2b3c4d5e6f7089", ReasonSessionEnd, Complete, base
	m.Created = time.Date(2026, 12, 15, 20, 47, 34, 0, time.UTC)
	m.Skipped = append(m.Skipped, Skipped{"big.bin", "larger than the limit"})
	if err := st.Commit(m); err != nil {
		t.Fatal(err)
	}
	return st, m, "file://" + remote
}

func TestPlanUpload(t *testing.T) {
	st, m, _ := uploadFixture(t)
	u, err := PlanUpload(st, m)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range u.Files {
		got = append(got, f.Mode+" "+f.Path)
	}
	want := []string{"100644 README", "100755 bin/run", "120000 link", "100644 src/main.go"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("files %v, want %v", got, want)
	}
	left := map[string]string{}
	for _, l := range u.Left {
		left[l.Path] = l.Why
	}
	for p, why := range map[string]string{".env": whySensitive, "bad\x1bname": whyControl, ".GIT. /x": whyName, ".gitmodules": whyName} {
		if left[p] != why {
			t.Errorf("%q left out as %q, want %q", p, left[p], why)
		}
	}
	if !strings.HasPrefix(left["big.bin"], "not in the snapshot") {
		t.Errorf("skipped file: %q", left["big.bin"])
	}
	if u.Branch() != "gitbox/recovery/1a2b3c4d5e6f7089/"+m.ID || u.Base != m.BaseCommit {
		t.Fatalf("branch %s base %s", u.Branch(), u.Base)
	}
	// The same snapshot always plans the same commit.
	again, _ := PlanUpload(st, m)
	if again.Commit != u.Commit {
		t.Fatal("planning is not deterministic")
	}
	for _, bad := range []string{"x\x1b", "a/.git/b"} {
		if strings.Contains(u.Message, bad) {
			t.Fatalf("message holds %q", bad)
		}
	}

	m2 := *m
	m2.BaseCommit = strings.Repeat("a", 64)
	if _, err := PlanUpload(st, &m2); !errors.Is(err, ErrSHA256) {
		t.Fatalf("SHA-256 base: %v", err)
	}
	m2.BaseCommit, m2.Repo = "", "default"
	if _, err := PlanUpload(st, &m2); err == nil {
		t.Fatal("default workspace accepted")
	}
}

// The plan is rebuilt by real git, pushed, and found on the remote with
// exactly the planned id and contents; a second push is recognised.
func TestPushUpload(t *testing.T) {
	st, m, remote := uploadFixture(t)
	u, err := PlanUpload(st, m)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "upload")
	if err := u.Stage(st, dir); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	code, err := push(remote, dir, t.TempDir(), &out)
	if code != PushDone || err != nil {
		t.Fatalf("push: %d %v\n%s", code, err, out.String())
	}
	bare := strings.TrimPrefix(remote, "file://")
	if got := runGit(t, bare, "rev-parse", u.Ref); got != string(u.Commit) {
		t.Fatalf("remote has %s, planned %s", got, u.Commit)
	}
	runGit(t, bare, "fsck", "--strict")
	if p := runGit(t, bare, "rev-parse", u.Ref+"^"); p != m.BaseCommit {
		t.Fatalf("parent %s", p)
	}
	files := strings.Split(runGit(t, bare, "ls-tree", "-r", "--name-only", u.Ref), "\n")
	sort.Strings(files)
	if strings.Join(files, ",") != "README,bin/run,link,src/main.go" {
		t.Fatalf("tree: %v", files)
	}
	if got := runGit(t, bare, "show", u.Ref+":README"); got != "hello, changed" {
		t.Fatalf("README: %q", got)
	}

	code, err = push(remote, dir, t.TempDir(), &out)
	if code != PushAlready || err != nil {
		t.Fatalf("second push: %d %v", code, err)
	}
	// The branch holding something else is never overwritten.
	runGit(t, bare, "update-ref", u.Ref, m.BaseCommit)
	code, err = push(remote, dir, t.TempDir(), &out)
	if code != PushExists || err == nil {
		t.Fatalf("existing branch: %d %v", code, err)
	}
	if got := runGit(t, bare, "rev-parse", u.Ref); got != m.BaseCommit {
		t.Fatal("the existing branch was changed")
	}
}

// A plan that does not match its blobs is refused before anything is
// pushed.
func TestPushRefusesTamperedPlan(t *testing.T) {
	st, m, remote := uploadFixture(t)
	u, err := PlanUpload(st, m)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "upload")
	if err := u.Stage(st, dir); err != nil {
		t.Fatal(err)
	}
	blob := filepath.Join(dir, "blobs", string(u.Files[0].ID))
	os.Chmod(blob, 0o600)
	os.WriteFile(blob, []byte("tampered\n"), 0o600)
	code, err := push(remote, dir, t.TempDir(), &bytes.Buffer{})
	if code != PushFailed || err == nil || !strings.Contains(err.Error(), "does not match its contents") {
		t.Fatalf("tampered blob: %d %v", code, err)
	}
	bare := strings.TrimPrefix(remote, "file://")
	if out := runGit(t, bare, "for-each-ref", "refs/heads/gitbox"); out != "" {
		t.Fatalf("something was pushed: %s", out)
	}
	if PushMain([]string{"https://example.com/x.git", dir}) != PushFailed {
		t.Fatal("a remote other than the broker was accepted")
	}
}
