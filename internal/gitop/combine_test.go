package gitop

import (
	"strings"
	"testing"
)

// clash is a project in which main and "theirs" changed the same line of
// a.txt, and "theirs" also deleted, changed and added files.
func clash(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	for n, b := range map[string]string{"a.txt": "one\ntwo\nthree\n", "gone.txt": "x\n", "kept.txt": "x\n", "calm.txt": "x\n"} {
		write(t, dir, n, b)
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "base")
	git(t, dir, "checkout", "-q", "-b", "theirs")
	write(t, dir, "a.txt", "one\ntheir two\nthree\n")
	write(t, dir, "kept.txt", "their change\n")
	write(t, dir, "calm.txt", "their change\n")
	git(t, dir, "rm", "-q", "gone.txt")
	git(t, dir, "commit", "-q", "-am", "theirs")
	git(t, dir, "checkout", "-q", "main")
	write(t, dir, "a.txt", "one\nmy two\nthree\n")
	write(t, dir, "gone.txt", "my change\n")
	git(t, dir, "rm", "-q", "kept.txt")
	git(t, dir, "commit", "-q", "-am", "mine")
	return dir
}

var ada = &Identity{Name: "Ada", Email: "ada@example.com"}

// The checkpoint is called what was asked for, and nothing of Git's is in
// its message, with and without something to choose.
func TestMergeMessage(t *testing.T) {
	const said = "Combine Rohan Iyer's work with mine"
	dir := clash(t)
	theirs := git(t, dir, "rev-parse", "theirs")
	if r, err := do(t, dir, Request{Op: OpMerge, Rev: theirs, Message: said, Identity: ada}); err != nil || len(r.Combined.Conflicts) != 3 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := do(t, dir, Request{Op: OpResolve, Paths: []string{"a.txt", "gone.txt", "kept.txt"}, Take: TakeOurs}); err != nil {
		t.Fatal(err)
	}
	if _, err := do(t, dir, Request{Op: OpFinish, Identity: ada}); err != nil {
		t.Fatal(err)
	}
	if m := strings.TrimSpace(git(t, dir, "log", "-1", "--format=%B")); m != said {
		t.Errorf("after choosing: %q", m)
	}
	git(t, dir, "checkout", "-q", "-b", "calm", "theirs")
	write(t, dir, "new.txt", "x\n")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "more")
	git(t, dir, "checkout", "-q", "main")
	if _, err := do(t, dir, Request{Op: OpMerge, Rev: "calm", Message: said, Identity: ada}); err != nil {
		t.Fatal(err)
	}
	if m := strings.TrimSpace(git(t, dir, "log", "-1", "--format=%B")); m != said {
		t.Errorf("without a choice: %q", m)
	}
}
