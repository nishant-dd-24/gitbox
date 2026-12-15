package app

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
)

// local runs the helper in process against dir, as the sandbox would
// against /workspace. It records what was asked.
type local struct {
	dir    string
	remote string // a bare repository standing in for GitHub
	writes []string
	err    error
	answer []byte
}

func (l *local) RunGit(ctx context.Context, c Call) ([]byte, error) {
	if l.err != nil {
		return nil, l.err
	}
	if l.answer != nil {
		return l.answer, nil
	}
	if c.Write {
		l.writes = append(l.writes, c.Name)
	}
	remote := ""
	if c.Network {
		remote = l.remote
	}
	return json.Marshal(gitop.Run(l.dir, remote, strings.NewReader(string(c.Request))))
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ada", "-c", "user.email=ada@example.com"}, args...)...)
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func project(t *testing.T) (*App, *local) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("one\n"), 0o644)
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "Start notes")
	l := &local{dir: dir}
	return &App{Repo: "octo/notes", Runner: l}, l
}

// Journey "See what changed" (addendum §5): the user edits a file and
// adds one, then asks what changed; Gitbox lists both and shows the edit,
// and nothing is written.
func TestJourneySeeWhatChanged(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("one\ntwo\n"), 0o644)
	os.WriteFile(filepath.Join(l.dir, "todo.txt"), []byte("buy milk\n"), 0o644)

	s, err := a.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.Branch != "main" || len(s.Files) != 2 {
		t.Fatalf("status = %+v", s)
	}
	d, err := a.Changes(ctx, false, []string{"notes.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 1 || d.Files[0].Added != 1 || !strings.Contains(d.Patch, "+two") {
		t.Fatalf("changes = %+v", d)
	}
	h, err := a.History(ctx, "", 0)
	if err != nil || len(h.Commits) != 1 || h.Commits[0].Subject != "Start notes" {
		t.Fatalf("history = %+v %v", h, err)
	}
	b, err := a.Branches(ctx)
	if err != nil || len(b.Branches) != 1 || !b.Branches[0].Current {
		t.Fatalf("branches = %+v %v", b, err)
	}
	if len(l.writes) != 0 {
		t.Fatalf("reading wrote: %v", l.writes)
	}
}

func TestProblems(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	kind := func(err error) string {
		var p *Problem
		if !errors.As(err, &p) {
			t.Fatalf("not a problem: %v", err)
		}
		if p.What == "" {
			t.Fatalf("a problem with no words: %+v", p)
		}
		return p.Kind
	}
	if _, err := a.History(ctx, "no-such-branch", 5); kind(err) != ProblemInput {
		t.Errorf("unknown branch: %v", err)
	}
	if _, err := a.History(ctx, "--all", 5); kind(err) != ProblemInput {
		t.Errorf("option as a revision: %v", err)
	}
	if _, err := a.Changes(ctx, false, []string{"/etc/passwd"}); kind(err) != ProblemInput {
		t.Errorf("absolute path: %v", err)
	}
	l.err = session.ErrNoWorkspace
	if _, err := a.Status(ctx); kind(err) != ProblemNoWorkspace || !errors.Is(err, session.ErrNoWorkspace) {
		t.Errorf("no workspace: %v", err)
	}
	l.err = errors.New("sandbox did not pass verification")
	if _, err := a.Status(ctx); kind(err) != ProblemSandbox {
		t.Errorf("sandbox: %v", err)
	}
	l.err, l.answer = nil, []byte(`{"version":1,"status":{"files":[{"path":"/etc/shadow","kind":"changed","index":".","worktree":"M"}]}}`)
	if _, err := a.Status(ctx); kind(err) != ProblemUntrusted {
		t.Errorf("hostile answer: %v", err)
	}
	l.answer = nil
	os.RemoveAll(filepath.Join(l.dir, ".git"))
	if _, err := a.Status(ctx); kind(err) != ProblemNotRepository {
		t.Errorf("not a repository: %v", err)
	}
}

// Journey "Save a checkpoint" (addendum §5.1): the user sees the changed
// files, picks some, reviews them with a suggested description, and saves;
// the checkpoint holds exactly those files and runs as a writing
// operation (a recovery snapshot first).
func TestJourneySaveCheckpoint(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	git(t, l.dir, "config", "user.name", "Ada")
	git(t, l.dir, "config", "user.email", "ada@example.com")
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("one\ntwo\n"), 0o644)
	os.WriteFile(filepath.Join(l.dir, "todo.txt"), []byte("buy milk\n"), 0o644)
	os.WriteFile(filepath.Join(l.dir, "scratch.txt"), []byte("not yet\n"), 0o644)

	p, err := a.PlanCheckpoint(ctx, []string{"notes.txt", "todo.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Suggestion != "Update 2 files" || len(p.New) != 1 || p.New[0] != "todo.txt" ||
		p.Diff == nil || len(p.Diff.Files) != 1 || !strings.Contains(p.Diff.Patch, "+two") {
		t.Fatalf("plan = %+v", p)
	}
	if len(l.writes) != 0 {
		t.Fatal("reviewing wrote")
	}
	saved, err := a.Checkpoint(ctx, p, "Add todo and a second note")
	if err != nil {
		t.Fatal(err)
	}
	if saved.Branch != "main" || len(l.writes) != 1 || l.writes[0] != gitop.OpCommit {
		t.Fatalf("saved %+v, writes %v", saved, l.writes)
	}
	h, _ := a.History(ctx, "", 1)
	if h.Commits[0].ID != saved.ID || h.Commits[0].Subject != "Add todo and a second note" {
		t.Fatalf("history = %+v", h.Commits)
	}
	s, _ := a.Status(ctx)
	if len(s.Files) != 1 || s.Files[0].Path != "scratch.txt" {
		t.Fatalf("left over = %+v", s.Files)
	}

	// One renamed file: the suggestion names it, and the old name goes too.
	git(t, l.dir, "mv", "notes.txt", "notes.md")
	p, err = a.PlanCheckpoint(ctx, []string{"notes.md"})
	if err != nil || p.Suggestion != "Rename notes.txt to notes.md" {
		t.Fatalf("rename plan = %+v %v", p, err)
	}
	if _, err := a.Checkpoint(ctx, p, p.Suggestion); err != nil {
		t.Fatal(err)
	}
	if s, _ := a.Status(ctx); len(s.Files) != 1 {
		t.Fatalf("after rename = %+v", s.Files)
	}

	var pr *Problem
	if _, err := a.PlanCheckpoint(ctx, []string{"notes.md"}); !errors.As(err, &pr) || pr.Kind != ProblemInput {
		t.Fatalf("unchanged file: %v", err)
	}
	if _, err := a.Checkpoint(ctx, p, "  "); !errors.As(err, &pr) || pr.Kind != ProblemInput {
		t.Fatalf("empty description: %v", err)
	}
}

// A checkpoint is refused while combined work still has conflicts.
func TestCheckpointRefusedInConflict(t *testing.T) {
	a, l := project(t)
	git(t, l.dir, "checkout", "-q", "-b", "side")
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("side\n"), 0o644)
	git(t, l.dir, "commit", "-q", "-am", "side")
	git(t, l.dir, "checkout", "-q", "main")
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("main\n"), 0o644)
	git(t, l.dir, "commit", "-q", "-am", "main")
	exec.Command("git", "-C", l.dir, "-c", "user.name=a", "-c", "user.email=b", "merge", "-q", "side").Run()
	_, err := a.PlanCheckpoint(context.Background(), nil)
	var pr *Problem
	if !errors.As(err, &pr) || pr.Kind != ProblemConflict || pr.Safe == "" {
		t.Fatalf("conflict: %v", err)
	}
}
