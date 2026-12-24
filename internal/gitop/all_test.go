package gitop

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// index is the bytes of the index, "" when there is none.
func index(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

// A refused checkpoint leaves the index as it was, whatever was refused
// (UX-04): afterwards the files are still shown as changed and as new.
func TestRefusedCommitLeavesNothingBehind(t *testing.T) {
	for _, why := range []string{"no identity", "hook"} {
		if why == "hook" && runtime.GOOS == "windows" {
			continue // needs a shell script
		}
		for _, unborn := range []bool{false, true} {
			dir, kind := t.TempDir(), ErrNoIdentity
			git(t, dir, "init", "-q", "-b", "main")
			paths := []string{"new.txt"}
			if !unborn {
				for _, n := range []string{"a.txt", "gone.txt", "old.txt", "own.txt"} {
					write(t, dir, n, n+"\n")
				}
				git(t, dir, "add", ".")
				git(t, dir, "commit", "-q", "-m", "first")
				write(t, dir, "a.txt", "changed\n")
				write(t, dir, "own.txt", "staged on purpose\n")
				git(t, dir, "add", "own.txt")
				os.Remove(filepath.Join(dir, "gone.txt"))
				os.Rename(filepath.Join(dir, "old.txt"), filepath.Join(dir, "renamed.txt"))
				paths = append(paths, "a.txt", "gone.txt", "old.txt", "renamed.txt", "own.txt")
			}
			write(t, dir, "new.txt", "new\n")
			t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
			if why == "hook" {
				kind = ErrGitFailed
				git(t, dir, "config", "user.name", "Ada")
				git(t, dir, "config", "user.email", "ada@example.com")
				write(t, dir, ".git/hooks/pre-commit", "#!/bin/sh\necho no >&2\nexit 1\n")
				os.Chmod(filepath.Join(dir, ".git", "hooks", "pre-commit"), 0o755)
			} else {
				git(t, dir, "config", "user.useConfigOnly", "true")
				for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL", "EMAIL"} {
					t.Setenv(k, "")
					os.Unsetenv(k)
				}
			}
			status := git(t, dir, "status", "--porcelain=v2")
			was := index(t, dir) // after status, which may refresh it
			ops := []string{OpCommit}
			if !unborn {
				ops = append(ops, OpAmend)
			}
			for _, op := range ops {
				if _, err := do(t, dir, Request{Op: op, Message: "try", Paths: paths}); !isKind(err, kind) {
					t.Fatalf("%s, unborn %v, %s: %v", why, unborn, op, err)
				}
				if index(t, dir) != was {
					t.Errorf("%s, unborn %v, %s: the index changed", why, unborn, op)
				}
				if got := git(t, dir, "status", "--porcelain=v2"); got != status {
					t.Errorf("%s, unborn %v, %s:\n%s\nwas\n%s", why, unborn, op, got, status)
				}
				if _, err := os.Stat(filepath.Join(dir, ".git", "index.lock")); err == nil {
					t.Errorf("%s: a lock is left", op)
				}
			}
		}
	}
}

func diffOf(t *testing.T, dir string, paths ...string) (*Diff, map[string]DiffFile) {
	t.Helper()
	was := index(t, dir)
	r, err := do(t, dir, Request{Op: OpDiff, All: true, Paths: paths})
	if err != nil {
		t.Fatal(err)
	}
	if index(t, dir) != was {
		t.Error("showing the changes changed the index")
	}
	files := map[string]DiffFile{}
	for _, f := range r.Diff.Files {
		files[f.Path] = f
	}
	return r.Diff, files
}

// What changed is everything since the last commit, staged or not, and new
// files with their content (UX-05).
func TestDiffAll(t *testing.T) {
	// A folder whose name separates the entries of a list in the environment.
	dir := filepath.Join(t.TempDir(), "a"+string(os.PathListSeparator)+`b "c`)
	if runtime.GOOS == "windows" {
		dir = filepath.Join(t.TempDir(), "a;b c")
	}
	os.Mkdir(dir, 0o755)
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "Pages/Ünder uns.aspx", strings.Repeat("line\n", 200))
	d, files := diffOf(t, dir)
	if f := files["Pages/Ünder uns.aspx"]; len(d.Files) != 1 || f.Added != 200 || strings.Count(d.Patch, "\n+line") != 200 {
		t.Fatalf("before the first commit: %+v", d)
	}
	git(t, dir, "add", ".")
	if d, _ := diffOf(t, dir); len(d.Files) != 1 || d.Files[0].Added != 200 {
		t.Fatalf("staged before the first commit: %+v", d.Files)
	}
	write(t, dir, "own.txt", "one\n")
	write(t, dir, ".gitignore", "*.mdf\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "first")
	if d, _ := diffOf(t, dir); len(d.Files) != 0 || d.Patch != "" {
		t.Fatalf("nothing changed: %+v", d)
	}

	write(t, dir, "own.txt", "one\ntwo\n")
	git(t, dir, "add", "own.txt")
	write(t, dir, "own.txt", "one\ntwo\nthree\n")
	write(t, dir, "staged.txt", "s\n")
	git(t, dir, "add", "staged.txt")
	write(t, dir, "new/[a].txt", "n\n")
	write(t, dir, "empty.txt", "")
	write(t, dir, "logo.png", "\x89PNG\x00\x00")
	write(t, dir, "db.mdf", "ignored\n")
	write(t, dir, "video.mp4", strings.Repeat("x", MaxPatchBytes+1))
	write(t, dir, "other/file.txt", "a repository of its own\n")
	git(t, filepath.Join(dir, "other"), "init", "-q")
	objects := git(t, dir, "count-objects")
	d, files = diffOf(t, dir)
	want := map[string]DiffFile{
		"own.txt": {Path: "own.txt", Added: 2}, "staged.txt": {Path: "staged.txt", Added: 1}, "new/[a].txt": {Path: "new/[a].txt", Added: 1},
		"empty.txt": {Path: "empty.txt"}, "logo.png": {Path: "logo.png", Binary: true}, "video.mp4": {Path: "video.mp4", Large: true},
	}
	if len(d.Files) != len(want) {
		t.Errorf("files %+v", d.Files)
	}
	for n, f := range want {
		if files[n] != f {
			t.Errorf("%s: %+v, want %+v", n, files[n], f)
		}
	}
	if d, files := diffOf(t, dir, "new/[a].txt"); len(files) != 1 || !strings.Contains(d.Patch, "+n") {
		t.Errorf("one file: %+v", d)
	}
	if got := git(t, dir, "count-objects"); got != objects {
		t.Errorf("showing the changes wrote into the project's Git: %s, was %s", got, objects)
	}
	for _, bad := range []Request{
		{Version: Version, Op: OpStatus, All: true}, {Version: Version, Op: OpDiff, All: true, Staged: true},
		{Version: Version, Op: OpDiff, All: true, Rev: "HEAD"},
	} {
		if bad.Check() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// A file with two versions is shown, not refused.
func TestDiffAllInAConflict(t *testing.T) {
	dir, _ := repo(t)
	git(t, dir, "checkout", "-q", "-b", "side", "HEAD~1")
	write(t, dir, "a.txt", "theirs\n")
	git(t, dir, "commit", "-q", "-am", "side")
	git(t, dir, "config", "user.name", "Ada")
	git(t, dir, "config", "user.email", "ada@example.com")
	git(t, dir, "checkout", "-q", "main")
	if _, err := do(t, dir, Request{Op: OpMerge, Rev: "side"}); err != nil && !isKind(err, ErrConflict) {
		t.Fatal(err)
	}
	if d, files := diffOf(t, dir); files["a.txt"].Path == "" || !strings.Contains(d.Patch, "<<<<<<<") {
		t.Errorf("%+v", d)
	}
}
