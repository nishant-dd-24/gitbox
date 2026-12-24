package gitop

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// managedRig is a project as Managed Mode keeps it, on two branches:
// side changes a.txt, adds new.txt and data/db.mdf, and drops gone.txt.
type managedRig struct {
	t             *testing.T
	gitDir, files string
}

func newManagedRig(t *testing.T) *managedRig {
	t.Helper()
	base := t.TempDir()
	r := &managedRig{t, filepath.Join(base, "git"), filepath.Join(base, "files")}
	os.MkdirAll(r.files, 0o755)
	r.git("init", "-q", "-b", "main")
	r.write("a.txt", "one\n")
	r.write("gone.txt", "old\n")
	r.write("sub/keep.txt", "keep\n")
	r.git("add", ".")
	r.git("commit", "-q", "-m", "main")
	r.git("checkout", "-q", "-b", "side")
	r.write("a.txt", "two\n")
	r.write("new.txt", "new\n")
	r.write("data/db.mdf", "their database")
	os.Remove(filepath.Join(r.files, "gone.txt"))
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "side")
	r.git("checkout", "-q", "main")
	os.WriteFile(filepath.Join(r.gitDir, "info", "exclude"), []byte("*.mdf\n"), 0o644)
	r.git("update-ref", "refs/remotes/origin/main", "side")
	return r
}

func (r *managedRig) git(args ...string) string {
	r.t.Helper()
	c := exec.Command("git", append(append(ManagedArgs(), "-c", "user.name=Ada", "-c", "user.email=ada@example.com"), args...)...)
	c.Dir = r.files
	c.Env = append(os.Environ(), ManagedEnv(r.gitDir, r.files)...)
	out, err := c.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *managedRig) write(name, body string) {
	r.t.Helper()
	p := filepath.Join(r.files, filepath.FromSlash(name))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *managedRig) do(req Request) *Error {
	r.t.Helper()
	req.Version = Version
	b, _ := json.Marshal(req)
	return RunManaged(r.gitDir, r.files, bytes.NewReader(b)).Error
}

// is fails unless the project's files are as body says; "" is no file.
func (r *managedRig) is(want map[string]string) {
	r.t.Helper()
	for name, body := range want {
		b, _ := os.ReadFile(filepath.Join(r.files, filepath.FromSlash(name)))
		if got := strings.ReplaceAll(string(b), "\r\n", "\n"); got != body {
			r.t.Errorf("%s has %q, want %q", name, got, body)
		}
	}
}

var onMain = map[string]string{"a.txt": "one\n", "gone.txt": "old\n", "new.txt": ""}

// Pull, switch and combining never write over a file that Git ignores,
// which Git by default does (WINDOWS.md §10, S10).
func TestManagedKeepsIgnoredFiles(t *testing.T) {
	for name, req := range map[string]Request{
		"pull": {Op: OpPull, Branch: "main"}, "switch": {Op: OpSwitch, Branch: "side"}, "merge": {Op: OpMerge, Rev: "side"},
		"cherry-pick": {Op: OpCopy, Rev: "side"}, "reset": {Op: OpReset, Rev: "side", Mode: ResetHard},
	} {
		t.Run(name, func(t *testing.T) {
			r := newManagedRig(t)
			r.write("data/db.mdf", "my own database")
			if err := r.do(req); err == nil || err.Kind != ErrInTheWay || !strings.Contains(err.Detail, "data/db.mdf") {
				t.Fatalf("%+v", err)
			}
			r.is(onMain)
			r.is(map[string]string{"data/db.mdf": "my own database"})
			if err := os.RemoveAll(filepath.Join(r.files, "data")); err != nil {
				t.Fatal(err)
			}
			if name == "merge" || name == "cherry-pick" {
				r.git("config", "user.name", "Ada")
				r.git("config", "user.email", "ada@example.com")
			}
			if err := r.do(req); err != nil {
				t.Fatalf("with nothing in the way: %+v", err)
			}
			r.is(map[string]string{"a.txt": "two\n", "gone.txt": "", "new.txt": "new\n", "data/db.mdf": "their database"})
		})
	}
}

func TestManagedInTheWay(t *testing.T) {
	pull := Request{Op: OpPull, Branch: "main"}
	for name, c := range map[string]struct{ mine, at string }{
		"a file where a folder goes": {"data", "data"},
		"a folder where a file goes": {"new.txt/mine.mdf", "new.txt/mine.mdf"},
		"a file of the same name":    {"new.txt", "new.txt"},
	} {
		r := newManagedRig(t)
		r.write(c.mine, "mine")
		if err := r.do(pull); err == nil || err.Kind != ErrInTheWay || !strings.Contains(err.Detail, c.at) {
			t.Errorf("%s: %+v", name, err)
		}
		r.is(map[string]string{c.mine: "mine", "a.txt": "one\n", "gone.txt": "old\n"})
	}

	// Its own changes still stop it as before.
	r := newManagedRig(t)
	r.write("a.txt", "typed and saved\n")
	if err := r.do(pull); err == nil || err.Kind != ErrLocalChanges {
		t.Errorf("a changed file: %+v", err)
	}
	r.is(map[string]string{"a.txt": "typed and saved\n", "gone.txt": "old\n", "new.txt": ""})

	// Git's own files may turn into folders and back.
	r = newManagedRig(t)
	r.git("checkout", "-q", "side")
	r.git("rm", "-q", "new.txt")
	r.write("new.txt/inside.txt", "x\n")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "a folder now")
	r.git("checkout", "-q", "-b", "back", "side~1")
	for _, to := range []string{"side", "back", "main"} {
		if err := r.do(Request{Op: OpSwitch, Branch: to}); err != nil {
			t.Errorf("to %s: %+v", to, err)
		}
	}
	r.is(onMain)
}

// What Git had done before it gave up half way is undone; what the user
// did in that moment is not.
func TestPutBack(t *testing.T) {
	r := newManagedRig(t)
	g, res := openManaged(r.gitDir, r.files)
	if res != nil {
		t.Fatal(res.Error)
	}
	all, err := g.writes("main", "side")
	if err != nil || len(all) != 4 {
		t.Fatalf("%+v %v", all, err)
	}
	r.write("a.txt", "two\n") // as side has it
	r.write("new.txt", "new\n")
	os.Remove(filepath.Join(r.files, "gone.txt"))
	r.write("data/db.mdf", "the user's, made just now")
	g.putBack(all)
	r.is(onMain)
	r.is(map[string]string{"data/db.mdf": "the user's, made just now"})
	r.write("a.txt", "typed just now\n")
	g.putBack(all)
	r.is(map[string]string{"a.txt": "typed just now\n"})
}
