package gitprep

import (
	"bytes"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+dir, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// serveRepo serves a bare repository octo/hello.git with one commit over
// smart HTTP via git http-backend and returns the remote URL.
func serveRepo(t *testing.T) string {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	src := filepath.Join(root, "src")
	os.MkdirAll(src, 0o755)
	git(t, src, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(src, "README"), []byte("hello\n"), 0o644)
	git(t, src, "add", "README")
	git(t, src, "commit", "-q", "-m", "first")
	projects := filepath.Join(root, "projects")
	os.MkdirAll(filepath.Join(projects, "octo"), 0o755)
	git(t, root, "clone", "-q", "--bare", src, filepath.Join(projects, "octo", "hello.git"))
	git(t, filepath.Join(projects, "octo", "hello.git"), "config", "http.receivepack", "true")
	gitPath, _ := exec.LookPath("git")
	srv := httptest.NewServer(&cgi.Handler{
		Path: gitPath, Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + projects, "GIT_HTTP_EXPORT_ALL=1"},
	})
	t.Cleanup(srv.Close)
	return srv.URL + "/octo/hello.git"
}

func TestDecide(t *testing.T) {
	d := t.TempDir()
	if p, _ := Decide(d); p != Clone {
		t.Fatal("empty dir:", p)
	}
	os.WriteFile(filepath.Join(d, "notes"), nil, 0o644)
	if p, _ := Decide(d); p != Leave {
		t.Fatal("files:", p)
	}
	os.Mkdir(filepath.Join(d, ".git"), 0o755)
	if p, _ := Decide(d); p != SetOrigin {
		t.Fatal(".git dir:", p)
	}
	f := t.TempDir()
	os.WriteFile(filepath.Join(f, ".git"), []byte("gitdir: /elsewhere"), 0o644)
	if p, _ := Decide(f); p != Leave {
		t.Fatal(".git file:", p)
	}
}

func TestPrepareClonesThenRepointsOrigin(t *testing.T) {
	remote := serveRepo(t)
	ws := t.TempDir()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("HOME", t.TempDir())
	var log bytes.Buffer
	if err := Prepare(ws, remote, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "README")); string(b) != "hello\n" {
		t.Fatalf("clone content %q\n%s", b, log.String())
	}
	if got := git(t, ws, "remote", "get-url", "origin"); got != remote {
		t.Fatalf("origin %q", got)
	}
	// Reopen: origin pointed elsewhere (as a previous session's port
	// would be) is reset to this session's broker.
	git(t, ws, "remote", "set-url", "origin", "https://example.com/other.git")
	if err := Prepare(ws, remote, &log); err != nil {
		t.Fatal(err)
	}
	if got := git(t, ws, "remote", "get-url", "origin"); got != remote {
		t.Fatalf("origin after reopen %q", got)
	}
	git(t, ws, "remote", "remove", "origin")
	if err := Prepare(ws, remote, &log); err != nil {
		t.Fatal(err)
	}
	if got := git(t, ws, "remote", "get-url", "origin"); got != remote {
		t.Fatalf("origin after re-adding %q", got)
	}
}

// F-11: when origin cannot be set, the message says why the workspace
// cannot be written, whatever git says.
func TestPrepareSaysWhyItCannotWrite(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes anywhere")
	}
	ws := t.TempDir()
	git(t, ws, "init", "-q")
	git(t, ws, "remote", "add", "origin", "https://example.com/other.git")
	gd := filepath.Join(ws, ".git")
	allow := fsafetest.DenyWrite(t, gd)
	err := Prepare(ws, "http://127.0.0.1:3129/octo/hello.git", &bytes.Buffer{})
	denied := "permission denied"
	if runtime.GOOS == "windows" {
		denied = "Access is denied"
	}
	if err == nil || !strings.Contains(err.Error(), "cannot write in the workspace's .git directory: "+denied) {
		t.Fatalf("%v", err)
	}
	allow()
	if err := writeProblem(gd); err != nil {
		t.Errorf("a writable directory: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(gd, "gitbox-check-*")); len(left) != 0 {
		t.Errorf("left %v", left)
	}
	// What a write on a full disk gives.
	if _, err := os.Stat("/dev/full"); err == nil {
		f, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
		if err == nil {
			_, err = f.Write([]byte("x"))
			f.Close()
		}
		if !strings.Contains(spaceProblem(err).Error(), "the disk is full") {
			t.Errorf("full disk: %v", spaceProblem(err))
		}
	}
}

func TestPrepareRefusals(t *testing.T) {
	for _, r := range []string{"https://github.com/o/r.git", "http://127.0.0.1:3129/o/r", "http://127.0.0.1:3129/o/r.git --upload-pack=x", "http://10.0.0.1:3129/o/r.git"} {
		if err := Prepare(t.TempDir(), r, &bytes.Buffer{}); err == nil {
			t.Errorf("remote %q accepted", r)
		}
	}
	if Main([]string{"x"}) != exitGitbox {
		t.Fatal("bad arguments accepted")
	}
	got := Args("/run/gitbox/gitbox", "http://127.0.0.1:3129/o/r.git", []string{"/bin/bash", "-l"})
	if strings.Join(got, " ") != "/run/gitbox/gitbox __gitprep http://127.0.0.1:3129/o/r.git -- /bin/bash -l" {
		t.Fatal(got)
	}
}

func TestVersionWarning(t *testing.T) {
	for out, warn := range map[string]bool{
		"git version 2.50.1\n":             false,
		"git version 2.51.0":               false,
		"git version 3.0.0":                false,
		"git version 2.50.1.windows.1":     false,
		"git version 2.50.0":               true,
		"git version 2.43.0":               true,
		"git version 2.47.3 (Apple Git-1)": true,
		"git version 1.99.9":               true,
		"git version 2.50":                 true,
		"not git":                          true,
		"git version \x1b[31m9.9.9":        true,
	} {
		w := VersionWarning(out)
		if (w != "") != warn {
			t.Errorf("%q: warning %q, want one: %v", out, w, warn)
		}
		if warn && !strings.Contains(w, "git") {
			t.Errorf("%q: %q", out, w)
		}
	}
	if w := VersionWarning("git version 2.43.0"); !strings.Contains(w, "CVE-2025-48384") || !strings.Contains(w, "may have fixed") {
		t.Errorf("warning text: %s", w)
	}
}

// D-043: a clone never fetches submodules, even when the user's git
// configuration asks for recursion.
func TestPrepareDoesNotRecurseIntoSubmodules(t *testing.T) {
	remote := serveRepo(t)
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	os.MkdirAll(sub, 0o755)
	git(t, sub, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(sub, "inner"), []byte("inner\n"), 0o644)
	git(t, sub, "add", "inner")
	git(t, sub, "commit", "-q", "-m", "inner")
	// Add the submodule to the served repository.
	work := filepath.Join(root, "work")
	git(t, root, "clone", "-q", remote, work)
	git(t, work, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "sub")
	git(t, work, "commit", "-q", "-m", "add submodule")
	git(t, work, "push", "-q", "origin", "HEAD:main")

	ws := t.TempDir()
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[submodule]\n\trecurse = true\n[protocol \"file\"]\n\tallow = always\n"), 0o644)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("HOME", home)
	var log bytes.Buffer
	if err := Prepare(ws, remote, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if _, err := os.Stat(filepath.Join(ws, ".gitmodules")); err != nil {
		t.Fatalf("clone lacks .gitmodules: %v\n%s", err, log.String())
	}
	if entries, _ := os.ReadDir(filepath.Join(ws, "sub")); len(entries) != 0 {
		t.Fatalf("submodule was fetched: %v", entries)
	}
}
