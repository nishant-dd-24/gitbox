//go:build !windows

package trusted

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// hostGit runs git with a fixed identity and no user configuration.
func hostGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com",
		"-c", "protocol.file.allow=always", "-c", "init.defaultBranch=main"}, args...)...)
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	var stderr strings.Builder
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		t.Fatalf("git %v: %v %s%s", args, err, out, stderr.String())
	}
	return strings.TrimSpace(string(out))
}

func commit(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hostGit(t, dir, "add", name)
	hostGit(t, dir, "commit", "-q", "-m", name)
	return hostGit(t, dir, "rev-parse", "HEAD")
}

// setup makes a "GitHub" bare repository and a native clone of it with
// one uploaded commit.
func setup(t *testing.T) (gh, nat string) {
	t.Helper()
	gh = filepath.Join(t.TempDir(), "gh.git")
	hostGit(t, filepath.Dir(gh), "init", "-q", "--bare", "-b", "main", gh)
	nat = filepath.Join(t.TempDir(), "native")
	hostGit(t, filepath.Dir(nat), "clone", "-q", gh, nat)
	commit(t, nat, "a.txt")
	hostGit(t, nat, "push", "-q", "origin", "main")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	return gh, nat
}

// network stands in for the sandboxed step: plain git in the transfer
// repository, against a path.
func network(t *testing.T, tr *Transfer, args ...string) string {
	t.Helper()
	return hostGit(t, tr.Dir, append([]string{"--git-dir=" + tr.Dir}, args...)...)
}

func newTransfer(t *testing.T, nat string) *Transfer {
	t.Helper()
	obj, format, err := ObjectsOf(context.Background(), nat)
	if err != nil {
		t.Fatal(err)
	}
	if format != "sha1" || obj != filepath.Join(nat, ".git", "objects") {
		t.Fatalf("ObjectsOf: %q %q", obj, format)
	}
	tr, err := NewTransfer(filepath.Join(t.TempDir(), "transfer"), obj, format)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func objectFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	filepath.WalkDir(filepath.Join(dir, "objects"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Base(filepath.Dir(p)) != "info" {
			files = append(files, p)
		}
		return nil
	})
	return files
}

func TestUploadThroughTransfer(t *testing.T) {
	ctx := context.Background()
	gh, nat := setup(t)
	before := hostGit(t, nat, "rev-parse", "origin/main")
	ours := commit(t, nat, "b.txt")
	tr := newTransfer(t, nat)
	defer tr.Remove()
	if err := Stage(ctx, nat, tr, "main"); err != nil {
		t.Fatal(err)
	}
	if got := network(t, tr, "rev-parse", "refs/heads/main"); got != ours {
		t.Fatalf("transfer main %s, want %s", got, ours)
	}
	if got := network(t, tr, "rev-parse", "refs/remotes/origin/main"); got != before {
		t.Fatalf("transfer origin/main %s, want %s", got, before)
	}
	// Every object came from the native repository through alternates.
	if f := objectFiles(t, tr.Dir); len(f) != 0 {
		t.Fatalf("objects were copied into the transfer repository: %v", f)
	}
	network(t, tr, "push", "-q", "--force-with-lease=refs/heads/main:"+before, gh, "refs/heads/main:refs/heads/main")
	network(t, tr, "update-ref", "refs/remotes/origin/main", ours)
	if err := Collect(ctx, nat, tr, false); err != nil {
		t.Fatal(err)
	}
	if got := hostGit(t, nat, "rev-parse", "origin/main"); got != ours {
		t.Fatalf("native origin/main %s, want %s", got, ours)
	}
	if got := hostGit(t, gh, "rev-parse", "main"); got != ours {
		t.Fatalf("GitHub main %s, want %s", got, ours)
	}
	if url := hostGit(t, nat, "remote", "get-url", "origin"); url != gh {
		t.Fatalf("native origin changed to %q", url)
	}
	hostGit(t, nat, "fsck", "--strict", "--no-progress")
}

func TestFetchThroughTransfer(t *testing.T) {
	ctx := context.Background()
	gh, nat := setup(t)
	hostGit(t, nat, "push", "-q", "origin", "main:old")
	hostGit(t, nat, "fetch", "-q", "origin")
	other := filepath.Join(t.TempDir(), "other")
	hostGit(t, filepath.Dir(other), "clone", "-q", gh, other)
	theirs := commit(t, other, "c.txt")
	hostGit(t, other, "push", "-q", "origin", "main")
	hostGit(t, other, "push", "-q", "origin", ":old")

	tr := newTransfer(t, nat)
	defer tr.Remove()
	if err := SeedRemotes(ctx, nat, tr); err != nil {
		t.Fatal(err)
	}
	network(t, tr, "fetch", "-q", "--prune", gh, "+refs/heads/*:refs/remotes/origin/*")
	if err := Collect(ctx, nat, tr, true); err != nil {
		t.Fatal(err)
	}
	if got := hostGit(t, nat, "rev-parse", "origin/main"); got != theirs {
		t.Fatalf("native origin/main %s, want %s", got, theirs)
	}
	if out := hostGit(t, nat, "branch", "-r", "--list", "origin/old"); out != "" {
		t.Fatalf("origin/old was not pruned: %q", out)
	}
	hostGit(t, nat, "fsck", "--strict", "--no-progress")
}

func TestReplacedRecordsComeBack(t *testing.T) {
	ctx := context.Background()
	_, nat := setup(t)
	old := hostGit(t, nat, "rev-parse", "HEAD")
	tr := newTransfer(t, nat)
	defer tr.Remove()
	network(t, tr, "update-ref", "refs/gitbox/replaced/main/"+old, old)
	if err := Collect(ctx, nat, tr, false); err != nil {
		t.Fatal(err)
	}
	if got := hostGit(t, nat, "rev-parse", "refs/gitbox/replaced/main/"+old); got != old {
		t.Fatalf("replaced record %q", got)
	}
}

func TestTransferConfig(t *testing.T) {
	_, nat := setup(t)
	tr := newTransfer(t, nat)
	defer tr.Remove()
	for key, want := range map[string]string{
		"core.bare": "true", "core.hooksPath": "/dev/null", "credential.helper": "",
		"protocol.allow": "never", "protocol.http.allow": "always", "core.fsmonitor": "false",
	} {
		if got := network(t, tr, "config", "--file", filepath.Join(tr.Dir, "config"), "--get", key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	c := exec.Command("git", "--git-dir="+tr.Dir, "config", "--file", filepath.Join(tr.Dir, "config"), "--get", "core.alternateRefsCommand")
	if out, err := c.CombinedOutput(); err == nil {
		t.Errorf("core.alternateRefsCommand is in the file: %s", out)
	}
	if fi, err := os.Stat(tr.Dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("transfer repository mode: %v %v", fi.Mode(), err)
	}
	if b, _ := os.ReadFile(filepath.Join(tr.Dir, "objects/info/alternates")); string(b) != tr.Objects+"\n" {
		t.Fatalf("alternates %q", b)
	}
	if !strings.Contains(Config("sha256"), "objectFormat = sha256") || !strings.Contains(Config("sha256"), "repositoryformatversion = 1") {
		t.Fatal("sha256 configuration")
	}
}

// TestObjectsOutsideTheRepository: only the opened repository's own
// objects are ever shown to the network sandbox. A link in the place of
// .git/objects, or a .git/commondir, names some other folder, at the
// start of a session or later in it.
func TestObjectsOutsideTheRepository(t *testing.T) {
	ctx := context.Background()
	for name, redirect := range map[string]func(t *testing.T, nat, other string){
		"objects is a link": func(t *testing.T, nat, other string) {
			obj := filepath.Join(nat, ".git", "objects")
			if err := os.Rename(obj, obj+".old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(other, ".git", "objects"), obj); err != nil {
				t.Fatal(err)
			}
		},
		"commondir": func(t *testing.T, nat, other string) {
			if err := os.WriteFile(filepath.Join(nat, ".git", "commondir"), []byte(filepath.Join(other, ".git")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, nat := setup(t)
			_, other := setup(t)
			redirect(t, nat, other)
			obj, _, err := ObjectsOf(ctx, nat)
			if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), filepath.Join(other, ".git", "objects")) {
				t.Errorf("ObjectsOf: %q, %v", obj, err)
			}
		})
	}
	t.Run("a link to the repository", func(t *testing.T) {
		_, nat := setup(t)
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(nat, link); err != nil {
			t.Fatal(err)
		}
		if obj, _, err := ObjectsOf(ctx, link); err != nil || obj != filepath.Join(nat, ".git", "objects") {
			t.Errorf("ObjectsOf: %q, %v", obj, err)
		}
	})
	t.Run("replaced during the session", func(t *testing.T) {
		_, nat := setup(t)
		obj, format, err := ObjectsOf(ctx, nat)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(obj, obj+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(t.TempDir(), obj); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(t.TempDir(), "transfer")
		if _, err := NewTransfer(dir, obj, format); !errors.Is(err, ErrRefused) {
			t.Errorf("NewTransfer: %v", err)
		}
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Error("a refused transfer repository was made")
		}
	})
}

func TestTransferRefuses(t *testing.T) {
	_, nat := setup(t)
	obj := filepath.Join(nat, ".git", "objects")
	parent := t.TempDir()
	for name, args := range map[string][3]string{
		"unknown format":    {parent, obj, "md5"},
		"relative":          {"rel", obj, "sha1"},
		"no objects":        {parent, filepath.Join(nat, "missing"), "sha1"},
		"inside objects":    {obj, obj, "sha1"},
		"objects not a dir": {filepath.Join(parent, "transfer"), filepath.Join(nat, "a.txt"), "sha1"},
	} {
		if _, err := NewTransfer(args[0], args[1], args[2]); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	tr, err := NewTransfer(filepath.Join(parent, "transfer"), obj, "sha1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewTransfer(filepath.Join(parent, "transfer"), obj, "sha1"); err == nil {
		t.Error("a second transfer repository in the same place")
	}
	for _, refs := range []map[string]string{
		{"refs/heads/-x": strings.Repeat("a", 40)},
		{"HEAD": strings.Repeat("a", 40)},
		{"refs/heads/x": "nothex"},
		{"refs/heads/x\nrefs/heads/y": strings.Repeat("a", 40)},
	} {
		if err := tr.Seed(refs); err == nil {
			t.Errorf("Seed(%q): no error", refs)
		}
	}
	if _, err := os.Stat(filepath.Join(tr.Dir, "packed-refs")); !os.IsNotExist(err) {
		t.Error("a refused Seed wrote packed-refs")
	}
	if err := Stage(context.Background(), nat, tr, "-f"); err == nil {
		t.Error("Stage with an option for a branch")
	}
	if err := tr.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tr.Dir); !os.IsNotExist(err) {
		t.Fatal("not removed")
	}
	if err := (&Transfer{Dir: parent}).Remove(); err == nil {
		t.Fatal("Remove of a directory that is not a transfer repository")
	}
	if err := (&Transfer{Dir: nat}).Remove(); err == nil {
		t.Fatal("Remove of a work tree")
	}
}
