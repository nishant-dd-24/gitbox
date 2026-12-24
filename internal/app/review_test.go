//go:build !windows

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/trusted"
)

// watched is a project whose plans are checked against the repository's
// state, as in Trusted Mode, with its runner in process.
func watched(t *testing.T) (*App, *local) {
	t.Helper()
	a, l := project(t)
	if a.Watch == nil {
		r, err := trusted.Open(l.dir, trusted.Places{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close() })
		a.Watch = r
	}
	return a, l
}

func refusedAsChanged(t *testing.T, err error) {
	t.Helper()
	var pr *Problem
	if !errors.As(err, &pr) || pr.Kind != ProblemChanged || !strings.Contains(pr.What, "changed after the review") {
		t.Fatalf("want the repository-changed refusal, got %v", err)
	}
}

// TestRefusedAfterOutsideChange: in Trusted Mode another program can
// change the repository between the review and the operation; each kind
// of change refuses the reviewed plan, and Gitbox changes nothing.
func TestRefusedAfterOutsideChange(t *testing.T) {
	ctx := context.Background()
	write := func(t *testing.T, dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name   string
		change func(t *testing.T, dir string)
	}{
		{"edit of a file already changed", func(t *testing.T, dir string) { write(t, dir, "notes.txt", "two, and more typed later\n") }},
		{"a new file", func(t *testing.T, dir string) { write(t, dir, "new.txt", "x\n") }},
		{"a file staged", func(t *testing.T, dir string) { git(t, dir, "add", "notes.txt") }},
		{"a checkpoint saved", func(t *testing.T, dir string) { git(t, dir, "commit", "-q", "-am", "Outside") }},
		{"a branch switched", func(t *testing.T, dir string) { git(t, dir, "switch", "-q", "-c", "other") }},
		{"a merge in progress", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, ".git"), "MERGE_HEAD", gitOut(t, dir, "rev-parse", "HEAD")+"\n")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, l := watched(t)
			write(t, l.dir, "notes.txt", "two\n")
			p, err := a.PlanDiscard(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			c.change(t, l.dir)
			// Read without Git: git status would refresh the index, itself a
			// change the check sees.
			before, _ := os.ReadFile(filepath.Join(l.dir, "notes.txt"))
			_, err = a.Discard(ctx, p)
			refusedAsChanged(t, err)
			if len(l.writes) != 0 {
				t.Fatalf("a write was sent after the refusal: %v", l.writes)
			}
			if after, _ := os.ReadFile(filepath.Join(l.dir, "notes.txt")); string(after) != string(before) {
				t.Fatalf("notes.txt changed: %q, then %q", before, after)
			}
		})
	}
}

// TestUnchangedPlanRuns: with nothing changed, a reviewed plan runs;
// and a plan that was never reviewed is refused, not run.
func TestUnchangedPlanRuns(t *testing.T) {
	ctx := context.Background()
	a, l := watched(t)
	a.Identity = &gitop.Identity{Name: "Ada", Email: "ada@example.com"}
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("two\n"), 0o644)
	p, err := a.PlanCheckpoint(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Checkpoint(ctx, p, "Second notes"); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(gitOut(t, l.dir, "log", "-1", "--format=%s")); got != "Second notes" {
		t.Fatalf("checkpoint not saved: %q", got)
	}
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("three\n"), 0o644)
	if _, err := a.Discard(ctx, &DiscardPlan{}); err == nil || !strings.Contains(err.Error(), "without a review") {
		t.Fatalf("an unreviewed plan was not refused: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(l.dir, "notes.txt")); string(b) != "three\n" {
		t.Fatalf("notes.txt changed: %q", b)
	}
}

// TestFolderReplacedAfterReview: a folder moved away and replaced by
// another at the same path is refused, as the state cannot be read from
// the folder that was opened.
func TestFolderReplacedAfterReview(t *testing.T) {
	ctx := context.Background()
	a, l := watched(t)
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("two\n"), 0o644)
	p, err := a.PlanDiscard(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	moved := l.dir + "-moved"
	if err := os.Rename(l.dir, moved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(moved) })
	if err := os.Mkdir(l.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = a.Discard(ctx, p)
	var pr *Problem
	if !errors.As(err, &pr) || pr.Kind != ProblemChanged || !errors.Is(err, trusted.ErrReplaced) {
		t.Fatalf("want a refusal naming the replaced folder, got %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(moved, "notes.txt")); string(b) != "two\n" {
		t.Fatalf("the moved repository changed: %q", b)
	}
}
