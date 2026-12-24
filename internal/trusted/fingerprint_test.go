//go:build !windows

package trusted

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

func openedRepo(t *testing.T) *Repo {
	t.Helper()
	dir := newRepo(t, filepath.Join(t.TempDir(), "app"))
	commit(t, dir, "a.txt")
	r, err := Open(dir, Places{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func state(t *testing.T, r *Repo) string {
	t.Helper()
	s, err := r.State()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestStateSeesGitChanges: each part of the state changes the digest,
// and reading it, or a status that takes no locks, does not.
func TestStateSeesGitChanges(t *testing.T) {
	r := openedRepo(t)
	dir := r.Path
	s := state(t, r)
	if again := state(t, r); again != s {
		t.Fatal("reading the state twice gave two digests")
	}
	quiet := exec.Command("git", "-C", dir, "status", "--porcelain")
	quiet.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := quiet.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if state(t, r) != s {
		t.Fatal("a status that takes no locks changed the state")
	}
	changes := []struct {
		name string
		do   func(t *testing.T)
	}{
		{"a checkpoint on the branch", func(t *testing.T) { commit(t, dir, "b.txt") }},
		{"another branch checked out", func(t *testing.T) { hostGit(t, dir, "switch", "-q", "-c", "other") }},
		{"refs packed", func(t *testing.T) { hostGit(t, dir, "pack-refs", "--all") }},
		{"a file staged", func(t *testing.T) {
			os.WriteFile(filepath.Join(dir, "c.txt"), []byte("c\n"), 0o644)
			hostGit(t, dir, "add", "c.txt")
		}},
		{"a merge in progress", func(t *testing.T) {
			os.WriteFile(filepath.Join(r.GitDir, "MERGE_HEAD"), []byte(hostGit(t, dir, "rev-parse", "HEAD")+"\n"), 0o644)
		}},
		{"a rebase in progress", func(t *testing.T) { os.Mkdir(filepath.Join(r.GitDir, "rebase-merge"), 0o755) }},
	}
	for _, c := range changes {
		c.do(t)
		now := state(t, r)
		if now == s {
			t.Fatalf("%s did not change the state", c.name)
		}
		s = now
	}
}

// TestStateFollowsNoLink: a symbolic link in .git is stamped, never read
// through, so a change outside the repository does not reach the digest.
func TestStateFollowsNoLink(t *testing.T) {
	r := openedRepo(t)
	outside := filepath.Join(t.TempDir(), "outside")
	os.WriteFile(outside, []byte("ref: refs/heads/main\n"), 0o644)
	head := filepath.Join(r.GitDir, "HEAD")
	os.Remove(head)
	if err := os.Symlink(outside, head); err != nil {
		t.Fatal(err)
	}
	s := state(t, r)
	os.WriteFile(outside, []byte("ref: refs/heads/elsewhere-and-longer\n"), 0o644)
	if state(t, r) != s {
		t.Fatal("the state read through .git/HEAD's link")
	}
}

// TestFilesSeesEdits: an edit to a file the status already lists, which
// leaves the status as it was, changes the digest; a link is stamped, not
// followed.
func TestFilesSeesEdits(t *testing.T) {
	r := openedRepo(t)
	st := &gitop.Status{Branch: "main", Files: []gitop.File{
		{Path: "a.txt", Kind: gitop.KindChanged, Index: ".", Worktree: "M"},
		{Path: "link", Kind: gitop.KindUntracked, Index: "?", Worktree: "?"},
		{Path: "gone.txt", Kind: gitop.KindChanged, Index: ".", Worktree: "D"},
	}}
	outside := filepath.Join(t.TempDir(), "outside")
	os.WriteFile(outside, []byte("x"), 0o644)
	if err := os.Symlink(outside, filepath.Join(r.Path, "link")); err != nil {
		t.Fatal(err)
	}
	files := func() string {
		t.Helper()
		f, err := r.Files(st)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	f := files()
	os.WriteFile(outside, []byte("changed outside, and longer"), 0o644)
	if files() != f {
		t.Fatal("the digest read through a link")
	}
	os.WriteFile(filepath.Join(r.Path, "a.txt"), []byte("edited, and longer than before\n"), 0o644)
	if files() == f {
		t.Fatal("an edit to a listed file did not change the digest")
	}
}

// TestStateOfReplacedFolder: a folder moved away and replaced is refused.
func TestStateOfReplacedFolder(t *testing.T) {
	r := openedRepo(t)
	if err := os.Rename(r.Path, r.Path+"-moved"); err != nil {
		t.Fatal(err)
	}
	newRepo(t, r.Path)
	if _, err := r.State(); !errors.Is(err, ErrReplaced) {
		t.Fatalf("State = %v, want ErrReplaced", err)
	}
	if _, err := r.Files(&gitop.Status{}); !errors.Is(err, ErrReplaced) {
		t.Fatalf("Files = %v, want ErrReplaced", err)
	}
}

// TestInProgress: Git's markers in plain words, each once, and nothing
// when Git is between operations.
func TestInProgress(t *testing.T) {
	g := t.TempDir()
	if got, err := InProgress(g); err != nil || len(got) != 0 {
		t.Fatalf("clean: %v %v", got, err)
	}
	os.WriteFile(filepath.Join(g, "MERGE_HEAD"), nil, 0o600)
	os.Mkdir(filepath.Join(g, "rebase-merge"), 0o700)
	os.Mkdir(filepath.Join(g, "rebase-apply"), 0o700)
	got, err := InProgress(g)
	if err != nil || strings.Join(got, "|") != "a merge|a rebase" {
		t.Fatalf("got %q %v", got, err)
	}
}
