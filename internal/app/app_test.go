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
	writes []string
	err    error
	answer []byte
}

func (l *local) RunGit(ctx context.Context, name string, req []byte, write bool) ([]byte, error) {
	if l.err != nil {
		return nil, l.err
	}
	if l.answer != nil {
		return l.answer, nil
	}
	if write {
		l.writes = append(l.writes, name)
	}
	return json.Marshal(gitop.Run(l.dir, strings.NewReader(string(req))))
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
