package gitprep

import (
	"bytes"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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

func TestPrepareRefusals(t *testing.T) {
	for _, r := range []string{"https://github.com/o/r.git", "http://127.0.0.1:3129/o/r", "http://127.0.0.1:3129/o/r.git --upload-pack=x", "http://10.0.0.1:3129/o/r.git"} {
		if err := Prepare(t.TempDir(), r, &bytes.Buffer{}); err == nil {
			t.Errorf("remote %q accepted", r)
		}
	}
	if Main([]string{"x"}) != 2 {
		t.Fatal("bad arguments accepted")
	}
	got := Args("/run/gitbox/gitbox", "http://127.0.0.1:3129/o/r.git", []string{"/bin/bash", "-l"})
	if strings.Join(got, " ") != "/run/gitbox/gitbox __gitprep http://127.0.0.1:3129/o/r.git -- /bin/bash -l" {
		t.Fatal(got)
	}
}
