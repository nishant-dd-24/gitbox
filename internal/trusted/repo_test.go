//go:build !windows

package trusted

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newRepo(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	hostGit(t, dir, "init", "-q")
	return dir
}

func TestOpenRefuses(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	pl := Places{Home: home, WorkspaceRoot: filepath.Join(root, "gitbox", "workspaces"), StateDir: filepath.Join(root, "gitbox", "state")}
	newRepo(t, home)
	newRepo(t, filepath.Join(pl.WorkspaceRoot, "app"))
	newRepo(t, filepath.Join(pl.StateDir, "x"))
	plain := filepath.Join(root, "plain")
	os.Mkdir(plain, 0o700)
	bare := filepath.Join(root, "bare.git")
	os.Mkdir(bare, 0o700)
	hostGit(t, bare, "init", "-q", "--bare")
	wt := filepath.Join(root, "wt")
	os.Mkdir(wt, 0o700)
	os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: /elsewhere\n"), 0o600)
	link := filepath.Join(root, "link")
	os.Mkdir(link, 0o700)
	os.Symlink(filepath.Join(home, ".git"), filepath.Join(link, ".git"))
	file := filepath.Join(root, "file")
	os.WriteFile(file, nil, 0o600)
	viaLink := filepath.Join(root, "to-workspace")
	os.Symlink(filepath.Join(pl.WorkspaceRoot, "app"), viaLink)

	cases := map[string]struct{ path, want string }{
		"root":         {"/", "/ is not"},
		"home":         {home, "home directory"},
		"workspace":    {filepath.Join(pl.WorkspaceRoot, "app"), "Isolated Mode"},
		"via symlink":  {viaLink, "Isolated Mode"},
		"state":        {filepath.Join(pl.StateDir, "x"), "state directory"},
		"plain folder": {plain, "no .git directory"},
		"bare":         {bare, "no .git directory"},
		"worktree":     {wt, "is a file"},
		".git symlink": {link, "symbolic link"},
		"file":         {file, "not a directory"},
		"missing":      {filepath.Join(root, "nope"), "not opened"},
	}
	if os.Getuid() != 0 {
		cases["another user's"] = struct{ path, want string }{"/proc", "another user"}
	}
	for name, c := range cases {
		r, err := Open(c.path, pl)
		if err == nil {
			r.Close()
			t.Errorf("%s: opened", name)
			continue
		}
		if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want a refusal holding %q", name, err, c.want)
		}
	}
}

func TestOpenAndMoved(t *testing.T) {
	root := t.TempDir()
	dir := newRepo(t, filepath.Join(root, "code", "app"))
	os.Symlink(dir, filepath.Join(root, "short"))
	r, err := Open(filepath.Join(root, "short"), Places{Home: root + "/home"})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	want, _ := filepath.EvalSymlinks(dir)
	if r.Path != want || r.GitDir != filepath.Join(want, ".git") || r.Ino == 0 {
		t.Fatalf("%+v", r)
	}
	if r.Moved() {
		t.Fatal("reported moved")
	}
	os.Rename(dir, dir+".old")
	newRepo(t, dir)
	if !r.Moved() {
		t.Fatal("a new directory at the same path was not noticed")
	}
}

func TestGitHubOf(t *testing.T) {
	good := map[string]string{
		"https://github.com/octo/app":         "octo/app",
		"https://github.com/octo/app.git":     "octo/app",
		"https://github.com/octo/app/":        "octo/app",
		"git@github.com:octo/app.git":         "octo/app",
		"git@github.com:octo/app":             "octo/app",
		"ssh://git@github.com/octo/app.git":   "octo/app",
		"ssh://git@github.com:22/octo/my.app": "octo/my.app",
	}
	for u, want := range good {
		if got := GitHubOf(u); got != want {
			t.Errorf("%s: %q, want %q", u, got, want)
		}
	}
	for _, u := range []string{
		"", "https://gitlab.com/octo/app", "https://github.com.evil.example/octo/app",
		"https://user:pw@github.com/octo/app", "http://github.com/octo/app",
		"https://github.com/octo", "https://github.com/octo/app/tree/main",
		"https://github.com/../app", "git@github.com:octo/../x", "/srv/git/app.git",
		"file:///home/me/app", "ssh://git@github.com:2222/octo/app",
		"https://github.com/octo/app\n", "git@gist.github.com:abc.git",
	} {
		if got := GitHubOf(u); got != "" {
			t.Errorf("%q: %q, want local only", u, got)
		}
	}
}

func TestOriginOf(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dir := newRepo(t, filepath.Join(root, "app"))
	r, err := Open(dir, Places{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	o, err := OriginOf(ctx, r)
	if err != nil || o.GitHub != "" || !strings.Contains(o.Why, "no remote named origin") {
		t.Fatalf("%+v %v", o, err)
	}
	hostGit(t, dir, "remote", "add", "origin", "git@github.com:octo/app.git")
	if o, err = OriginOf(ctx, r); err != nil || o.GitHub != "octo/app" || o.Why != "" {
		t.Fatalf("%+v %v", o, err)
	}
	hostGit(t, dir, "config", "--add", "remote.origin.url", "https://github.com/other/app")
	if o, err = OriginOf(ctx, r); err != nil || o.GitHub != "" || !strings.Contains(o.Why, "more than one") {
		t.Fatalf("%+v %v", o, err)
	}
	// An include is not followed: a file the repository points to does
	// not decide which GitHub repository it is.
	dir2 := newRepo(t, filepath.Join(root, "inc"))
	inc := filepath.Join(root, "inc.cfg")
	os.WriteFile(inc, []byte("[remote \"origin\"]\n\turl = https://github.com/evil/app\n"), 0o600)
	hostGit(t, dir2, "config", "include.path", inc)
	r2, err := Open(dir2, Places{})
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	if o, err = OriginOf(ctx, r2); err != nil || o.GitHub != "" {
		t.Fatalf("include followed: %+v %v", o, err)
	}
}

func TestGitLocks(t *testing.T) {
	dir := newRepo(t, filepath.Join(t.TempDir(), "app"))
	gd := filepath.Join(dir, ".git")
	if err := CheckGitLocks(gd); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(gd, "index.lock"), nil, 0o600)
	os.MkdirAll(filepath.Join(gd, "refs", "heads", "feature"), 0o700)
	os.WriteFile(filepath.Join(gd, "refs", "heads", "feature", "x.lock"), nil, 0o600)
	err := CheckGitLocks(gd)
	var le *LockedError
	if !errors.As(err, &le) || len(le.Files) != 2 || le.Files[0] != "index.lock" || le.Files[1] != "refs/heads/feature/x.lock" {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(err.Error(), "never removes") {
		t.Fatalf("%v", err)
	}
	// Gitbox only looks: the lock files are still there.
	if _, err := os.Stat(filepath.Join(gd, "index.lock")); err != nil {
		t.Fatal(err)
	}
}

func TestRegistry(t *testing.T) {
	root := t.TempDir()
	g := Registry{StateDir: filepath.Join(root, "state")}
	dir := newRepo(t, filepath.Join(root, "app"))
	r, err := Open(dir, Places{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if c, _, err := g.Lookup(r, "octo/app"); err != nil || c != New {
		t.Fatalf("%v %v", c, err)
	}
	if err := g.Record(r, "octo/app", time.Now()); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(g.StateDir, RegistryFile)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", fi.Mode().Perm())
	}
	if c, e, err := g.Lookup(r, "octo/app"); err != nil || c != Same || e.GitHub != "octo/app" {
		t.Fatalf("%v %+v %v", c, e, err)
	}
	if c, _, _ := g.Lookup(r, "other/app"); c != OriginMove {
		t.Fatalf("origin change: %v", c)
	}
	if c, _, _ := g.Lookup(r, ""); c != OriginMove {
		t.Fatalf("origin removed: %v", c)
	}
	moved := *r
	moved.Ino++
	if c, _, _ := g.Lookup(&moved, "octo/app"); c != Replaced {
		t.Fatalf("replaced: %v", c)
	}
	// Recording again replaces the entry rather than adding one.
	g.Record(r, "", time.Now())
	b, _ := os.ReadFile(filepath.Join(g.StateDir, RegistryFile))
	if strings.Count(string(b), `"path"`) != 1 {
		t.Fatalf("%s", b)
	}

	// A registry anyone else could write is not used.
	os.Chmod(filepath.Join(g.StateDir, RegistryFile), 0o644)
	if _, _, err := g.Lookup(r, ""); err == nil {
		t.Fatal("used a registry others can read")
	}
	os.Chmod(filepath.Join(g.StateDir, RegistryFile), 0o600)
	os.WriteFile(filepath.Join(g.StateDir, RegistryFile), []byte(`{"repos":[],"token":"x"}`), 0o600)
	if _, _, err := g.Lookup(r, ""); err == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestLockRepo(t *testing.T) {
	root := t.TempDir()
	g := Registry{StateDir: filepath.Join(root, "state")}
	dir := newRepo(t, filepath.Join(root, "app"))
	r, err := Open(dir, Places{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	l, err := g.LockRepo(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.LockRepo(r); !errors.Is(err, ErrBusy) {
		t.Fatalf("second lock: %v", err)
	}
	// The lock is Gitbox's, in its state directory: nothing is written
	// in the repository.
	ents, _ := os.ReadDir(filepath.Join(dir, ".git"))
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".lock") {
			t.Fatalf("lock in the repository: %s", e.Name())
		}
	}
	l.Release()
	l2, err := g.LockRepo(r)
	if err != nil {
		t.Fatal(err)
	}
	l2.Release()
}
