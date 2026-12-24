package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

func head(t *testing.T, dir string) string {
	t.Helper()
	return strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD"))
}

// body is a file as text: Git for Windows ends its lines with \r\n.
func body(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "(" + name + " is not there)"
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// Getting the latest and combining go back to how it was (T-08), with the
// user's own changes kept, and only while nothing came after.
func TestGoBack(t *testing.T) {
	a, l := project(t)
	a.Identity = &gitop.Identity{Name: "Ada", Email: "ada@example.com"}
	ctx := context.Background()
	other := shared(t, l)
	git(t, l.dir, "config", "remote.origin.url", l.remote)
	git(t, l.dir, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	git(t, l.dir, "config", "branch.main.remote", "origin")
	git(t, l.dir, "config", "branch.main.merge", "refs/heads/main")

	// Rohan combined something of his own; it comes as it is.
	git(t, other, "checkout", "-q", "-b", "side")
	commitFile(t, other, "b.txt", "b\n", "Add b")
	git(t, other, "checkout", "-q", "main")
	commitFile(t, other, "c.txt", "c\n", "Add c")
	git(t, other, "merge", "-q", "--no-ff", "-m", "Both", "side")
	git(t, other, "push", "-q", "origin", "main")
	get := func() (before, after string) {
		t.Helper()
		before = head(t, l.dir)
		if _, _, err := a.GetLatestNow(ctx); err != nil {
			t.Fatal(err)
		}
		return before, head(t, l.dir)
	}
	was, now := get()
	if was == now {
		t.Fatal("nothing came")
	}
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("mine, not saved\n"), 0o644)
	if err := a.GoBack(ctx, now, was); err != nil {
		t.Fatal(err)
	}
	if head(t, l.dir) != was || body(t, l.dir, "notes.txt") != "mine, not saved\n" || !strings.Contains(body(t, l.dir, "b.txt"), "not there") {
		t.Errorf("went back to %s: %q, %q", head(t, l.dir), body(t, l.dir, "notes.txt"), body(t, l.dir, "b.txt"))
	}
	if err := a.GoBack(ctx, now, was); problemKind(t, err) != ProblemInput || !strings.Contains(err.Error(), "newer work") {
		t.Errorf("a second time: %v", err)
	}

	// It comes again, and a file of it that was changed since stops it.
	was, now = get()
	os.WriteFile(filepath.Join(l.dir, "b.txt"), []byte("changed since\n"), 0o644)
	err := a.GoBack(ctx, now, was)
	problemKind(t, err)
	if head(t, l.dir) != now || body(t, l.dir, "b.txt") != "changed since\n" || body(t, l.dir, "notes.txt") != "mine, not saved\n" {
		t.Errorf("a changed file: %v, now at %s, %q", err, head(t, l.dir), body(t, l.dir, "b.txt"))
	}
	git(t, l.dir, "checkout", "-q", "--", ".")

	// Combined here: back while it is only here, and not once it is uploaded.
	commitFile(t, l.dir, "a.txt", "a\n", "Add a")
	commitFile(t, other, "d.txt", "d\n", "Add d")
	git(t, other, "push", "-q", "origin", "main")
	was = head(t, l.dir)
	combine := func() string {
		t.Helper()
		if _, _, err := a.sync(ctx, true); err != nil {
			t.Fatal(err)
		}
		p, err := a.PlanCombine(ctx, "origin/main")
		if err != nil {
			t.Fatal(err)
		}
		if c, err := a.Combine(ctx, p); err != nil || c.New == "" {
			t.Fatalf("%+v %v", c, err)
		}
		return head(t, l.dir)
	}
	now = combine()
	if err := a.GoBack(ctx, now, was); err != nil || head(t, l.dir) != was || body(t, l.dir, "a.txt") != "a\n" {
		t.Errorf("combined: %v, now at %s", err, head(t, l.dir))
	}
	now = combine()
	p, err := a.PlanUpload(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Upload(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := a.GoBack(ctx, now, was); problemKind(t, err) != ProblemInput || !strings.Contains(err.Error(), "on GitHub already") || head(t, l.dir) != now {
		t.Errorf("uploaded: %v", err)
	}
	if err := a.GoBack(ctx, now, "--hard"); problemKind(t, err) != ProblemInput {
		t.Errorf("not a checkpoint: %v", err)
	}
}

func TestUndoWithNew(t *testing.T) {
	a, l := project(t)
	a.Identity = &gitop.Identity{Name: "Ada", Email: "ada@example.com"}
	ctx := context.Background()
	commitFile(t, l.dir, "a.txt", "one\n", "Add a")
	first := head(t, l.dir)
	commitFile(t, l.dir, "notes.txt", "one\ntwo\n", "Second line")
	second := head(t, l.dir)
	commitFile(t, l.dir, "notes.txt", "one\n2\n", "A digit")
	third := head(t, l.dir)

	// Later ones changed the same lines: nothing is left half done.
	if _, err := a.UndoWithNew(ctx, second); err == nil || head(t, l.dir) != third || body(t, l.dir, "notes.txt") != "one\n2\n" {
		t.Errorf("later changes: %v, %q", err, body(t, l.dir, "notes.txt"))
	}
	if st, err := a.Status(ctx); err != nil || len(st.Files) != 0 || st.Reverting != "" {
		t.Errorf("after that: %+v %v", st, err)
	}
	c, err := a.UndoWithNew(ctx, first)
	if err != nil || c.Subject != "Add a" {
		t.Fatalf("%+v %v", c, err)
	}
	if got := strings.TrimSpace(gitOut(t, l.dir, "log", "-1", "--format=%B")); got != "Undo “Add a”" || !strings.Contains(body(t, l.dir, "a.txt"), "not there") {
		t.Errorf("the new one is %q", got)
	}
	// One that put two versions together is not undone so.
	git(t, l.dir, "checkout", "-q", "-b", "side", third)
	commitFile(t, l.dir, "s.txt", "s\n", "Side")
	git(t, l.dir, "checkout", "-q", "main")
	git(t, l.dir, "merge", "-q", "--no-ff", "-m", "Both", "side")
	both := head(t, l.dir)
	if _, err := a.UndoWithNew(ctx, both); problemKind(t, err) != ProblemInput || head(t, l.dir) != both {
		t.Errorf("a combined one: %v", err)
	}

	names := func(id string) (string, bool) {
		t.Helper()
		fs, first, err := a.ChangedBy(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range fs {
			out = append(out, f.Path)
		}
		return strings.Join(out, " "), first
	}
	if got, first := names(third); got != "notes.txt" || first {
		t.Errorf("changed by the third: %q", got)
	}
	if got, _ := names(both); got != "s.txt" {
		t.Errorf("brought by the combined one: %q", got)
	}
	root := strings.TrimSpace(gitOut(t, l.dir, "rev-list", "--max-parents=0", "HEAD"))
	if got, first := names(root); got != "" || !first {
		t.Errorf("the first one: %q %v", got, first)
	}
	if _, _, err := a.ChangedBy(ctx, "HEAD"); problemKind(t, err) != ProblemInput {
		t.Errorf("not an id: %v", err)
	}
}

func TestBringFilesIsKept(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	log, err := activity.Open(filepath.Join(t.TempDir(), "state"), "octo--notes")
	if err != nil {
		t.Fatal(err)
	}
	a.Activity, a.RecordFailed = log, func(err error) { t.Error(err) }
	a.Now = func() time.Time { return time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC) }
	var asked []string
	var fail error
	a.Copies = &CopyLink{
		Before: func() string { return "copy-2" },
		Look:   func(context.Context, string) ([]CopyFile, error) { return []CopyFile{{Path: "notes.txt"}}, fail },
		Bring: func(_ context.Context, id string, over, leave []string) ([]string, error) {
			asked = append(asked, id+":"+strings.Join(over, ",")+":"+strings.Join(leave, ","))
			if len(leave) > 0 {
				return nil, fail
			}
			return []string{"notes.txt"}, fail
		},
	}
	if fs, err := a.FilesFrom(ctx, "copy-1"); err != nil || len(fs) != 1 {
		t.Fatalf("%v %v", fs, err)
	}
	if fs, err := a.BringFiles(ctx, "copy-1", []string{"notes.txt"}, nil); err != nil || len(fs) != 1 || asked[0] != "copy-1:notes.txt:" {
		t.Fatalf("%v %v, asked %q", fs, err, asked)
	}
	es, _, err := log.List(10)
	if err != nil || len(es) != 1 || es[0].Op != "bring-files" || es[0].Summary != "Brought back 1 file." || es[0].Copy != "copy-2" || es[0].Branch != "main" {
		t.Fatalf("kept %+v %v", es, err)
	}
	// Nothing brought back is nothing that happened.
	if _, err := a.BringFiles(ctx, "copy-1", nil, []string{"notes.txt"}); err != nil {
		t.Fatal(err)
	}
	fail = errors.New("the disk is full")
	if _, err := a.BringFiles(ctx, "copy-1", []string{"notes.txt"}, nil); err == nil {
		t.Error("a failure is no success")
	}
	if es, _, _ := log.List(10); len(es) != 1 {
		t.Errorf("kept %+v", es)
	}
	// Not in the middle of combining.
	git(t, l.dir, "checkout", "-q", "-b", "idea")
	commitFile(t, l.dir, "notes.txt", "theirs\n", "Theirs")
	git(t, l.dir, "checkout", "-q", "main")
	commitFile(t, l.dir, "notes.txt", "ours\n", "Ours")
	gitCommand(l.dir, "-c", "user.name=Ada", "-c", "user.email=ada@example.com", "merge", "-q", "idea").Run()
	n := len(asked)
	if _, err := a.BringFiles(ctx, "copy-1", nil, nil); err == nil || len(asked) != n {
		t.Errorf("while combining: %v", err)
	}
}
