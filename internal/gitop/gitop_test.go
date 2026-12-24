package gitop

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

// The system's own Git settings play no part here: Git for Windows, for
// one, comes with core.autocrlf on.
func TestMain(m *testing.M) {
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.Exit(m.Run())
}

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
	return doAt(t, dir, "", req)
}

// doAt is do with remote as the broker's URL.
func doAt(t *testing.T, dir, remote string, req Request) (*Result, error) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	req.Version = Version
	b, _ := json.Marshal(req)
	out, err := json.Marshal(Run(dir, remote, strings.NewReader(string(b))))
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

// A commit message may have one line of any length; the texts of a log
// are cut like every other text in a result.
func TestLogCutsLongTexts(t *testing.T) {
	dir, _ := repo(t)
	long := "x" + strings.Repeat("\u00e9", MaxTextBytes) // the cut falls inside a character
	write(t, dir, "msg", long+"\n")
	git(t, dir, "commit", "-q", "--allow-empty", "--author", strings.Repeat("N", 6000)+" <"+strings.Repeat("m", 6000)+"@example.com>", "-F", "msg")
	r, err := do(t, dir, Request{Op: OpLog, Limit: 2})
	if err != nil || len(r.Log.Commits) != 2 {
		t.Fatalf("log = %+v %v", r, err)
	}
	c := r.Log.Commits[0]
	for what, s := range map[string]string{"subject": c.Subject, "author": c.Author, "email": c.Email} {
		if len(s) > MaxTextBytes || len(s) < MaxTextBytes-3 || !utf8.ValidString(s) {
			t.Errorf("%s: %d bytes, valid %v", what, len(s), utf8.ValidString(s))
		}
	}
	if !strings.HasPrefix(long, c.Subject) {
		t.Errorf("the subject is not the start of the message")
	}
	if r.Log.Commits[1].Subject != "second\x1b[31m" {
		t.Errorf("next commit %q", r.Log.Commits[1].Subject)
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
	// A name that Git would read as a pattern, were paths not literal.
	odd := ":(glob)*"
	if runtime.GOOS == "windows" {
		odd = "[a-z].txt" // no ":" and no "*" in names there
	}
	git(t, dir, "config", "user.name", "Ada")
	git(t, dir, "config", "user.email", "ada@example.com")
	write(t, dir, "a.txt", "edited\n")
	write(t, dir, "keep.txt", "not chosen\n")
	write(t, dir, odd, "a file with a pathspec-looking name\n")
	write(t, dir, "staged.txt", "staged before\n")
	git(t, dir, "add", "staged.txt")
	head := git(t, dir, "rev-parse", "HEAD")

	r, err := do(t, dir, Request{Op: OpCommit, Message: "Save a and the odd file\n", Paths: []string{"a.txt", odd}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Commit.Branch != "main" || r.Commit.ID != git(t, dir, "rev-parse", "HEAD") || git(t, dir, "rev-parse", "HEAD~1") != head {
		t.Fatalf("commit = %+v", r.Commit)
	}
	if got := git(t, dir, "show", "--name-only", "--format=%s", "HEAD"); got != "Save a and the odd file\n\n"+odd+"\na.txt" {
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

// clone makes a second working copy of remote, standing for someone else.
func clone(t *testing.T, remote string) string {
	other := t.TempDir()
	git(t, other, "clone", "-q", remote, ".")
	return other
}

func TestNetwork(t *testing.T) {
	dir, remote := repo(t) // main is one commit ahead of remote
	if _, err := do(t, dir, Request{Op: OpFetch}); !isKind(err, ErrBadRequest) {
		t.Fatalf("fetch without a remote: %v", err)
	}

	// Commits to upload: main since origin/main.
	r, err := doAt(t, dir, remote, Request{Op: OpLog, Rev: "main", Since: "origin/main", Limit: 10})
	if err != nil || len(r.Log.Commits) != 1 || !strings.HasPrefix(r.Log.Commits[0].Subject, "second") {
		t.Fatalf("log since: %+v %v", r, err)
	}
	if _, err := do(t, dir, Request{Op: OpLog, Since: "nope", Limit: 10}); !isKind(err, ErrBadRevision) {
		t.Fatalf("log since a missing rev: %v", err)
	}

	head := git(t, dir, "rev-parse", "HEAD")
	old := git(t, dir, "rev-parse", "origin/main")
	r, err = doAt(t, dir, remote, Request{Op: OpPush, Branch: "main"})
	if err != nil || *r.Moved != (Moved{Branch: "main", Old: old, New: head}) {
		t.Fatalf("push: %+v %v", r, err)
	}
	if got := git(t, remote, "rev-parse", "main"); got != head {
		t.Fatalf("remote main %s, want %s", got, head)
	}
	r, err = doAt(t, dir, remote, Request{Op: OpPush, Branch: "main"})
	if err != nil || r.Moved.Old != head || r.Moved.New != head {
		t.Fatalf("push again: %+v %v", r, err)
	}

	// A new branch is created and tracked.
	git(t, dir, "branch", "feature")
	r, err = doAt(t, dir, remote, Request{Op: OpPush, Branch: "feature"})
	if err != nil || r.Moved.Old != "" || r.Moved.New != head {
		t.Fatalf("push new branch: %+v %v", r, err)
	}
	if got := git(t, dir, "config", "--get", "branch.feature.merge"); got != "refs/heads/feature" {
		t.Fatalf("feature tracks %q", got)
	}
	if _, err := doAt(t, dir, remote, Request{Op: OpPush, Branch: "nope"}); !isKind(err, ErrBadRevision) {
		t.Fatalf("push a missing branch: %v", err)
	}

	// Someone else uploads: ours is refused, never forced.
	other := clone(t, remote)
	write(t, other, "b.txt", "theirs\n")
	git(t, other, "add", "b.txt")
	git(t, other, "commit", "-q", "-m", "theirs")
	git(t, other, "push", "-q", "origin", "main")
	theirs := git(t, other, "rev-parse", "HEAD")
	write(t, dir, "c.txt", "ours\n")
	git(t, dir, "add", "c.txt")
	git(t, dir, "commit", "-q", "-m", "ours")
	if _, err := doAt(t, dir, remote, Request{Op: OpPush, Branch: "main"}); !isKind(err, ErrRejected) {
		t.Fatalf("push behind: %v", err)
	}
	if got := git(t, remote, "rev-parse", "main"); got != theirs {
		t.Fatal("their work was overwritten")
	}
	// Both have new work: get latest refuses to merge.
	if _, err := doAt(t, dir, remote, Request{Op: OpPull, Branch: "main"}); !isKind(err, ErrDiverged) {
		t.Fatalf("pull diverged: %v", err)
	}
	// Fetch shows how far apart they are.
	r, err = doAt(t, dir, remote, Request{Op: OpFetch})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range r.Branches.Branches {
		if b.Name == "main" && !b.Remote && (b.Ahead != 1 || b.Behind != 1) {
			t.Fatalf("main after fetch: %+v", b)
		}
	}

	// Only GitHub moved: get latest fast-forwards.
	git(t, dir, "reset", "-q", "--hard", "HEAD~1")
	r, err = doAt(t, dir, remote, Request{Op: OpPull, Branch: "main"})
	if err != nil || r.Moved.Old != head || r.Moved.New != theirs {
		t.Fatalf("pull: %+v %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); err != nil {
		t.Fatal("working tree not updated")
	}
	r, err = doAt(t, dir, remote, Request{Op: OpPull, Branch: "main"})
	if err != nil || r.Moved.Old != theirs || r.Moved.New != theirs {
		t.Fatalf("pull again: %+v %v", r, err)
	}

	// A local change git would overwrite stops it.
	write(t, other, "b.txt", "theirs, changed\n")
	git(t, other, "commit", "-q", "-am", "theirs again")
	git(t, other, "push", "-q", "origin", "main")
	write(t, dir, "b.txt", "my edit\n")
	if _, err := doAt(t, dir, remote, Request{Op: OpPull, Branch: "main"}); !isKind(err, ErrLocalChanges) {
		t.Fatalf("pull over local changes: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "b.txt")); string(b) != "my edit\n" {
		t.Fatal("local change lost")
	}
	git(t, dir, "checkout", "-q", "--", "b.txt")

	// A branch that is not checked out is moved without touching files.
	git(t, other, "fetch", "-q", "origin", "feature:feature")
	git(t, other, "checkout", "-q", "feature")
	write(t, other, "f.txt", "f\n")
	git(t, other, "add", "f.txt")
	git(t, other, "commit", "-q", "-m", "feature work")
	git(t, other, "push", "-q", "origin", "feature")
	r, err = doAt(t, dir, remote, Request{Op: OpPull, Branch: "feature"})
	if err != nil || r.Moved.New != git(t, other, "rev-parse", "HEAD") {
		t.Fatalf("pull feature: %+v %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "f.txt")); err == nil {
		t.Fatal("pulling another branch touched the working tree")
	}

	// A branch never uploaded has nothing to get.
	git(t, dir, "branch", "local-only")
	if _, err := doAt(t, dir, remote, Request{Op: OpPull, Branch: "local-only"}); !isKind(err, ErrNoUpstream) {
		t.Fatalf("pull local-only: %v", err)
	}
}

func TestNetworkRequests(t *testing.T) {
	for _, r := range []Request{
		{Op: OpPush},
		{Op: OpPush, Branch: "-x"},
		{Op: OpPush, Branch: "main", Rev: "HEAD"},
		{Op: OpPull, Branch: "main", Paths: []string{"a"}},
		{Op: OpFetch, Branch: "main"},
		{Op: OpStatus, Since: "HEAD"},
		{Op: OpLog, Limit: 1, Since: "-x"},
	} {
		r.Version = Version
		if r.Check() == nil {
			t.Errorf("%+v accepted", r)
		}
	}
	for _, u := range []string{"http://127.0.0.1:1/o/r.git"} {
		if !RemoteOK(u) {
			t.Errorf("%s refused", u)
		}
	}
	for _, u := range []string{"", "file:///tmp/r", "http://127.0.0.1:1/o/r.git ", "http://evil/o/r.git", "--upload-pack=x"} {
		if RemoteOK(u) {
			t.Errorf("%q accepted", u)
		}
	}
}

func TestSwitchAndDeleteBranch(t *testing.T) {
	dir, remote := repo(t)
	head := git(t, dir, "rev-parse", "HEAD")
	first := git(t, dir, "rev-parse", "HEAD~1")

	// Create at an older checkpoint, carrying an unsaved change along.
	write(t, dir, "notes.txt", "unsaved\n")
	r, err := do(t, dir, Request{Op: OpSwitch, Branch: "idea", Create: true, Rev: "HEAD~1"})
	if err != nil || *r.Moved != (Moved{Branch: "idea", Old: head, New: first}) {
		t.Fatalf("create: %+v %v", r, err)
	}
	if got := git(t, dir, "symbolic-ref", "--short", "HEAD"); got != "idea" {
		t.Fatalf("on %s", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "notes.txt")); string(b) != "unsaved\n" {
		t.Fatal("unsaved change lost")
	}
	if _, err := do(t, dir, Request{Op: OpSwitch, Branch: "idea", Create: true}); !isKind(err, ErrExists) {
		t.Fatalf("create twice: %v", err)
	}
	if _, err := do(t, dir, Request{Op: OpSwitch, Branch: "nope"}); !isKind(err, ErrBadRevision) {
		t.Fatalf("switch to nothing: %v", err)
	}

	// A change git would overwrite stops the switch.
	write(t, dir, "a.txt", "edited on idea\n")
	if _, err := do(t, dir, Request{Op: OpSwitch, Branch: "main"}); !isKind(err, ErrLocalChanges) {
		t.Fatalf("switch over a change: %v", err)
	}
	if got := git(t, dir, "symbolic-ref", "--short", "HEAD"); got != "idea" {
		t.Fatal("switched anyway")
	}
	git(t, dir, "checkout", "-q", "--", "a.txt")
	if r, err = do(t, dir, Request{Op: OpSwitch, Branch: "main"}); err != nil || r.Moved.New != head {
		t.Fatalf("switch back: %+v %v", r, err)
	}

	// A branch only on GitHub (as last fetched) becomes a tracking branch.
	other := clone(t, remote)
	git(t, other, "checkout", "-q", "-b", "theirs")
	write(t, other, "t.txt", "t\n")
	git(t, other, "add", "t.txt")
	git(t, other, "commit", "-q", "-m", "theirs")
	git(t, other, "push", "-q", "origin", "theirs")
	if _, err := doAt(t, dir, remote, Request{Op: OpFetch}); err != nil {
		t.Fatal(err)
	}
	if r, err = do(t, dir, Request{Op: OpSwitch, Branch: "theirs"}); err != nil || r.Moved.New != git(t, other, "rev-parse", "HEAD") {
		t.Fatalf("switch to theirs: %+v %v", r, err)
	}
	if got := git(t, dir, "config", "--get", "branch.theirs.merge"); got != "refs/heads/theirs" {
		t.Fatalf("theirs tracks %q", got)
	}
	git(t, dir, "checkout", "-q", "main")

	// Delete: never the current branch; work only on the branch needs force
	// and is kept.
	if _, err := do(t, dir, Request{Op: OpDeleteBranch, Branch: "main"}); !isKind(err, ErrCurrent) {
		t.Fatalf("delete current: %v", err)
	}
	git(t, dir, "checkout", "-q", "idea")
	write(t, dir, "i.txt", "idea\n")
	git(t, dir, "add", "i.txt")
	git(t, dir, "commit", "-q", "-m", "idea work")
	idea := git(t, dir, "rev-parse", "HEAD")
	git(t, dir, "checkout", "-q", "main")
	_, err = do(t, dir, Request{Op: OpDeleteBranch, Branch: "idea"})
	var e *Error
	if !errors.As(err, &e) || e.Kind != ErrUnmerged || e.Detail != "1" {
		t.Fatalf("delete unmerged: %v", err)
	}
	if r, err = do(t, dir, Request{Op: OpDeleteBranch, Branch: "idea", Force: true}); err != nil || r.Moved.Old != idea || r.Moved.New != "" {
		t.Fatalf("delete with force: %+v %v", r, err)
	}
	if got := git(t, dir, "rev-parse", KeptRef("idea", idea)); got != idea {
		t.Fatal("deleted work not kept")
	}
	if out := git(t, dir, "branch", "--list", "idea"); out != "" {
		t.Fatal("not deleted")
	}
	// theirs is on GitHub too, so no force is needed; its settings go.
	if _, err := do(t, dir, Request{Op: OpDeleteBranch, Branch: "theirs"}); err != nil {
		t.Fatal(err)
	}
	if c := exec.Command("git", "-C", dir, "config", "--get", "branch.theirs.merge"); c.Run() == nil {
		t.Fatal("settings left behind")
	}
	if got := git(t, remote, "rev-parse", "theirs"); got == "" {
		t.Fatal("GitHub's copy touched")
	}
	if _, err := do(t, dir, Request{Op: OpDeleteBranch, Branch: "gone"}); !isKind(err, ErrBadRevision) {
		t.Fatalf("delete missing: %v", err)
	}

	// A branch that is deleted on GitHub is no longer up to date with
	// anything.
	if _, err := do(t, dir, Request{Op: OpSwitch, Branch: "theirs"}); err != nil {
		t.Fatal(err)
	}
	r, err = do(t, dir, Request{Op: OpStatus})
	if err != nil || r.Status.Upstream != "origin/theirs" || r.Status.Missing {
		t.Fatalf("status on theirs: %+v %v", r, err)
	}
	git(t, other, "push", "-q", "origin", "--delete", "theirs")
	if _, err := doAt(t, dir, remote, Request{Op: OpFetch}); err != nil {
		t.Fatal(err)
	}
	if r, err = do(t, dir, Request{Op: OpStatus}); err != nil || r.Status.Upstream != "origin/theirs" || !r.Status.Missing {
		t.Fatalf("status once theirs is gone: %+v %v", r, err)
	}

	for _, r := range []Request{
		{Op: OpSwitch, Branch: "x", Rev: "HEAD"},
		{Op: OpSwitch, Branch: "x", Force: true},
		{Op: OpDeleteBranch, Branch: "x", Create: true},
		{Op: OpDeleteBranch, Branch: "-x"},
		{Op: OpStatus, Create: true},
	} {
		r.Version = Version
		if r.Check() == nil {
			t.Errorf("%+v accepted", r)
		}
	}
}

// Keeping both puts our lines before theirs where both changed something,
// and keeps what each side changed elsewhere.
func TestResolveBoth(t *testing.T) {
	dir, _ := repo(t)
	project := "<ItemGroup>\n  <Content Include=\"Default.aspx\" />\n</ItemGroup>\n1\n2\n3\n4\n5\nend\n"
	write(t, dir, "p.csproj", project)
	write(t, dir, "both.txt", "x\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "project")
	git(t, dir, "checkout", "-q", "-b", "idea")
	page := "  <Content Include=\"Default.aspx\" />\n"
	write(t, dir, "p.csproj", strings.Replace(strings.Replace(project, page, page+"  <Content Include=\"Contact.aspx\" />\n", 1), "end", "their end", 1))
	write(t, dir, "new.txt", "theirs\n")
	git(t, dir, "rm", "-q", "both.txt")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "idea")
	git(t, dir, "checkout", "-q", "main")
	write(t, dir, "p.csproj", strings.Replace(project, page, page+"  <Content Include=\"About.aspx\" />\n", 1))
	write(t, dir, "new.txt", "ours\n")
	write(t, dir, "both.txt", "changed\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "main")
	r, err := do(t, dir, Request{Op: OpMerge, Rev: "idea", Identity: &Identity{Name: "Ada", Email: "ada@example.com"}})
	if err != nil || strings.Join(r.Combined.Conflicts, ",") != "both.txt,new.txt,p.csproj" {
		t.Fatalf("merge: %+v %v", r, err)
	}
	r, err = do(t, dir, Request{Op: OpConflict, Paths: []string{"p.csproj"}})
	if err != nil || r.Conflict.Cut || !strings.Contains(r.Conflict.Patch, "\n-  <Content Include=\"About.aspx\" />\n+  <Content Include=\"Contact.aspx\" />\n") || !strings.Contains(r.Conflict.Patch, "\n-end\n+their end\n") {
		t.Fatalf("the differences: %+v %v", r, err)
	}
	if r, err = do(t, dir, Request{Op: OpConflict, Paths: []string{"both.txt"}}); err != nil || r.Conflict.HasTheirs || r.Conflict.Patch != "" {
		t.Fatalf("a deleted file: %+v %v", r, err)
	}
	if _, err := do(t, dir, Request{Op: OpResolve, Paths: []string{"p.csproj", "both.txt"}, Take: TakeBoth}); !isKind(err, ErrConflict) {
		t.Fatalf("both of a deleted file: %v", err)
	}
	// What was typed into the file does not end up half in it.
	write(t, dir, "p.csproj", "<<<<<<< half\n")
	if _, err := do(t, dir, Request{Op: OpResolve, Paths: []string{"p.csproj", "new.txt"}, Take: TakeBoth}); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(strings.Replace(project, page, page+"  <Content Include=\"About.aspx\" />\n  <Content Include=\"Contact.aspx\" />\n", 1), "end", "their end", 1)
	if got, _ := os.ReadFile(filepath.Join(dir, "p.csproj")); string(got) != want {
		t.Errorf("the project has\n%s", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "new.txt")); string(got) != "ours\ntheirs\n" {
		t.Errorf("a file both added: %q", got)
	}
	if out := git(t, dir, "ls-files", "-u"); !strings.Contains(out, "both.txt") || strings.Contains(out, "p.csproj") {
		t.Errorf("still to settle: %s", out)
	}
}

func TestHasMarkers(t *testing.T) {
	for in, want := range map[string]bool{"a\n=======\r\nb": true, "a\n=======\nb": true, "a ======= b\n": false, "========\n": false} {
		if hasMarkers([]byte(in)) != want {
			t.Errorf("%q: markers %v", in, !want)
		}
	}
}

func TestBothSides(t *testing.T) {
	for in, want := range map[string]string{
		"a\n<<<<<<< ours\nb\n=======\nc\n>>>>>>> theirs\nd":                          "a\nb\nc\nd",
		"<<<<<<< ours\r\nb\r\n=======\r\nc\r\n>>>>>>> theirs\r\n":                    "b\r\nc\r\n",
		"<<<<<<< ours\n=======\nc\n>>>>>>> theirs\n<<<<<<< o\nx\n=======\n>>>>>>> t": "c\nx\n",
		"nothing\n":                     "",
		"Title\n=======\n":              "",
		"<<<<<<< ours\nb\n=======\nc\n": "",
		"<<<<<<< ours\nTitle\n=======\n=======\nc\n>>>>>>> theirs\n": "",
	} {
		if got, ok := bothSides([]byte(in)); string(got) != want || ok != (want != "") {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
}

func TestMergeAndResolve(t *testing.T) {
	dir, _ := repo(t)
	git(t, dir, "checkout", "-q", "-b", "idea")
	write(t, dir, "a.txt", "one\ntwo\nidea\n")
	write(t, dir, "i.txt", "idea\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "idea")
	git(t, dir, "checkout", "-q", "main")
	write(t, dir, "m.txt", "main\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "main")
	main2 := git(t, dir, "rev-parse", "HEAD")

	// A clean combination makes a commit.
	r, err := do(t, dir, Request{Op: OpMerge, Rev: "idea", Identity: &Identity{Name: "Ada", Email: "ada@example.com"}})
	if err != nil || r.Combined.Old != main2 || r.Combined.New == "" || len(r.Combined.Conflicts) != 0 || r.Combined.Branch != "main" {
		t.Fatalf("merge: %+v %v", r, err)
	}
	if parents := git(t, dir, "log", "-1", "--format=%P"); len(strings.Fields(parents)) != 2 {
		t.Fatalf("not a merge commit: %s", parents)
	}
	if msg := git(t, dir, "log", "-1", "--format=%s"); msg != "Merge branch 'idea' into main" {
		t.Fatalf("message: %q", msg)
	}
	git(t, dir, "reset", "-q", "--hard", main2)
	idea := git(t, dir, "rev-parse", "idea")
	do(t, dir, Request{Op: OpMerge, Rev: idea, Identity: &Identity{Name: "Ada", Email: "ada@example.com"}})
	if msg := git(t, dir, "log", "-1", "--format=%s"); msg != "Merge commit '"+idea+"'" {
		t.Fatalf("message by id: %q", msg)
	}

	// A conflicting one stops, lists the files and reports the state.
	git(t, dir, "reset", "-q", "--hard", main2)
	write(t, dir, "a.txt", "one\ntwo\nmain\n")
	git(t, dir, "commit", "-q", "-am", "main edit")
	git(t, dir, "rm", "-q", "old.txt")
	git(t, dir, "commit", "-q", "-m", "drop old")
	git(t, dir, "checkout", "-q", "idea")
	write(t, dir, "old.txt", "changed on idea\n")
	git(t, dir, "commit", "-q", "-am", "edit old")
	git(t, dir, "checkout", "-q", "main")
	before := git(t, dir, "rev-parse", "HEAD")
	id := &Identity{Name: "Ada", Email: "ada@example.com"}
	r, err = do(t, dir, Request{Op: OpMerge, Rev: "idea", Identity: id})
	if err != nil || r.Combined.New != "" || strings.Join(r.Combined.Conflicts, ",") != "a.txt,old.txt" {
		t.Fatalf("conflicting merge: %+v %v", r, err)
	}
	if _, err := do(t, dir, Request{Op: OpMerge, Rev: "idea"}); !isKind(err, ErrConflict) {
		t.Fatalf("merge during a merge: %v", err)
	}
	r, err = do(t, dir, Request{Op: OpStatus})
	if err != nil || r.Status.Merging != git(t, dir, "rev-parse", "idea") {
		t.Fatalf("status mid-merge: %+v %v", r.Status, err)
	}
	r, err = do(t, dir, Request{Op: OpConflict, Paths: []string{"a.txt"}})
	if err != nil || !r.Conflict.HasBase || r.Conflict.Ours != "one\ntwo\nmain\n" || r.Conflict.Theirs != "one\ntwo\nidea\n" {
		t.Fatalf("conflict: %+v %v", r, err)
	}
	r, err = do(t, dir, Request{Op: OpConflict, Paths: []string{"old.txt"}})
	if err != nil || r.Conflict.HasOurs || !r.Conflict.HasTheirs {
		t.Fatalf("delete/modify conflict: %+v %v", r, err)
	}
	if _, err := do(t, dir, Request{Op: OpConflict, Paths: []string{"m.txt"}}); !isKind(err, ErrBadRequest) {
		t.Fatalf("conflict of a clean file: %v", err)
	}
	if _, err := do(t, dir, Request{Op: OpFinish}); !isKind(err, ErrConflict) {
		t.Fatalf("finish with conflicts: %v", err)
	}

	// Edited with markers left is refused; then resolved three ways.
	if _, err := do(t, dir, Request{Op: OpResolve, Paths: []string{"a.txt"}, Take: TakeEdited}); !isKind(err, ErrConflict) {
		t.Fatalf("resolve with markers: %v", err)
	}
	if _, err := do(t, dir, Request{Op: OpResolve, Paths: []string{"old.txt", "a.txt"}, Take: TakeEdited}); !isKind(err, ErrConflict) {
		t.Fatalf("resolve two, one with markers: %v", err)
	}
	if out := git(t, dir, "ls-files", "-u", "--", "old.txt"); out == "" {
		t.Fatal("a refused resolve settled a file")
	}
	write(t, dir, "a.txt", "one\ntwo\nmain and idea\n")
	if _, err := do(t, dir, Request{Op: OpResolve, Paths: []string{"a.txt"}, Take: TakeEdited}); err != nil {
		t.Fatal(err)
	}
	r, err = do(t, dir, Request{Op: OpResolve, Paths: []string{"old.txt"}, Take: TakeOurs})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.Status.Files {
		if f.Kind == KindConflict {
			t.Fatalf("still conflicted: %+v", f)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "old.txt")); err == nil {
		t.Fatal("taking our deletion kept the file")
	}
	r, err = do(t, dir, Request{Op: OpFinish, Identity: id})
	if err != nil || r.Commit.Branch != "main" {
		t.Fatalf("finish: %+v %v", r, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(got) != "one\ntwo\nmain and idea\n" {
		t.Fatalf("a.txt = %q", got)
	}

	// Abort goes back to before combining.
	git(t, dir, "reset", "-q", "--hard", before)
	if _, err := do(t, dir, Request{Op: OpMerge, Rev: "idea", Identity: id}); err != nil {
		t.Fatal(err)
	}
	r, err = do(t, dir, Request{Op: OpResolve, Paths: []string{"a.txt"}, Take: TakeTheirs})
	if err != nil {
		t.Fatal(err)
	}
	if r, err = do(t, dir, Request{Op: OpAbort}); err != nil || r.Commit.ID != before {
		t.Fatalf("abort: %+v %v", r, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(got) != "one\ntwo\nmain\n" {
		t.Fatalf("a.txt after abort = %q", got)
	}
	if _, err := do(t, dir, Request{Op: OpAbort}); !isKind(err, ErrNothingToSave) {
		t.Fatalf("abort with nothing: %v", err)
	}
	for _, r := range []Request{
		{Op: OpMerge},
		{Op: OpMerge, Rev: "-x"},
		{Op: OpFinish, Rev: "x"},
		{Op: OpAbort, Identity: id},
		{Op: OpConflict, Paths: []string{"a", "b"}},
		{Op: OpResolve, Paths: []string{"a"}},
		{Op: OpResolve, Paths: []string{"a"}, Take: "mine"},
		{Op: OpStatus, Take: TakeOurs},
	} {
		r.Version = Version
		if r.Check() == nil {
			t.Errorf("%+v accepted", r)
		}
	}
}

func TestParseMergeResults(t *testing.T) {
	id := strings.Repeat("a", 40)
	merge := &Request{Version: Version, Op: OpMerge, Rev: "x"}
	conflict := &Request{Version: Version, Op: OpConflict, Paths: []string{"a.txt"}}
	for _, c := range []struct {
		req  *Request
		body string
	}{
		{merge, `{"version":1,"combined":{"branch":"main","old":"` + id + `"}}`},
		{merge, `{"version":1,"combined":{"branch":"main","old":"` + id + `","new":"` + id + `","conflicts":["a"]}}`},
		{merge, `{"version":1,"combined":{"branch":"-x","old":"` + id + `","new":"` + id + `"}}`},
		{merge, `{"version":1,"combined":{"branch":"main","old":"` + id + `","conflicts":["../a"]}}`},
		{conflict, `{"version":1,"conflict":{"path":"b.txt","has_base":false,"has_ours":false,"has_theirs":false,"binary":false,"truncated":false}}`},
		{conflict, `{"version":1,"conflict":{"path":"a.txt","ours":"x","has_base":false,"has_ours":false,"has_theirs":false,"binary":false,"truncated":false}}`},
		{conflict, `{"version":1,"conflict":{"path":"a.txt","ours":"x","has_base":false,"has_ours":true,"has_theirs":false,"binary":true,"truncated":false}}`},
		{&Request{Version: Version, Op: OpStatus}, `{"version":1,"status":{"merging":"zz","ahead":0,"behind":0,"files":[]}}`},
	} {
		if _, err := ParseResult(c.req, []byte(c.body)); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s accepted: %v", c.body, err)
		}
	}
	if _, err := ParseResult(merge, []byte(`{"version":1,"combined":{"branch":"main","old":"`+id+`","conflicts":["a.txt"]}}`)); err != nil {
		t.Errorf("conflicted merge refused: %v", err)
	}
}

func TestDiscard(t *testing.T) {
	dir, _ := repo(t)
	write(t, dir, "a.txt", "changed\n")
	git(t, dir, "rm", "-q", "old.txt")
	write(t, dir, "new.txt", "new\n")
	write(t, dir, "staged.txt", "staged\n")
	git(t, dir, "add", "staged.txt")
	write(t, dir, ".gitignore", "*.log\n")
	write(t, dir, "debug.log", "keep me\n")
	write(t, dir, "keep.txt", "untouched\n")

	// An ignored file refuses the whole request; nothing changes.
	if _, err := do(t, dir, Request{Op: OpDiscard, Paths: []string{"a.txt", "debug.log"}}); !isKind(err, ErrIgnored) {
		t.Fatalf("ignored: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "changed\n" {
		t.Fatal("a refused discard changed a file")
	}
	r, err := do(t, dir, Request{Op: OpDiscard, Paths: []string{"a.txt", "old.txt", "new.txt", "staged.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "one\ntwo\n" {
		t.Fatalf("a.txt = %q", b)
	}
	for _, gone := range []string{"new.txt", "staged.txt"} {
		if _, err := os.Lstat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s still there", gone)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "old.txt")); err != nil {
		t.Fatal("old.txt not restored")
	}
	var left []string
	for _, f := range r.Status.Files {
		left = append(left, f.Path)
	}
	if strings.Join(left, ",") != ".gitignore,keep.txt" {
		t.Fatalf("left: %v", left)
	}
}

// Discarding never deletes or writes a file that a link leads to,
// whether Git knows the folder or not.
func TestDiscardNeverFollowsALink(t *testing.T) {
	for kind, link := range fsafetest.FolderLinks {
		t.Run(kind, func(t *testing.T) {
			dir, _ := repo(t)
			write(t, dir, "sub/a.txt", "saved\n")
			git(t, dir, "add", ".")
			git(t, dir, "commit", "-q", "-m", "a folder")
			if err := os.RemoveAll(filepath.Join(dir, "sub")); err != nil {
				t.Fatal(err)
			}
			outside := t.TempDir()
			write(t, outside, "a.txt", "outside\n")
			write(t, outside, "f.txt", "outside\n")
			link(t, outside, filepath.Join(dir, "sub"))
			link(t, outside, filepath.Join(dir, "link"))

			if _, err := do(t, dir, Request{Op: OpDiscard, Paths: []string{"link/f.txt"}}); !isKind(err, ErrBadRequest) {
				t.Errorf("a file behind a link: %v", err)
			}
			// Git on Linux puts the folder back in the link's place.
			_, err := do(t, dir, Request{Op: OpDiscard, Paths: []string{"sub/a.txt"}})
			if gitFollowsLinks && !isKind(err, ErrBadRequest) || !gitFollowsLinks && err != nil {
				t.Errorf("a known folder that is now a link: %v", err)
			}
			for _, f := range []string{"a.txt", "f.txt"} {
				if b, err := os.ReadFile(filepath.Join(outside, f)); err != nil || string(b) != "outside\n" {
					t.Errorf("%s behind the link: %q %v", f, b, err)
				}
			}
		})
	}
}

func TestRevertAndReset(t *testing.T) {
	dir, _ := repo(t)
	id := &Identity{Name: "Ada", Email: "ada@example.com"}
	second := git(t, dir, "rev-parse", "HEAD")
	first := git(t, dir, "rev-parse", "HEAD~1")

	// Revert makes a new commit; a second revert of it has nothing to do.
	r, err := do(t, dir, Request{Op: OpRevert, Rev: "HEAD", Identity: id})
	if err != nil || r.Combined.Old != second || r.Combined.New == "" || r.Combined.Branch != "main" {
		t.Fatalf("revert: %+v %v", r, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "one\n" {
		t.Fatalf("a.txt = %q", b)
	}
	if _, err := do(t, dir, Request{Op: OpRevert, Rev: second, Identity: id}); !isKind(err, ErrNothingToSave) {
		t.Fatalf("revert again: %v", err)
	}

	// A conflicting revert stops; finish refuses until settled; abort.
	write(t, dir, "a.txt", "one\nthree\n")
	git(t, dir, "commit", "-q", "-am", "third")
	third := git(t, dir, "rev-parse", "HEAD")
	r, err = do(t, dir, Request{Op: OpRevert, Rev: first, Identity: id})
	if err != nil || len(r.Combined.Conflicts) != 1 {
		t.Fatalf("conflicting revert: %+v %v", r, err)
	}
	if s, _ := do(t, dir, Request{Op: OpStatus}); s.Status.Reverting != first {
		t.Fatalf("reverting = %q", s.Status.Reverting)
	}
	for _, req := range []Request{{Op: OpMerge, Rev: second}, {Op: OpRevert, Rev: second}, {Op: OpReset, Rev: first, Mode: ResetHard}} {
		if _, err := do(t, dir, req); !isKind(err, ErrConflict) {
			t.Fatalf("%s mid-revert: %v", req.Op, err)
		}
	}
	if _, err := do(t, dir, Request{Op: OpDiscard, Paths: []string{"a.txt"}}); !isKind(err, ErrConflict) {
		t.Fatalf("discard a conflict: %v", err)
	}
	if _, err := do(t, dir, Request{Op: OpFinish, Identity: id}); !isKind(err, ErrConflict) {
		t.Fatalf("finish with conflicts: %v", err)
	}
	if r, err := do(t, dir, Request{Op: OpAbort}); err != nil || r.Commit.ID != third {
		t.Fatalf("abort: %+v %v", r, err)
	}
	r, _ = do(t, dir, Request{Op: OpRevert, Rev: first, Identity: id})
	if _, err := do(t, dir, Request{Op: OpResolve, Paths: r.Combined.Conflicts, Take: TakeOurs}); err != nil {
		t.Fatal(err)
	}
	if r, err := do(t, dir, Request{Op: OpFinish, Identity: id}); err != nil || r.Commit.Branch != "main" {
		t.Fatalf("finish revert: %+v %v", r, err)
	}
	if msg := git(t, dir, "log", "-1", "--format=%s"); !strings.HasPrefix(msg, "Revert") {
		t.Fatalf("message %q", msg)
	}

	// A merge commit needs a parent.
	git(t, dir, "checkout", "-q", "-b", "side", first)
	write(t, dir, "side.txt", "side\n")
	git(t, dir, "add", "side.txt")
	git(t, dir, "commit", "-q", "-m", "side")
	git(t, dir, "checkout", "-q", "main")
	git(t, dir, "merge", "-q", "--no-edit", "side")
	if _, err := do(t, dir, Request{Op: OpRevert, Rev: "HEAD", Identity: id}); !isKind(err, ErrIsMerge) || err.(*Error).Detail != "2" {
		t.Fatalf("merge without parent: %v", err)
	}
	if _, err := do(t, dir, Request{Op: OpRevert, Rev: "HEAD", Parent: 3, Identity: id}); !isKind(err, ErrBadRequest) {
		t.Fatalf("no such parent: %v", err)
	}
	if _, err := do(t, dir, Request{Op: OpRevert, Rev: "HEAD", Parent: 1, Identity: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "side.txt")); !os.IsNotExist(err) {
		t.Fatal("reverting the merge kept side.txt")
	}

	// Reset keeps the old commit and moves the branch.
	before := git(t, dir, "rev-parse", "HEAD")
	write(t, dir, "a.txt", "unsaved\n")
	r, err = do(t, dir, Request{Op: OpReset, Rev: second, Mode: ResetMixed})
	if err != nil || r.Moved.Old != before || r.Moved.New != second || r.Moved.Branch != "main" {
		t.Fatalf("reset: %+v %v", r, err)
	}
	if git(t, dir, "rev-parse", ResetRef("main", before)) != before {
		t.Fatal("old commit not kept")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "unsaved\n" {
		t.Fatal("mixed reset changed a file")
	}
	if _, err := do(t, dir, Request{Op: OpReset, Rev: first, Mode: ResetHard}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "one\n" {
		t.Fatalf("hard reset: a.txt = %q", b)
	}
	git(t, dir, "checkout", "-q", "--detach")
	if _, err := do(t, dir, Request{Op: OpReset, Rev: first, Mode: ResetSoft}); !isKind(err, ErrBadRequest) {
		t.Fatalf("detached: %v", err)
	}
}

func TestUndoRequests(t *testing.T) {
	for _, req := range []Request{
		{Op: OpDiscard},
		{Op: OpDiscard, Paths: []string{"../x"}},
		{Op: OpDiscard, Paths: []string{"a"}, Rev: "HEAD"},
		{Op: OpRevert},
		{Op: OpRevert, Rev: "--all"},
		{Op: OpRevert, Rev: "HEAD", Parent: -1},
		{Op: OpRevert, Rev: "HEAD", Mode: ResetHard},
		{Op: OpReset, Rev: "HEAD"},
		{Op: OpReset, Rev: "HEAD", Mode: "keep"},
		{Op: OpReset, Rev: "HEAD", Mode: ResetHard, Parent: 1},
		{Op: OpReset, Rev: "HEAD", Mode: ResetHard, Paths: []string{"a"}},
		{Op: OpDiff, Since: "HEAD~1"},
		{Op: OpDiff, Since: "HEAD~1", Rev: "HEAD", Staged: true},
		{Op: OpStatus, Since: "HEAD"},
	} {
		req.Version = Version
		if err := req.Check(); err == nil {
			t.Errorf("accepted %+v", req)
		}
	}
	ok := Request{Version: Version, Op: OpDiff, Since: "HEAD~1", Rev: "HEAD"}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	dir, _ := repo(t)
	r, err := do(t, dir, ok)
	if err != nil || len(r.Diff.Files) != 1 || r.Diff.Files[0].Path != "a.txt" || r.Diff.Files[0].Added != 1 {
		t.Fatalf("diff between commits: %+v %v", r, err)
	}
}

func TestReplacingPush(t *testing.T) {
	dir, remote := repo(t)
	git(t, dir, "push", "-q", "origin", "main")

	// Someone uploads; we drop our last checkpoint and make another.
	other := clone(t, remote)
	write(t, other, "b.txt", "theirs\n")
	git(t, other, "add", "b.txt")
	git(t, other, "commit", "-q", "-m", "theirs")
	git(t, other, "push", "-q", "origin", "main")
	theirs := git(t, other, "rev-parse", "HEAD")
	git(t, dir, "fetch", "-q", "origin")
	write(t, dir, "c.txt", "ours\n")
	git(t, dir, "add", "c.txt")
	git(t, dir, "commit", "-q", "-m", "ours")
	ours := git(t, dir, "rev-parse", "HEAD")

	// Without a lease it is refused, never forced.
	if _, err := doAt(t, dir, remote, Request{Op: OpPush, Branch: "main"}); !isKind(err, ErrRejected) {
		t.Fatalf("push without a lease: %v", err)
	}
	// A lease that is not what Gitbox last saw of GitHub is refused
	// before anything is sent.
	if _, err := doAt(t, dir, remote, Request{Op: OpPush, Branch: "main", Lease: ours}); !isKind(err, ErrRejected) {
		t.Fatalf("push with a lease other than origin/main: %v", err)
	}

	// GitHub moved again after the plan: git's own lease check refuses.
	write(t, other, "b.txt", "theirs, again\n")
	git(t, other, "commit", "-q", "-am", "theirs again")
	git(t, other, "push", "-q", "origin", "main")
	again := git(t, other, "rev-parse", "HEAD")
	if _, err := doAt(t, dir, remote, Request{Op: OpPush, Branch: "main", Lease: theirs}); !isKind(err, ErrRejected) {
		t.Fatalf("push with a stale lease: %v", err)
	}
	if got := git(t, remote, "rev-parse", "main"); got != again {
		t.Fatal("a stale lease replaced newer work")
	}

	// Up to date: the branch is replaced, and what left GitHub is kept.
	git(t, dir, "fetch", "-q", "origin")
	r, err := doAt(t, dir, remote, Request{Op: OpPush, Branch: "main", Lease: again})
	if err != nil || *r.Moved != (Moved{Branch: "main", Old: again, New: ours}) {
		t.Fatalf("replacing push: %+v %v", r, err)
	}
	if got := git(t, remote, "rev-parse", "main"); got != ours {
		t.Fatalf("remote main %s, want %s", got, ours)
	}
	if got := git(t, dir, "rev-parse", ReplacedRef("main", again)); got != again {
		t.Fatalf("replaced work not kept: %s", got)
	}
	if got := git(t, dir, "rev-parse", "origin/main"); got != ours {
		t.Fatalf("origin/main %s after the upload", got)
	}

	// GitHub's branch protection refuses, and says so.
	hook := filepath.Join(remote, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'error: GH006: Protected branch update failed for refs/heads/main.' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "more")
	if _, err := doAt(t, dir, remote, Request{Op: OpPush, Branch: "main"}); !isKind(err, ErrProtected) {
		t.Fatalf("push to a protected branch: %v", err)
	}
	if got := git(t, remote, "rev-parse", "main"); got != ours {
		t.Fatal("a protected branch moved")
	}
}

func TestBranchesDefault(t *testing.T) {
	_, remote := repo(t)
	other := clone(t, remote)
	r, err := do(t, other, Request{Op: OpBranches})
	if err != nil || r.Branches.Default != "main" {
		t.Fatalf("default branch: %+v %v", r, err)
	}
	dir, _ := repo(t) // no origin/HEAD
	if r, err = do(t, dir, Request{Op: OpBranches}); err != nil || r.Branches.Default != "" {
		t.Fatalf("no default branch: %+v %v", r, err)
	}
}

func TestLeaseRequests(t *testing.T) {
	id := strings.Repeat("a", 40)
	for _, req := range []Request{
		{Op: OpPull, Branch: "main", Lease: id},
		{Op: OpPush, Branch: "main", Lease: "main"},
		{Op: OpPush, Branch: "main", Lease: "abc"},
	} {
		req.Version = Version
		if err := req.Check(); err == nil {
			t.Errorf("accepted %+v", req)
		}
	}
	ok := Request{Version: Version, Op: OpPush, Branch: "main", Lease: id}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	other := strings.Repeat("b", 40)
	if _, err := ParseResult(&ok, []byte(`{"version":`+strconv.Itoa(Version)+`,"moved":{"branch":"main","old":"`+other+`","new":"`+other+`"}}`)); err == nil {
		t.Error("accepted a replacing upload from another commit")
	}
	if _, err := ParseResult(&ok, []byte(`{"version":`+strconv.Itoa(Version)+`,"moved":{"branch":"main","old":"`+id+`","new":"`+other+`"}}`)); err != nil {
		t.Error(err)
	}
	b := Request{Version: Version, Op: OpBranches}
	if _, err := ParseResult(&b, []byte(`{"version":`+strconv.Itoa(Version)+`,"branches":{"branches":[],"default":"-x"}}`)); err == nil {
		t.Error("accepted a bad default branch")
	}
}

func TestAmend(t *testing.T) {
	dir, _ := repo(t)
	old := git(t, dir, "rev-parse", "HEAD")
	parent := git(t, dir, "rev-parse", "HEAD~1")

	// A new message only: staged changes elsewhere stay out.
	write(t, dir, "staged.txt", "s\n")
	git(t, dir, "add", "staged.txt")
	r, err := do(t, dir, Request{Op: OpAmend, Message: "Second, described better", Identity: &Identity{Name: "Ada", Email: "ada@example.com"}})
	if err != nil || r.Moved.Branch != "main" || r.Moved.Old != old || r.Moved.New == old {
		t.Fatalf("amend message: %+v %v", r, err)
	}
	if got := git(t, dir, "log", "-1", "--format=%s"); got != "Second, described better" {
		t.Fatalf("message %q", got)
	}
	if got := git(t, dir, "rev-parse", "HEAD~1"); got != parent {
		t.Fatal("the parent changed")
	}
	if got := git(t, dir, "show", "--name-only", "--format=", "HEAD"); got != "a.txt" {
		t.Fatalf("files in the amended commit: %q", got)
	}
	if got := git(t, dir, "rev-parse", RewrittenRef("main", old)); got != old {
		t.Fatal("the old commit was not kept")
	}

	// Add a file, keeping the message.
	write(t, dir, "forgot.txt", "f\n")
	prev := r.Moved.New
	if r, err = do(t, dir, Request{Op: OpAmend, Paths: []string{"forgot.txt"}, Identity: &Identity{Name: "Ada", Email: "ada@example.com"}}); err != nil || r.Moved.Old != prev {
		t.Fatalf("amend a file: %+v %v", r, err)
	}
	if got := git(t, dir, "log", "-1", "--format=%s"); got != "Second, described better" {
		t.Fatalf("message changed: %q", got)
	}
	if got := git(t, dir, "show", "--name-only", "--format=", "HEAD"); got != "a.txt\nforgot.txt" {
		t.Fatalf("files: %q", got)
	}
	if got := git(t, dir, "diff", "--cached", "--name-only"); got != "staged.txt" {
		t.Fatalf("staged changes: %q", got)
	}

	// Refused in a conflict and when detached.
	git(t, dir, "checkout", "-q", "--detach")
	if _, err := do(t, dir, Request{Op: OpAmend, Message: "x", Identity: &Identity{Name: "Ada", Email: "ada@example.com"}}); !isKind(err, ErrBadRequest) {
		t.Fatalf("amend detached: %v", err)
	}
	for _, req := range []Request{
		{Op: OpAmend},
		{Op: OpAmend, Message: " "},
		{Op: OpAmend, Message: "x", Rev: "HEAD"},
		{Op: OpAmend, Paths: []string{"../x"}},
	} {
		req.Version = Version
		if req.Check() == nil {
			t.Errorf("accepted %+v", req)
		}
	}
}

// An answer that sets a result of the wrong kind for the request is
// refused, never a crash on the host.
func TestParseResultWrongKind(t *testing.T) {
	id := strings.Repeat("a", 40)
	bodies := []string{
		`"status":{"files":[]}`,
		`"log":{"commits":[]}`,
		`"branches":{"branches":[]}`,
		`"diff":{"files":[],"patch":""}`,
		`"commit":{"id":"` + id + `"}`,
		`"moved":{"branch":"main","old":"` + id + `","new":"` + id + `"}`,
		`"combined":{"branch":"main","old":"` + id + `","new":"` + id + `"}`,
		`"conflict":{"path":"a","has_base":false,"has_ours":false,"has_theirs":false,"binary":false,"truncated":false}`,
	}
	for _, op := range []string{OpStatus, OpLog, OpBranches, OpDiff, OpCommit, OpFetch, OpPush, OpPull, OpSwitch,
		OpDeleteBranch, OpMerge, OpConflict, OpResolve, OpFinish, OpAbort, OpDiscard, OpRevert, OpReset, OpAmend, OpCopy, OpRebase} {
		req := &Request{Version: Version, Op: op, Limit: 1, Branch: "main", Paths: []string{"a"}}
		for _, b := range bodies {
			func() {
				defer func() {
					if p := recover(); p != nil {
						t.Errorf("%s with %s: panic %v", op, b, p)
					}
				}()
				_, _ = ParseResult(req, []byte(`{"version":`+strconv.Itoa(Version)+`,`+b+`}`))
			}()
		}
	}
}

func TestCopy(t *testing.T) {
	dir, _ := repo(t)
	id := &Identity{Name: "Ada", Email: "ada@example.com"}
	git(t, dir, "checkout", "-q", "-b", "idea")
	write(t, dir, "idea.txt", "idea\n")
	git(t, dir, "add", "idea.txt")
	git(t, dir, "commit", "-q", "--author=Grace <grace@example.com>", "-m", "An idea")
	idea := git(t, dir, "rev-parse", "HEAD")
	write(t, dir, "a.txt", "idea's a\n")
	git(t, dir, "commit", "-q", "-am", "Change a on idea")
	clash := git(t, dir, "rev-parse", "HEAD")
	git(t, dir, "checkout", "-q", "main")

	r, err := do(t, dir, Request{Op: OpCopy, Rev: idea, Identity: id})
	if err != nil || r.Combined.New == "" || r.Combined.Branch != "main" {
		t.Fatalf("copy: %+v %v", r, err)
	}
	if got := git(t, dir, "log", "-1", "--format=%s|%an"); got != "An idea|Grace" {
		t.Fatalf("copied commit: %q", got)
	}
	// Again: its changes are already here, and nothing is left half done.
	if _, err := do(t, dir, Request{Op: OpCopy, Rev: idea, Identity: id}); !isKind(err, ErrNothingToSave) {
		t.Fatalf("copy twice: %v", err)
	}
	if st, err := do(t, dir, Request{Op: OpStatus}); err != nil || st.Status.Copying != "" {
		t.Fatalf("left in progress: %+v %v", st, err)
	}

	// A conflict stops it; settle and finish.
	write(t, dir, "a.txt", "main's a\n")
	git(t, dir, "commit", "-q", "-am", "Change a on main")
	r, err = do(t, dir, Request{Op: OpCopy, Rev: clash, Identity: id})
	if err != nil || r.Combined.New != "" || len(r.Combined.Conflicts) != 1 {
		t.Fatalf("copy with a conflict: %+v %v", r, err)
	}
	st, err := do(t, dir, Request{Op: OpStatus})
	if err != nil || st.Status.Copying != clash {
		t.Fatalf("status mid-copy: %+v %v", st, err)
	}
	if _, err := do(t, dir, Request{Op: OpMerge, Rev: "idea", Identity: id}); !isKind(err, ErrConflict) {
		t.Fatalf("merge mid-copy: %v", err)
	}
	if _, err := do(t, dir, Request{Op: OpAbort}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "main's a\n" {
		t.Fatalf("abort left %q", b)
	}
	// Settled with this branch's version, nothing changes: it ends,
	// recording nothing.
	if _, err := do(t, dir, Request{Op: OpCopy, Rev: clash, Identity: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := do(t, dir, Request{Op: OpResolve, Paths: []string{"a.txt"}, Take: TakeOurs}); err != nil {
		t.Fatal(err)
	}
	before := git(t, dir, "rev-parse", "HEAD")
	if _, err := do(t, dir, Request{Op: OpFinish, Identity: id}); !isKind(err, ErrNothingToSave) {
		t.Fatalf("finish an empty copy: %v", err)
	}
	if st, err := do(t, dir, Request{Op: OpStatus}); err != nil || st.Status.Copying != "" || st.Status.Head != before {
		t.Fatalf("after an empty copy: %+v %v", st, err)
	}
	if _, err := do(t, dir, Request{Op: OpCopy, Rev: clash, Identity: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := do(t, dir, Request{Op: OpResolve, Paths: []string{"a.txt"}, Take: TakeTheirs}); err != nil {
		t.Fatal(err)
	}
	if r, err = do(t, dir, Request{Op: OpFinish, Identity: id}); err != nil || r.Commit.Branch != "main" {
		t.Fatalf("finish copy: %+v %v", r, err)
	}
	if got := git(t, dir, "log", "-1", "--format=%s"); got != "Change a on idea" {
		t.Fatalf("finished copy: %q", got)
	}

	// A merge needs the side to copy.
	git(t, dir, "checkout", "-q", "-b", "m", "HEAD~2")
	git(t, dir, "merge", "-q", "--no-ff", "-m", "Merge", idea)
	merge := git(t, dir, "rev-parse", "HEAD")
	git(t, dir, "checkout", "-q", "main")
	if _, err := do(t, dir, Request{Op: OpCopy, Rev: merge, Identity: id}); !isKind(err, ErrIsMerge) {
		t.Fatalf("copy a merge: %v", err)
	}
}

func TestRebase(t *testing.T) {
	dir, _ := repo(t)
	id := &Identity{Name: "Ada", Email: "ada@example.com"}
	base := git(t, dir, "rev-parse", "HEAD")
	commit := func(name, body, msg string) string {
		write(t, dir, name, body)
		git(t, dir, "add", name)
		git(t, dir, "commit", "-q", "--author=Grace <grace@example.com>", "-m", msg)
		return git(t, dir, "rev-parse", "HEAD")
	}
	c1 := commit("b.txt", "1\n", "Add b")
	c2 := commit("c.txt", "c\n", "Add c")
	c3 := commit("d.txt", "d\n", "Add d")
	subjects := func() string { return strings.ReplaceAll(git(t, dir, "log", "--format=%s", base+"..HEAD"), "\n", ",") }

	// Same order: nothing changes. A missing or foreign commit is refused.
	same := []Step{{StepPick, c1}, {StepPick, c2}, {StepPick, c3}}
	if _, err := do(t, dir, Request{Op: OpRebase, Rev: base, Steps: same, Identity: id}); !isKind(err, ErrNothingToSave) {
		t.Fatalf("same order: %v", err)
	}
	if _, err := do(t, dir, Request{Op: OpRebase, Rev: base, Steps: same[:2], Identity: id}); !isKind(err, ErrBadRequest) {
		t.Fatalf("a commit left out: %v", err)
	}
	if _, err := do(t, dir, Request{Op: OpRebase, Rev: c1, Steps: same, Identity: id}); !isKind(err, ErrBadRequest) {
		t.Fatalf("a commit before the base: %v", err)
	}
	if _, err := do(t, dir, Request{Op: OpRebase, Rev: c3, Steps: same[:1], Identity: id}); !isKind(err, ErrBadRequest) {
		t.Fatalf("the base is HEAD: %v", err)
	}

	// Reorder, drop one, fold one in.
	r, err := do(t, dir, Request{Op: OpRebase, Rev: base, Steps: []Step{{StepPick, c3}, {StepFixup, c1}, {StepDrop, c2}}, Identity: id})
	if err != nil || r.Combined.Old != c3 || r.Combined.New == "" || r.Combined.Branch != "main" {
		t.Fatalf("rebase: %+v %v", r, err)
	}
	if got := subjects(); got != "Add d" {
		t.Fatalf("after rebase: %q", got)
	}
	if got := git(t, dir, "log", "-1", "--format=%an"); got != "Grace" {
		t.Fatalf("author: %q", got)
	}
	if git(t, dir, "rev-parse", RewrittenRef("main", c3)) != c3 {
		t.Fatal("the old commit was not kept")
	}
	if _, err := os.Stat(filepath.Join(dir, "c.txt")); !os.IsNotExist(err) {
		t.Fatalf("dropped commit's file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "gitbox-rebase-todo")); !os.IsNotExist(err) {
		t.Fatal("the todo file was left behind")
	}

	// Squash keeps both messages, without Git's comments.
	git(t, dir, "reset", "-q", "--hard", c3)
	if _, err := do(t, dir, Request{Op: OpRebase, Rev: base, Steps: []Step{{StepPick, c1}, {StepSquash, c2}, {StepPick, c3}}, Identity: id}); err != nil {
		t.Fatal(err)
	}
	if msg := git(t, dir, "log", "-1", "--format=%B", "HEAD~1"); !strings.Contains(msg, "Add b") || !strings.Contains(msg, "Add c") || strings.Contains(msg, "#") {
		t.Fatalf("squashed message: %q", msg)
	}

	// A conflict stops it; the state says what is being placed.
	git(t, dir, "reset", "-q", "--hard", c3)
	c4 := commit("b.txt", "4\n", "Change b")
	r, err = do(t, dir, Request{Op: OpRebase, Rev: base, Steps: []Step{{StepPick, c4}, {StepPick, c1}, {StepPick, c2}, {StepPick, c3}}, Identity: id})
	if err != nil || r.Combined.New != "" || len(r.Combined.Conflicts) != 1 {
		t.Fatalf("rebase with a conflict: %+v %v", r, err)
	}
	st, err := do(t, dir, Request{Op: OpStatus})
	if err != nil || st.Status.Rearranging != "main" || st.Status.Placing != c4 || st.Status.Branch != "" {
		t.Fatalf("status mid-rebase: %+v %v", st.Status, err)
	}
	if _, err := do(t, dir, Request{Op: OpMerge, Rev: base, Identity: id}); !isKind(err, ErrConflict) {
		t.Fatalf("merge mid-rebase: %v", err)
	}
	if _, err := do(t, dir, Request{Op: OpAbort}); err != nil {
		t.Fatal(err)
	}
	if git(t, dir, "rev-parse", "HEAD") != c4 || git(t, dir, "symbolic-ref", "--short", "HEAD") != "main" {
		t.Fatal("abort did not go back")
	}

	// Settle each conflict and finish; the next one conflicts too.
	if _, err := do(t, dir, Request{Op: OpRebase, Rev: base, Steps: []Step{{StepPick, c4}, {StepPick, c1}, {StepPick, c2}, {StepPick, c3}}, Identity: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := do(t, dir, Request{Op: OpResolve, Paths: []string{"b.txt"}, Take: TakeTheirs}); err != nil {
		t.Fatal(err)
	}
	if _, err := do(t, dir, Request{Op: OpFinish, Identity: id}); !isKind(err, ErrConflict) {
		t.Fatalf("finish into the next conflict: %v", err)
	}
	if st, _ := do(t, dir, Request{Op: OpStatus}); st.Status.Placing != c1 {
		t.Fatalf("placing: %+v", st.Status)
	}
	if _, err := do(t, dir, Request{Op: OpResolve, Paths: []string{"b.txt"}, Take: TakeOurs}); err != nil {
		t.Fatal(err)
	}
	s, err := do(t, dir, Request{Op: OpFinish, Identity: id})
	if err != nil || s.Commit.Branch != "main" {
		t.Fatalf("finish: %+v %v", s, err)
	}
	if got := subjects(); got != "Add d,Add c,Change b" {
		t.Fatalf("after settling: %q", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "b.txt")); string(b) != "4\n" {
		t.Fatalf("b.txt: %q", b)
	}

	// A merge among the commits is refused.
	git(t, dir, "checkout", "-q", "-b", "side", base)
	commit("e.txt", "e\n", "Add e")
	git(t, dir, "checkout", "-q", "main")
	git(t, dir, "merge", "-q", "--no-ff", "-m", "Merge side", "side")
	if _, err := do(t, dir, Request{Op: OpRebase, Rev: base, Steps: []Step{{StepPick, c1}}, Identity: id}); !isKind(err, ErrIsMerge) {
		t.Fatalf("merge in range: %v", err)
	}
}

func TestRebaseSteps(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, steps := range [][]Step{
		nil,
		{{StepSquash, a}},
		{{StepDrop, a}, {StepFixup, b}},
		{{StepPick, a}, {StepPick, a}},
		{{"edit", a}},
		{{StepPick, "abc"}},
	} {
		r := Request{Version: Version, Op: OpRebase, Rev: "main", Steps: steps}
		if r.Check() == nil {
			t.Errorf("accepted %v", steps)
		}
	}
	if r := (Request{Version: Version, Op: OpRevert, Rev: "main", Steps: []Step{{StepPick, a}}}); r.Check() == nil {
		t.Error("steps accepted for revert")
	}
	if r := (Request{Version: Version, Op: OpRebase, Rev: "main", Steps: []Step{{StepDrop, a}, {StepPick, b}, {StepSquash, a}}}); r.Check() == nil {
		t.Error("a repeated commit accepted")
	}
}

func TestKeptCommits(t *testing.T) {
	dir, _ := repo(t)
	if r, err := do(t, dir, Request{Op: OpKept}); err != nil || len(r.Kept.Commits) != 0 || r.Kept.More {
		t.Fatalf("none kept: %+v %v", r, err)
	}
	head := git(t, dir, "rev-parse", "HEAD")
	first := git(t, dir, "rev-parse", "HEAD~1")
	// A reset keeps the commit it leaves; deleting a branch keeps its tip.
	if _, err := do(t, dir, Request{Op: OpReset, Rev: first, Mode: ResetMixed}); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "checkout", "-q", "-b", "idea")
	write(t, dir, "idea.txt", "x\n")
	git(t, dir, "add", "idea.txt")
	git(t, dir, "-c", "core.quotepath=off", "commit", "-q", "-m", "idea")
	idea := git(t, dir, "rev-parse", "HEAD")
	git(t, dir, "checkout", "-q", "main")
	if _, err := do(t, dir, Request{Op: OpDeleteBranch, Branch: "idea", Force: true}); err != nil {
		t.Fatal(err)
	}
	// Refs Gitbox would not make, or not at a commit, are left out.
	git(t, dir, "update-ref", "refs/gitbox/reset/main/notanid", first)
	git(t, dir, "update-ref", "refs/gitbox/other/main/"+first, first)
	r, err := do(t, dir, Request{Op: OpKept})
	if err != nil || len(r.Kept.Commits) != 2 {
		t.Fatalf("kept: %+v %v", r, err)
	}
	byRef := map[string]KeptCommit{}
	for _, c := range r.Kept.Commits {
		byRef[c.Ref] = c
	}
	reset, deleted := byRef[ResetRef("main", head)], byRef[KeptRef("idea", idea)]
	// "second" was never uploaded, so only the kept ref holds it.
	if reset.ID != head || !strings.HasPrefix(reset.Subject, "second") || reset.Time != 1700000000 || reset.Only != 1 {
		t.Errorf("reset: %+v", reset)
	}
	if deleted.ID != idea || deleted.Subject != "idea" || deleted.Only != 1 {
		t.Errorf("deleted: %+v", deleted)
	}
	for _, c := range r.Kept.Commits {
		if k, _, _, ok := ParseKeptRef(c.Ref); !ok || (k != KeptReset && k != KeptDeleted) {
			t.Errorf("listed %s", c.Ref)
		}
	}

	// Forgetting needs each ref still at its commit, and checks all first.
	git(t, dir, "update-ref", ResetRef("main", head), first)
	stale := []KeptCommit{{Ref: KeptRef("idea", idea), ID: idea}, {Ref: ResetRef("main", head), ID: head}}
	if _, err := do(t, dir, Request{Op: OpForgetKept, Forget: stale}); !isKind(err, ErrBadRevision) {
		t.Fatalf("stale: %v", err)
	}
	git(t, dir, "update-ref", ResetRef("main", head), head)
	if git(t, dir, "for-each-ref", "--count=1", "refs/gitbox/deleted/") == "" {
		t.Fatal("a refused forget deleted something")
	}
	forget := []KeptCommit{{Ref: KeptRef("idea", idea), ID: idea}}
	r, err = do(t, dir, Request{Op: OpForgetKept, Forget: forget})
	if err != nil || len(r.Kept.Commits) != 1 || r.Kept.Commits[0].Ref != forget[0].Ref {
		t.Fatalf("forget: %+v %v", r, err)
	}
	if git(t, dir, "for-each-ref", "refs/gitbox/deleted/") != "" || git(t, dir, "for-each-ref", "--format=%(refname)", "refs/gitbox/reset/main/"+head) == "" {
		t.Fatal("forgot the wrong refs")
	}
	if _, err := do(t, dir, Request{Op: OpForgetKept, Forget: forget}); !isKind(err, ErrBadRevision) {
		t.Fatalf("forgotten twice: %v", err)
	}
	// Branches and other refs are untouched.
	if git(t, dir, "rev-parse", "refs/gitbox/other/main/"+first) != first || git(t, dir, "rev-parse", "main") != first {
		t.Fatal("other refs changed")
	}
}

func TestKeptRequests(t *testing.T) {
	id := strings.Repeat("a", 40)
	good := KeptCommit{Ref: ResetRef("main", id), ID: id}
	for _, req := range []Request{
		{Op: OpKept, Rev: "HEAD"},
		{Op: OpForgetKept},
		{Op: OpForgetKept, Forget: []KeptCommit{good, good}},
		{Op: OpForgetKept, Forget: []KeptCommit{{Ref: "refs/heads/main", ID: id}}},
		{Op: OpForgetKept, Forget: []KeptCommit{{Ref: "refs/gitbox/other/main/" + id, ID: id}}},
		{Op: OpForgetKept, Forget: []KeptCommit{{Ref: ResetRef("main", id), ID: strings.Repeat("b", 40)}}},
		{Op: OpForgetKept, Forget: []KeptCommit{{Ref: ResetRef("-x", id), ID: id}}},
		{Op: OpForgetKept, Forget: []KeptCommit{{Ref: good.Ref, ID: id, Subject: "x"}}},
		{Op: OpForgetKept, Forget: []KeptCommit{good}, Branch: "main"},
		{Op: OpStatus, Forget: []KeptCommit{good}},
	} {
		req.Version = Version
		if err := req.Check(); err == nil {
			t.Errorf("accepted %+v", req)
		}
	}
	ok := Request{Version: Version, Op: OpForgetKept, Forget: []KeptCommit{good, {Ref: RewrittenRef("feature/x", id), ID: id}}}
	if err := ok.Check(); err != nil || !Writes(OpForgetKept) || Writes(OpKept) {
		t.Fatal(err)
	}
	// The answer to forget-kept must be exactly what was asked.
	for _, answer := range []string{
		`{"version":1,"kept":{"commits":[]}}`,
		`{"version":1,"kept":{"commits":[{"ref":"` + good.Ref + `","id":"` + id + `"}]}}`,
		`{"version":1,"kept":{"commits":[{"ref":"` + good.Ref + `","id":"` + id + `"},{"ref":"` + KeptRef("x", id) + `","id":"` + id + `"}]}}`,
	} {
		if _, err := ParseResult(&ok, []byte(strings.Replace(answer, `"version":1`, `"version":`+strconv.Itoa(Version), 1))); err == nil {
			t.Errorf("accepted %s", answer)
		}
	}
	list := Request{Version: Version, Op: OpKept}
	for _, answer := range []string{
		`{"kept":{"commits":[{"ref":"refs/heads/main","id":"` + id + `"}]}}`,
		`{"kept":{"commits":[{"ref":"` + good.Ref + `","id":"x"}]}}`,
		`{"kept":{"commits":[{"ref":"` + good.Ref + `","id":"` + id + `","only":-1}]}}`,
		`{"kept":{"commits":[{"ref":"` + good.Ref + `","id":"` + id + `"},{"ref":"` + good.Ref + `","id":"` + id + `"}]}}`,
	} {
		b := strings.Replace(answer, `{"kept"`, `{"version":`+strconv.Itoa(Version)+`,"kept"`, 1)
		if _, err := ParseResult(&list, []byte(b)); err == nil {
			t.Errorf("accepted %s", b)
		}
	}
}

// RunNative (D-072): fetch and upload are refused, and get latest only
// fast-forwards to the remote-tracking branch already fetched; it never
// reaches the remote itself.
func TestRunNative(t *testing.T) {
	dir, remote := repo(t)
	native := func(req Request) (*Result, error) {
		t.Helper()
		req.Version = Version
		b, _ := json.Marshal(req)
		out, err := json.Marshal(RunNative(dir, strings.NewReader(string(b))))
		if err != nil {
			t.Fatal(err)
		}
		return ParseResult(&req, out)
	}
	for _, op := range []string{OpFetch, OpPush} {
		if _, err := native(Request{Op: op, Branch: map[string]string{OpPush: "main"}[op]}); !isKind(err, ErrBadRequest) {
			t.Fatalf("%s: %v", op, err)
		}
	}
	other := clone(t, remote)
	write(t, other, "b.txt", "theirs\n")
	git(t, other, "add", "b.txt")
	git(t, other, "commit", "-q", "-m", "theirs")
	git(t, other, "push", "-q", "origin", "main")
	theirs := git(t, other, "rev-parse", "HEAD")
	git(t, dir, "reset", "-q", "--hard", "HEAD~1")
	head := git(t, dir, "rev-parse", "HEAD")
	// Not fetched yet: nothing new, and the remote was not reached.
	r, err := native(Request{Op: OpPull, Branch: "main"})
	if err != nil || r.Moved.New != head {
		t.Fatalf("pull before fetch: %+v %v", r, err)
	}
	git(t, dir, "fetch", "-q", "origin")
	r, err = native(Request{Op: OpPull, Branch: "main"})
	if err != nil || r.Moved.Old != head || r.Moved.New != theirs {
		t.Fatalf("pull: %+v %v", r, err)
	}
}
