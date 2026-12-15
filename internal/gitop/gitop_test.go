package gitop

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com", "GIT_COMMITTER_NAME=Ada",
		"GIT_COMMITTER_EMAIL=ada@example.com", "GIT_AUTHOR_DATE=1700000000 +0000", "GIT_COMMITTER_DATE=1700000000 +0000")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// do runs req through the helper and the host's parser, as a session does.
func do(t *testing.T, dir string, req Request) (*Result, error) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	req.Version = Version
	b, _ := json.Marshal(req)
	out, err := json.Marshal(Run(dir, strings.NewReader(string(b))))
	if err != nil {
		t.Fatal(err)
	}
	return ParseResult(&req, out)
}

func repo(t *testing.T) (dir, remote string) {
	remote = t.TempDir()
	git(t, remote, "init", "-q", "--bare", "-b", "main")
	dir = t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "a.txt", "one\n")
	write(t, dir, "old.txt", "rename me\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "first")
	git(t, dir, "remote", "add", "origin", remote)
	git(t, dir, "push", "-q", "-u", "origin", "main")
	write(t, dir, "a.txt", "one\ntwo\n")
	git(t, dir, "commit", "-q", "-am", "second\x1b[31m")
	return dir, remote
}

func TestStatus(t *testing.T) {
	dir, _ := repo(t)
	write(t, dir, "a.txt", "changed\n")
	write(t, dir, "new dir/ünï.txt", "x\n")
	git(t, dir, "mv", "old.txt", "new.txt")
	r, err := do(t, dir, Request{Op: OpStatus})
	if err != nil {
		t.Fatal(err)
	}
	s := r.Status
	if s.Branch != "main" || s.Upstream != "origin/main" || s.Ahead != 1 || s.Behind != 0 || !ValidID(s.Head) {
		t.Fatalf("status = %+v", s)
	}
	want := map[string]File{
		"a.txt":           {Path: "a.txt", Kind: KindChanged, Index: ".", Worktree: "M"},
		"new.txt":         {Path: "new.txt", Orig: "old.txt", Kind: KindRenamed, Index: "R", Worktree: "."},
		"new dir/ünï.txt": {Path: "new dir/ünï.txt", Kind: KindUntracked, Index: "?", Worktree: "?"},
	}
	if len(s.Files) != len(want) {
		t.Fatalf("files = %+v", s.Files)
	}
	for _, f := range s.Files {
		if want[f.Path] != f {
			t.Errorf("file %+v, want %+v", f, want[f.Path])
		}
	}
}

func TestStatusConflictAndEmpty(t *testing.T) {
	empty := t.TempDir()
	git(t, empty, "init", "-q", "-b", "main")
	r, err := do(t, empty, Request{Op: OpStatus})
	if err != nil || r.Status.Head != "" || r.Status.Branch != "main" || len(r.Status.Files) != 0 {
		t.Fatalf("empty repo: %+v %v", r, err)
	}
	dir, _ := repo(t)
	git(t, dir, "checkout", "-q", "-b", "side", "HEAD~1")
	write(t, dir, "a.txt", "one\nside\n")
	git(t, dir, "commit", "-q", "-am", "side")
	c := exec.Command("git", "-C", dir, "-c", "user.name=a", "-c", "user.email=b", "merge", "-q", "main")
	_ = c.Run() // conflicts
	r, err = do(t, dir, Request{Op: OpStatus})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Status.Files) != 1 || r.Status.Files[0].Kind != KindConflict || r.Status.Files[0].Path != "a.txt" {
		t.Fatalf("conflict status = %+v", r.Status.Files)
	}
}

func TestLog(t *testing.T) {
	dir, _ := repo(t)
	r, err := do(t, dir, Request{Op: OpLog, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	l := r.Log
	if len(l.Commits) != 1 || !l.More || l.Commits[0].Subject != "second\x1b[31m" || l.Commits[0].Author != "Ada" ||
		l.Commits[0].When != 1700000000 || len(l.Commits[0].Parents) != 1 {
		t.Fatalf("log = %+v", l)
	}
	r, err = do(t, dir, Request{Op: OpLog, Rev: "main~1", Limit: 10})
	if err != nil || len(r.Log.Commits) != 1 || r.Log.More || len(r.Log.Commits[0].Parents) != 0 {
		t.Fatalf("log main~1 = %+v %v", r, err)
	}
	if _, err = do(t, dir, Request{Op: OpLog, Rev: "nope", Limit: 10}); !isKind(err, ErrBadRevision) {
		t.Fatalf("unknown revision: %v", err)
	}
	empty := t.TempDir()
	git(t, empty, "init", "-q")
	if r, err = do(t, empty, Request{Op: OpLog, Limit: 5}); err != nil || len(r.Log.Commits) != 0 {
		t.Fatalf("empty log = %+v %v", r, err)
	}
}

func isKind(err error, kind string) bool {
	var e *Error
	return errors.As(err, &e) && e.Kind == kind
}

func TestBranches(t *testing.T) {
	dir, _ := repo(t)
	git(t, dir, "branch", "topic")
	r, err := do(t, dir, Request{Op: OpBranches})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Branch{}
	for _, b := range r.Branches.Branches {
		got[b.Name] = b
	}
	if m := got["main"]; !m.Current || m.Upstream != "origin/main" || m.Ahead != 1 || m.Remote {
		t.Errorf("main = %+v", m)
	}
	if b := got["topic"]; b.Current || b.Upstream != "" {
		t.Errorf("topic = %+v", b)
	}
	if o := got["origin/main"]; !o.Remote {
		t.Errorf("origin/main = %+v", o)
	}
	if len(got) != 3 {
		t.Errorf("branches = %+v", got)
	}
}

func TestDiff(t *testing.T) {
	dir, _ := repo(t)
	write(t, dir, "a.txt", "one\nthree\n")
	write(t, dir, "bin", "\x00\x01")
	git(t, dir, "add", "bin")
	r, err := do(t, dir, Request{Op: OpDiff})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Diff.Files) != 1 || r.Diff.Files[0] != (DiffFile{Path: "a.txt", Added: 1, Deleted: 1}) ||
		!strings.Contains(r.Diff.Patch, "+three") || r.Diff.Truncated {
		t.Fatalf("diff = %+v", r.Diff)
	}
	r, err = do(t, dir, Request{Op: OpDiff, Staged: true})
	if err != nil || len(r.Diff.Files) != 1 || !r.Diff.Files[0].Binary {
		t.Fatalf("staged diff = %+v %v", r, err)
	}
	r, err = do(t, dir, Request{Op: OpDiff, Paths: []string{"bin"}})
	if err != nil || len(r.Diff.Files) != 0 {
		t.Fatalf("diff limited to an unchanged path = %+v %v", r, err)
	}
}

func TestNotRepository(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ".git", "gitdir: /etc\n")
	if _, err := do(t, dir, Request{Op: OpStatus}); !isKind(err, ErrNotRepository) {
		t.Fatalf("a .git file: %v", err)
	}
}

func TestRequestCheck(t *testing.T) {
	bad := []Request{
		{Version: 2, Op: OpStatus},
		{Version: 1, Op: "push"},
		{Version: 1, Op: OpStatus, Rev: "x"},
		{Version: 1, Op: OpLog, Limit: 0},
		{Version: 1, Op: OpLog, Limit: MaxCommits + 1},
		{Version: 1, Op: OpLog, Limit: 1, Rev: "--output=/tmp/x"},
		{Version: 1, Op: OpLog, Limit: 1, Rev: "a..b"},
		{Version: 1, Op: OpLog, Limit: 1, Rev: "main@{1}"},
		{Version: 1, Op: OpDiff, Paths: []string{"-p"}},
		{Version: 1, Op: OpDiff, Paths: []string{"/etc/passwd"}},
		{Version: 1, Op: OpDiff, Paths: []string{"a\x00b"}},
	}
	for _, r := range bad {
		if r.Check() == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	for _, rev := range []string{"HEAD", "HEAD~2", "main^", "origin/main", "v1.0", strings.Repeat("a", 40)} {
		if !ValidRev(rev) {
			t.Errorf("refused rev %q", rev)
		}
	}
	if _, err := ParseRequest(strings.NewReader(`{"version":1,"op":"status","extra":1}`)); err == nil {
		t.Error("accepted an unknown field")
	}
}

func TestParseResultRefuses(t *testing.T) {
	id := strings.Repeat("a", 40)
	st := &Request{Version: 1, Op: OpStatus}
	lg := &Request{Version: 1, Op: OpLog, Limit: 1}
	br := &Request{Version: 1, Op: OpBranches}
	cases := []struct {
		req  *Request
		body string
	}{
		{st, `{"version":1}`},
		{st, `{"version":2,"status":{"files":[]}}`},
		{st, `{"version":1,"status":{"files":[]},"extra":true}`},
		{st, `{"version":1,"status":{"files":[]}} {}`},
		{st, `{"version":1,"status":{"files":[]},"log":{"commits":[]}}`},
		{st, `{"version":1,"status":{"head":"zz","files":[]}}`},
		{st, `{"version":1,"status":{"branch":"-x","files":[]}}`},
		{st, `{"version":1,"status":{"ahead":1,"files":[]}}`},
		{st, `{"version":1,"status":{"files":[{"path":"../../x","kind":"weird","index":".","worktree":"M"}]}}`},
		{st, `{"version":1,"status":{"files":[{"path":"/etc/x","kind":"changed","index":".","worktree":"M"}]}}`},
		{st, `{"version":1,"status":{"files":[{"path":"x","kind":"renamed","index":"R","worktree":"."}]}}`},
		{st, `{"version":1,"status":{"files":[{"path":"x","kind":"changed","index":"Z","worktree":"."}]}}`},
		{lg, `{"version":1,"log":{"commits":[{"id":"` + id + `","parents":[],"author":"","email":"","when":1,"subject":""},{"id":"` + id + `","parents":[],"author":"","email":"","when":1,"subject":""}]}}`},
		{lg, `{"version":1,"log":{"commits":[{"id":"` + id + `","parents":["x"],"author":"","email":"","when":1,"subject":""}]}}`},
		{br, `{"version":1,"branches":{"branches":[{"name":"a","head":"` + id + `","current":true},{"name":"b","head":"` + id + `","current":true}]}}`},
		{br, `{"version":1,"branches":{"branches":[{"name":"origin/a","remote":true,"head":"` + id + `","current":true}]}}`},
		{st, `{"version":1,"error":{"kind":"surprise"}}`},
		{st, `{"version":1,"error":{"kind":"git_failed"},"status":{"files":[]}}`},
	}
	for _, c := range cases {
		if _, err := ParseResult(c.req, []byte(c.body)); !errors.Is(err, ErrMalformed) {
			t.Errorf("accepted %s: %v", c.body, err)
		}
	}
	if _, err := ParseResult(st, []byte(`{"version":1,"error":{"kind":"git_failed","detail":"x"}}`)); !isKind(err, ErrGitFailed) {
		t.Errorf("a reported failure: %v", err)
	}
}

func TestCommit(t *testing.T) {
	dir, _ := repo(t)
	git(t, dir, "config", "user.name", "Ada")
	git(t, dir, "config", "user.email", "ada@example.com")
	write(t, dir, "a.txt", "edited\n")
	write(t, dir, "keep.txt", "not chosen\n")
	write(t, dir, ":(glob)*", "a file with a pathspec-looking name\n")
	write(t, dir, "staged.txt", "staged before\n")
	git(t, dir, "add", "staged.txt")
	head := git(t, dir, "rev-parse", "HEAD")

	r, err := do(t, dir, Request{Op: OpCommit, Message: "Save a and the odd file\n", Paths: []string{"a.txt", ":(glob)*"}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Commit.Branch != "main" || r.Commit.ID != git(t, dir, "rev-parse", "HEAD") || git(t, dir, "rev-parse", "HEAD~1") != head {
		t.Fatalf("commit = %+v", r.Commit)
	}
	if got := git(t, dir, "show", "--name-only", "--format=%s", "HEAD"); got != "Save a and the odd file\n\n:(glob)*\na.txt" {
		t.Fatalf("recorded %q", got)
	}
	// What was staged before stays staged; the file not chosen stays out.
	if got := git(t, dir, "diff", "--cached", "--name-only"); got != "staged.txt" {
		t.Fatalf("still staged: %q", got)
	}
	if got := git(t, dir, "status", "--porcelain", "--", "keep.txt"); got != "?? keep.txt" {
		t.Fatalf("keep.txt: %q", got)
	}

	if _, err := do(t, dir, Request{Op: OpCommit, Message: "again", Paths: []string{"a.txt"}}); !isKind(err, ErrNothingToSave) {
		t.Fatalf("nothing to save: %v", err)
	}
	git(t, dir, "config", "--unset", "user.email")
	git(t, dir, "config", "user.useConfigOnly", "true")
	write(t, dir, "a.txt", "edited again\n")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null") // the host's own identity
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL", "EMAIL"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	if _, err := do(t, dir, Request{Op: OpCommit, Message: "who", Paths: []string{"a.txt"}}); !isKind(err, ErrNoIdentity) {
		t.Fatalf("no identity: %v", err)
	}
	// The user's identity fills in when the repository has none ...
	me := &Identity{Name: "Grace", Email: "grace@example.com"}
	if _, err := do(t, dir, Request{Op: OpCommit, Message: "mine", Paths: []string{"a.txt"}, Identity: me}); err != nil {
		t.Fatal(err)
	}
	if got := git(t, dir, "log", "-1", "--format=%an <%ae> %cn"); got != "Grace <grace@example.com> Grace" {
		t.Fatalf("recorded as %q", got)
	}
	// ... and the repository's own wins when it has one.
	git(t, dir, "config", "user.email", "ada@example.com")
	write(t, dir, "a.txt", "third\n")
	if _, err := do(t, dir, Request{Op: OpCommit, Message: "repo's", Paths: []string{"a.txt"}, Identity: me}); err != nil {
		t.Fatal(err)
	}
	if got := git(t, dir, "log", "-1", "--format=%an <%ae>"); got != "Ada <ada@example.com>" {
		t.Fatalf("recorded as %q", got)
	}
	for _, bad := range []*Identity{{Name: "x", Email: ""}, {Name: "a\nb", Email: "e"}, {Name: "a", Email: "<e>"}} {
		if (&Request{Version: 1, Op: OpCommit, Message: "m", Paths: []string{"a"}, Identity: bad}).Check() == nil {
			t.Errorf("accepted identity %+v", bad)
		}
	}
	for _, bad := range []Request{
		{Version: 1, Op: OpCommit, Message: "x"},
		{Version: 1, Op: OpCommit, Message: "  \n", Paths: []string{"a"}},
		{Version: 1, Op: OpCommit, Message: "x\x00y", Paths: []string{"a"}},
		{Version: 1, Op: OpCommit, Message: "x", Paths: []string{"a"}, Staged: true},
	} {
		if bad.Check() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestDiffAgainstRev(t *testing.T) {
	dir, _ := repo(t)
	write(t, dir, "a.txt", "staged\n")
	git(t, dir, "add", "a.txt")
	write(t, dir, "old.txt", "worktree\n")
	r, err := do(t, dir, Request{Op: OpDiff, Rev: "HEAD"})
	if err != nil || len(r.Diff.Files) != 2 {
		t.Fatalf("diff HEAD = %+v %v", r, err)
	}
	if _, err := do(t, dir, Request{Op: OpDiff, Rev: "nope"}); !isKind(err, ErrBadRevision) {
		t.Fatalf("bad rev: %v", err)
	}
	if (&Request{Version: 1, Op: OpDiff, Rev: "HEAD", Staged: true}).Check() == nil {
		t.Fatal("accepted staged with a revision")
	}
}
