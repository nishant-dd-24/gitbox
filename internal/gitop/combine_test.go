package gitop

import (
	"os"
	"path/filepath"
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

// A settled file is looked at and settled in another way, until the end.
func TestSettleAgain(t *testing.T) {
	dir := clash(t)
	must := func(req Request) *Result {
		t.Helper()
		r, err := do(t, dir, req)
		if err != nil {
			t.Fatalf("%+v: %v", req, err)
		}
		return r
	}
	lines := func(p string) string {
		var out []string
		for _, l := range must(Request{Op: OpConflict, Paths: []string{p}}).Conflict.Result {
			out = append(out, l.From+":"+l.Text)
		}
		return strings.Join(out, "|")
	}
	must(Request{Op: OpMerge, Rev: "theirs", Identity: ada})
	if s := must(Request{Op: OpStatus}).Status; len(s.Settled) != 0 || s.Merging == "" {
		t.Fatalf("%+v", s)
	}
	for _, c := range []struct{ take, file, shown string }{
		{TakeBoth, "one\nmy two\ntheir two\nthree\n", ":one|ours:my two|theirs:their two|:three"},
		{TakeOurs, "one\nmy two\nthree\n", ":one|ours:my two|:three"},
		{TakeTheirs, "one\ntheir two\nthree\n", ":one|theirs:their two|:three"},
		{TakeBoth, "one\nmy two\ntheir two\nthree\n", ":one|ours:my two|theirs:their two|:three"},
	} {
		must(Request{Op: OpResolve, Paths: []string{"a.txt"}, Take: c.take})
		if got := read(t, dir, "a.txt"); got != c.file {
			t.Errorf("%s: %q", c.take, got)
		}
		if got := lines("a.txt"); got != c.shown {
			t.Errorf("%s: %q", c.take, got)
		}
		if s := must(Request{Op: OpStatus}).Status; strings.Join(s.Settled, " ") != "a.txt" {
			t.Errorf("%s: settled are %q", c.take, s.Settled)
		}
	}
	// Mixed by hand, and changed again afterwards.
	write(t, dir, "a.txt", "one\nour two\nthree\n")
	if c := must(Request{Op: OpConflict, Paths: []string{"a.txt"}}).Conflict; !c.Settled || !c.Edited || !c.HasOurs || !c.HasTheirs || c.Patch == "" {
		t.Errorf("%+v", c)
	}
	must(Request{Op: OpResolve, Paths: []string{"a.txt"}, Take: TakeEdited})
	if got := lines("a.txt"); got != ":one|neither:our two|:three" {
		t.Errorf("edited: %q", got)
	}
	// Files that one side deleted.
	for _, take := range []string{TakeOurs, TakeTheirs, TakeOurs} {
		must(Request{Op: OpResolve, Paths: []string{"gone.txt", "kept.txt"}, Take: take})
		mine := take == TakeOurs
		if g, k := read(t, dir, "gone.txt") != "", read(t, dir, "kept.txt") != ""; g != mine || k == mine {
			t.Errorf("%s: gone.txt %v, kept.txt %v", take, g, k)
		}
		if c := must(Request{Op: OpConflict, Paths: []string{"gone.txt"}}).Conflict; c.Gone == mine || !c.Settled {
			t.Errorf("%s: %+v", take, c)
		}
	}
	if s := must(Request{Op: OpStatus}).Status; strings.Join(s.Settled, " ") != "a.txt gone.txt kept.txt" {
		t.Errorf("settled are %q", s.Settled)
	}
	if _, err := do(t, dir, Request{Op: OpConflict, Paths: []string{"calm.txt"}}); !isKind(err, ErrBadRequest) {
		t.Errorf("a file that did not conflict: %v", err)
	}
	must(Request{Op: OpFinish, Identity: ada})
	if s := must(Request{Op: OpStatus}).Status; len(s.Settled)+len(s.Files) != 0 {
		t.Errorf("afterwards: %+v", s)
	}
}

// Far places are shown with a gap between them, and long ones are cut.
func TestSettledResultPlaces(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	text := func(a, b string) string {
		return a + strings.Repeat("\nsame", 20) + "\n" + b + "\n"
	}
	commit := func(body string) {
		write(t, dir, "a.txt", body)
		git(t, dir, "add", "-A")
		git(t, dir, "commit", "-q", "-m", "x")
	}
	commit(text("top", "end"))
	git(t, dir, "checkout", "-q", "-b", "theirs")
	commit(text("their top", strings.Repeat("their end\n", 500)))
	git(t, dir, "checkout", "-q", "main")
	commit(text("my top", "my end"))
	if _, err := do(t, dir, Request{Op: OpMerge, Rev: "theirs", Identity: ada}); err != nil {
		t.Fatal(err)
	}
	if _, err := do(t, dir, Request{Op: OpResolve, Paths: []string{"a.txt"}, Take: TakeBoth}); err != nil {
		t.Fatal(err)
	}
	r, err := do(t, dir, Request{Op: OpConflict, Paths: []string{"a.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	c, gaps := r.Conflict, 0
	for _, l := range c.Result {
		if l.From == FromGap {
			gaps++
		}
	}
	if gaps != 1 || len(c.Result) != MaxResultLines || !c.Cut || c.Result[0].From != FromOurs {
		t.Errorf("%d lines, %d gaps, cut %v, first %+v", len(c.Result), gaps, c.Cut, c.Result[0])
	}
}

// Back to before getting something or combining: what the user changed
// elsewhere stays, and what is in the way stops it.
func TestResetKeep(t *testing.T) {
	dir := clash(t)
	mine := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
	if _, err := do(t, dir, Request{Op: OpMerge, Rev: "theirs", Identity: ada}); err != nil {
		t.Fatal(err)
	}
	if _, err := do(t, dir, Request{Op: OpResolve, Paths: []string{"a.txt", "gone.txt", "kept.txt"}, Take: TakeTheirs}); err != nil {
		t.Fatal(err)
	}
	if _, err := do(t, dir, Request{Op: OpFinish, Identity: ada}); err != nil {
		t.Fatal(err)
	}
	both := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
	write(t, dir, "calm.txt", "my later change\n")
	if _, err := do(t, dir, Request{Op: OpReset, Rev: mine, Mode: ResetKeep}); !isKind(err, ErrLocalChanges) {
		t.Fatalf("a change in the way: %v", err)
	}
	if strings.TrimSpace(git(t, dir, "rev-parse", "HEAD")) != both || read(t, dir, "calm.txt") != "my later change\n" || read(t, dir, "a.txt") != "one\ntheir two\nthree\n" {
		t.Fatal("it was not left as it was")
	}
	git(t, dir, "checkout", "-q", "--", "calm.txt")
	write(t, dir, "own.txt", "mine\n")
	r, err := do(t, dir, Request{Op: OpReset, Rev: mine, Mode: ResetKeep})
	if err != nil || r.Moved.Old != both || r.Moved.New != mine {
		t.Fatalf("%+v %v", r, err)
	}
	if read(t, dir, "a.txt") != "one\nmy two\nthree\n" || read(t, dir, "gone.txt") != "my change\n" || read(t, dir, "own.txt") != "mine\n" {
		t.Error("the files are not as before")
	}
	if git(t, dir, "for-each-ref", ResetRef("main", both)) == "" {
		t.Error("the checkpoint it left is not kept")
	}
}

// Undoing with a new commit, under a name of its own, and all or nothing.
func TestRevertWhole(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	for _, b := range []string{"one\n", "one\ntwo\n", "one\ntwo\nthree\n"} {
		write(t, dir, "a.txt", b)
		git(t, dir, "add", "-A")
		git(t, dir, "commit", "-q", "-m", "x")
	}
	write(t, dir, "own.txt", "mine\n")
	head := git(t, dir, "rev-parse", "HEAD")
	if _, err := do(t, dir, Request{Op: OpRevert, Rev: "HEAD~1", Message: "Undo x", Identity: ada}); !isKind(err, ErrConflict) || err.(*Error).Detail != LaterChanges {
		t.Fatalf("later changes: %v", err)
	}
	if s, err := do(t, dir, Request{Op: OpStatus}); err != nil || s.Status.Reverting != "" || len(s.Status.Files) != 1 || git(t, dir, "rev-parse", "HEAD") != head {
		t.Fatalf("not as before: %+v %v", s, err)
	}
	if _, err := do(t, dir, Request{Op: OpRevert, Rev: "HEAD", Message: "Undo \u201cx\u201d", Identity: ada}); err != nil {
		t.Fatal(err)
	}
	if m := strings.TrimSpace(git(t, dir, "log", "-1", "--format=%B")); m != "Undo \u201cx\u201d" || read(t, dir, "a.txt") != "one\ntwo\n" {
		t.Errorf("%q, %q", m, read(t, dir, "a.txt"))
	}
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}
