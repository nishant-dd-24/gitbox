//go:build !windows

package trusted

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// serve serves the bare repositories under projects over smart HTTP, as
// the broker does, and returns the URL of octo/<name>.git.
func serve(t *testing.T, projects, name string) string {
	t.Helper()
	gitPath, _ := exec.LookPath("git")
	srv := httptest.NewServer(&cgi.Handler{
		Path: gitPath, Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + projects, "GIT_HTTP_EXPORT_ALL=1",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"},
	})
	t.Cleanup(srv.Close)
	return srv.URL + "/octo/" + name + ".git"
}

// hostileScript is a program each hostile setting runs: it records its
// name, so a test can see that it ran.
const hostileScript = "#!/bin/sh\necho \"$(basename \"$0\") $*\" >> \"MARKS/$(basename \"$0\")\"\ncat >/dev/null 2>&1 || true\nexit 0\n"

// Hostile makes the native repository at dir as unfriendly as a cloned
// repository's own files and a user's settings can make it: every
// setting and hook that can make git run a program during a fetch or a
// push runs one that leaves a mark in marks. It returns the names of the
// programs.
func Hostile(t *testing.T, dir, marks string) {
	t.Helper()
	bin := filepath.Join(filepath.Dir(marks), "hostile-bin")
	hooks := filepath.Join(filepath.Dir(marks), "hostile-hooks")
	for _, d := range []string{marks, bin, hooks} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := strings.ReplaceAll(hostileScript, "MARKS", marks)
	prog := func(d, name string) string {
		p := filepath.Join(d, name)
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, h := range []string{"pre-push", "reference-transaction", "pre-receive", "update", "post-receive",
		"post-update", "push-to-checkout", "pre-auto-gc", "post-checkout", "post-merge", "fsmonitor-watchman"} {
		prog(hooks, h)
		prog(filepath.Join(dir, ".git", "hooks"), h)
	}
	include := filepath.Join(filepath.Dir(marks), "hostile-include")
	os.WriteFile(include, []byte("[core]\n\tpager = "+prog(bin, "include-pager")+"\n"), 0o644)
	set := [][2]string{
		{"core.hooksPath", hooks},
		{"core.alternateRefsCommand", prog(bin, "alternateRefsCommand")},
		{"core.fsmonitor", prog(bin, "fsmonitor")},
		{"core.sshCommand", prog(bin, "sshCommand")},
		{"core.askPass", prog(bin, "askPass")},
		{"core.pager", prog(bin, "pager")},
		{"credential.helper", prog(bin, "credentialHelper")},
		{"remote.origin.uploadpack", prog(bin, "uploadpack")},
		{"remote.origin.receivepack", prog(bin, "receivepack")},
		{"protocol.allow", "always"},
		{"url.ext::" + prog(bin, "insteadOf") + " %S #.insteadOf", "http://127.0.0.1"},
		{"filter.evil.clean", prog(bin, "filterClean")},
		{"filter.evil.smudge", prog(bin, "filterSmudge")},
		{"filter.evil.process", prog(bin, "filterProcess")},
		{"gc.auto", "1"},
		{"gc.autoDetach", "false"},
		{"include.path", include},
		{"http.proxy", "http://127.0.0.1:9"},
	}
	for _, kv := range set {
		hostGit(t, dir, "config", "--add", kv[0], kv[1])
	}
	os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("* filter=evil\n"), 0o644)
	// A second alternate the transfer repository would follow too.
	os.WriteFile(filepath.Join(dir, ".git", "objects", "info", "alternates"), []byte(filepath.Join(filepath.Dir(marks), "nowhere")+"\n"), 0o644)
}

// marked lists the programs that left a mark.
func marked(t *testing.T, marks string) []string {
	t.Helper()
	es, err := os.ReadDir(marks)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func runTransfer(t *testing.T, tr *Transfer, remote string, req gitop.Request) (*gitop.Result, error) {
	t.Helper()
	req.Version = gitop.Version
	b, _ := json.Marshal(req)
	out, _ := json.Marshal(gitop.RunTransfer(tr.Dir, remote, strings.NewReader(string(b))))
	return gitop.ParseResult(&req, out)
}

// The transfer repository is Gitbox's: nothing the native repository
// configures has a part in the network step, even unsandboxed as here.
func TestNetworkStepIgnoresTheNativeRepository(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	projects := filepath.Join(root, "projects")
	gh := filepath.Join(projects, "octo", "net.git")
	os.MkdirAll(filepath.Dir(gh), 0o755)
	hostGit(t, root, "init", "-q", "--bare", "-b", "main", gh)
	hostGit(t, gh, "config", "http.receivepack", "true")
	remote := serve(t, projects, "net")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	nat := filepath.Join(root, "native")
	hostGit(t, root, "clone", "-q", gh, nat)
	commit(t, nat, "a.txt")
	hostGit(t, nat, "push", "-q", "origin", "main")
	hostGit(t, nat, "fetch", "-q", "origin")
	ours := commit(t, nat, "b.txt")
	old := hostGit(t, nat, "rev-parse", "origin/main")
	marks := filepath.Join(root, "marks")
	Hostile(t, nat, marks)
	os.RemoveAll(marks)
	os.Mkdir(marks, 0o755)

	// Upload: the local step runs the user's pre-push hook, as their git
	// would; the network step runs nothing of theirs.
	tr := newTransfer(t, nat)
	if err := Stage(ctx, nat, tr, "main"); err != nil {
		t.Fatal(err)
	}
	if got := marked(t, marks); strings.Join(got, ",") != "pre-push" {
		t.Fatalf("local upload step ran %v, want the pre-push hook only", got)
	}
	os.RemoveAll(marks)
	os.Mkdir(marks, 0o755)
	r, err := runTransfer(t, tr, remote, gitop.Request{Op: gitop.OpPush, Branch: "main", Lease: old})
	if err != nil || r.Moved.Old != old || r.Moved.New != ours {
		t.Fatalf("network push: %+v %v", r, err)
	}
	if got := marked(t, marks); len(got) != 0 {
		t.Fatalf("the network step ran %v", got)
	}
	if err := Collect(ctx, nat, tr, false); err != nil {
		t.Fatal(err)
	}
	tr.Remove()
	if got := hostGit(t, gh, "rev-parse", "main"); got != ours {
		t.Fatalf("GitHub main %s, want %s", got, ours)
	}
	if got := hostGit(t, nat, "rev-parse", "refs/gitbox/replaced/main/"+old); got != old {
		t.Fatalf("replaced record %q", got)
	}

	// Fetch: another upload arrives through a fresh transfer repository.
	other := filepath.Join(root, "other")
	c := exec.Command("git", "clone", "-q", gh, other)
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	theirs := commit(t, other, "c.txt")
	hostGit(t, other, "push", "-q", "origin", "main")
	os.RemoveAll(marks)
	os.Mkdir(marks, 0o755)
	tr = newTransfer(t, nat)
	defer tr.Remove()
	if err := SeedRemotes(ctx, nat, tr); err != nil {
		t.Fatal(err)
	}
	if r, err := runTransfer(t, tr, remote, gitop.Request{Op: gitop.OpFetch}); err != nil || len(r.Branches.Branches) == 0 {
		t.Fatalf("network fetch: %+v %v", r, err)
	}
	if got := marked(t, marks); len(got) != 0 {
		t.Fatalf("the network step ran %v", got)
	}
	if err := Collect(ctx, nat, tr, true); err != nil {
		t.Fatal(err)
	}
	if got := hostGit(t, nat, "rev-parse", "origin/main"); got != theirs {
		t.Fatalf("native origin/main %s, want %s", got, theirs)
	}
	if url := hostGit(t, nat, "config", "--get", "remote.origin.url"); url != gh {
		t.Fatalf("native origin changed to %q", url)
	}
}

func TestRunTransferRefuses(t *testing.T) {
	_, nat := setup(t)
	tr := newTransfer(t, nat)
	defer tr.Remove()
	const remote = "http://127.0.0.1:1/octo/x.git"
	if _, err := runTransfer(t, tr, remote, gitop.Request{Op: gitop.OpStatus}); err == nil {
		t.Error("status in a transfer repository")
	}
	if _, err := runTransfer(t, tr, remote, gitop.Request{Op: gitop.OpPull, Branch: "main"}); err == nil {
		t.Error("pull in a transfer repository")
	}
	if _, err := runTransfer(t, &Transfer{Dir: nat}, remote, gitop.Request{Op: gitop.OpFetch}); err == nil {
		t.Error("fetch in a working tree")
	}
	if _, err := runTransfer(t, &Transfer{Dir: filepath.Join(nat, ".git")}, remote, gitop.Request{Op: gitop.OpFetch}); err == nil {
		t.Error("fetch in a native .git that is not a transfer repository")
	}
	// Only HTTP reaches anything: a path remote is refused by protocol.allow.
	gh := filepath.Join(t.TempDir(), "gh.git")
	if r := gitop.RunTransfer(tr.Dir, gh, strings.NewReader(`{"version":1,"op":"fetch"}`)); r.Error == nil {
		t.Error("fetch from a path")
	}
}

// The courier (D-078) serves one request per line, in order, each in its
// own transfer repository, and ends when its input does.
func TestCourierLoop(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	projects := filepath.Join(root, "projects")
	gh := filepath.Join(projects, "octo", "c.git")
	os.MkdirAll(filepath.Dir(gh), 0o755)
	hostGit(t, root, "init", "-q", "--bare", "-b", "main", gh)
	hostGit(t, gh, "config", "http.receivepack", "true")
	remote := serve(t, projects, "c")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	nat := filepath.Join(root, "native")
	hostGit(t, root, "clone", "-q", gh, nat)
	ours := commit(t, nat, "a.txt")
	obj, format, err := ObjectsOf(ctx, nat)
	if err != nil {
		t.Fatal(err)
	}
	area := filepath.Join(root, "area")
	os.Mkdir(area, 0o700)
	t1, err := NewTransfer(filepath.Join(area, "t1"), obj, format)
	if err != nil {
		t.Fatal(err)
	}
	if err := Stage(ctx, nat, t1, "main"); err != nil {
		t.Fatal(err)
	}
	_, err = NewTransfer(filepath.Join(area, "t2"), obj, format)
	if err != nil {
		t.Fatal(err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan int, 1)
	go func() { done <- gitop.Courier(area, remote, inR, outW); outW.Close() }()
	rd := bufio.NewReader(outR)
	ask := func(dir string, req gitop.Request) (*gitop.Result, error) {
		t.Helper()
		req.Version = gitop.Version
		b, _ := json.Marshal(req)
		line, _ := json.Marshal(gitop.CourierRequest{Dir: dir, Request: b})
		if _, err := inW.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
		out, err := gitop.ReadLine(rd, gitop.MaxResultBytes)
		if err != nil {
			t.Fatal(err)
		}
		return gitop.ParseResult(&req, out)
	}
	if r, err := ask("t1", gitop.Request{Op: gitop.OpPush, Branch: "main"}); err != nil || r.Moved.New != ours {
		t.Fatalf("push: %+v %v", r, err)
	}
	for _, dir := range []string{"../t1", "t1/..", "x", "", "t1\x00"} {
		if _, err := ask(dir, gitop.Request{Op: gitop.OpFetch}); err == nil {
			t.Fatalf("dir %q accepted", dir)
		}
	}
	if _, err := ask("t2", gitop.Request{Op: gitop.OpStatus}); err == nil {
		t.Fatal("status through the courier")
	}
	if r, err := ask("t2", gitop.Request{Op: gitop.OpFetch}); err != nil || len(r.Branches.Branches) != 1 || r.Branches.Branches[0].Head != ours {
		t.Fatalf("fetch: %+v %v", r, err)
	}
	inW.Close()
	if code := <-done; code != 0 {
		t.Fatalf("courier exit %d", code)
	}
	if got := hostGit(t, gh, "rev-parse", "main"); got != ours {
		t.Fatalf("GitHub main %s", got)
	}

	// A line that is not a request ends the courier: the supervisor never
	// sends one.
	inR2, inW2 := io.Pipe()
	go func() { inW2.Write([]byte(strings.Repeat("x", gitop.MaxCourierLine+10) + "\n")); inW2.Close() }()
	if code := gitop.Courier(area, remote, inR2, io.Discard); code != 125 {
		t.Fatalf("an overlong line: exit %d", code)
	}
}
