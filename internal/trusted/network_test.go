//go:build !windows

package trusted

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// testCourier stands in for the network step's sandbox: the same helper
// in the transfer repository, run in process, against Git's own HTTP
// backend serving the "GitHub" repository, since a transfer repository
// reaches GitHub over HTTP only.
type testCourier struct {
	area, url string
	dirs      []string
	opened    int
	released  int
}

func (c *testCourier) Do(dir string, request []byte) ([]byte, error) {
	c.dirs = append(c.dirs, dir)
	if fi, err := os.Stat(filepath.Join(c.area, dir)); err != nil || !fi.IsDir() {
		return nil, errors.New("no transfer repository")
	}
	return json.Marshal(gitop.RunTransfer(filepath.Join(c.area, dir), c.url, bytes.NewReader(request)))
}

func serveGitHub(t *testing.T, gh string) string {
	t.Helper()
	bin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	s := httptest.NewServer(&cgi.Handler{Path: bin, Args: []string{"http-backend"}, Env: []string{
		"GIT_PROJECT_ROOT=" + filepath.Dir(gh), "GIT_HTTP_EXPORT_ALL=1",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.receivepack", "GIT_CONFIG_VALUE_0=true",
	}})
	t.Cleanup(s.Close)
	return s.URL + "/" + filepath.Base(gh)
}

func networkNative(t *testing.T) (*Native, *testCourier, string, string) {
	t.Helper()
	gh, nat := setup(t)
	r, err := Open(nat, Places{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	objects, format, err := ObjectsOf(context.Background(), nat)
	if err != nil {
		t.Fatal(err)
	}
	c := &testCourier{area: t.TempDir(), url: serveGitHub(t, gh)}
	n := &Native{Repo: r, Self: gitboxBinary(t), BeforeWrite: func(context.Context, string) error { return nil },
		Net: &Network{Area: c.area, Objects: objects, Format: format,
			Open: func(context.Context) (Courier, func(), error) {
				c.opened++
				return c, func() { c.released++ }, nil
			}}}
	return n, c, gh, nat
}

// TestNativeNetwork (D-073, PLAN 18.7): uploads, fetches and get latest
// go through a transfer repository that is removed afterwards; the
// user's pre-push hook runs on this computer, not in the network step;
// the native configuration is never the network step's; and each
// operation opens and releases the courier once.
func TestNativeNetwork(t *testing.T) {
	ctx := context.Background()
	n, c, gh, nat := networkNative(t)
	marks := t.TempDir()
	hook := filepath.Join(nat, ".git", "hooks", "pre-push")
	os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+filepath.Join(marks, "pre-push")+"\n"), 0o755)
	// A native setting that would send uploads elsewhere is not read by
	// the network step.
	hostGit(t, nat, "config", "url./nowhere/.insteadOf", "http://")

	ours := commit(t, nat, "b.txt")
	out, err := n.Run(ctx, "upload", request(t, gitop.Request{Op: gitop.OpPush, Branch: "main"}), true, true)
	if err != nil {
		t.Fatal(err)
	}
	if r := result(t, out); r.Error != nil || r.Moved == nil || r.Moved.New != ours {
		t.Fatalf("upload: %s", out)
	}
	if got := hostGit(t, gh, "rev-parse", "main"); got != ours {
		t.Fatalf("GitHub main %s, want %s", got, ours)
	}
	if _, err := os.Stat(filepath.Join(marks, "pre-push")); err != nil {
		t.Fatal("the user's pre-push hook did not run on this computer")
	}
	if got := hostGit(t, nat, "rev-parse", "refs/remotes/origin/main"); got != ours {
		t.Fatalf("native origin/main %s after upload", got)
	}

	// Someone else uploads; fetch brings it back and answers with the
	// native repository's branches.
	other := filepath.Join(t.TempDir(), "other")
	hostGit(t, filepath.Dir(other), "clone", "-q", gh, other)
	theirs := commit(t, other, "c.txt")
	hostGit(t, other, "push", "-q", "origin", "main")
	out, err = n.Run(ctx, "fetch", request(t, gitop.Request{Op: gitop.OpFetch}), true, true)
	if err != nil {
		t.Fatal(err)
	}
	r := result(t, out)
	local := false
	for _, b := range r.Branches.Branches {
		if b.Name == "main" && !b.Remote {
			local = b.Behind == 1
		}
	}
	if r.Error != nil || !local {
		t.Fatalf("fetch: %s", out)
	}
	if got := hostGit(t, nat, "rev-parse", "refs/remotes/origin/main"); got != theirs {
		t.Fatalf("native origin/main %s, want %s", got, theirs)
	}

	// Get latest fast-forwards, as the user's git.
	out, err = n.Run(ctx, "get latest", request(t, gitop.Request{Op: gitop.OpPull, Branch: "main"}), true, true)
	if err != nil {
		t.Fatal(err)
	}
	if r := result(t, out); r.Error != nil || r.Moved.Old != ours || r.Moved.New != theirs {
		t.Fatalf("get latest: %s", out)
	}

	// An upload GitHub refuses comes back as Git's answer, and nothing
	// is brought back.
	hostGit(t, nat, "reset", "-q", "--hard", ours)
	commit(t, nat, "d.txt")
	out, err = n.Run(ctx, "upload", request(t, gitop.Request{Op: gitop.OpPush, Branch: "main"}), true, true)
	if err != nil {
		t.Fatal(err)
	}
	if r := result(t, out); r.Error == nil || r.Error.Kind != gitop.ErrRejected {
		t.Fatalf("upload behind: %s", out)
	}
	if got := hostGit(t, gh, "rev-parse", "main"); got != theirs {
		t.Fatal("their work was overwritten")
	}

	if c.opened != 4 || c.released != 4 {
		t.Fatalf("courier opened %d, released %d, want 4 each", c.opened, c.released)
	}
	if left, _ := os.ReadDir(c.area); len(left) != 0 {
		t.Fatalf("transfer repositories left behind: %v", left)
	}
	if strings.Join(c.dirs, ",") != "t1,t2,t3,t4" {
		t.Fatalf("transfer names %v", c.dirs)
	}
}

// Without a Network, or for an operation that is not a fetch or upload,
// nothing reaches GitHub; a write still needs its snapshot first.
func TestNativeNetworkRefusals(t *testing.T) {
	ctx := context.Background()
	n, c, _, _ := networkNative(t)
	if _, err := n.Run(ctx, "status", request(t, gitop.Request{Op: gitop.OpStatus}), false, true); err == nil {
		t.Fatal("status as a network step")
	}
	n.BeforeWrite = nil
	if _, err := n.Run(ctx, "upload", request(t, gitop.Request{Op: gitop.OpPush, Branch: "main"}), true, true); !errors.Is(err, ErrNoSnapshot) {
		t.Fatalf("upload without a snapshot: %v", err)
	}
	n.BeforeWrite = func(context.Context, string) error { return nil }
	net := n.Net
	n.Net = nil
	if _, err := n.Run(ctx, "fetch", request(t, gitop.Request{Op: gitop.OpFetch}), true, true); !errors.Is(err, ErrNetworkStep) {
		t.Fatalf("fetch without a network: %v", err)
	}
	n.Net = net
	n.Net.Open = func(context.Context) (Courier, func(), error) { return nil, nil, errors.New("not signed in") }
	if _, err := n.Run(ctx, "fetch", request(t, gitop.Request{Op: gitop.OpFetch}), true, true); err == nil || !strings.Contains(err.Error(), "not signed in") {
		t.Fatalf("fetch with no courier: %v", err)
	}
	if c.opened != 0 {
		t.Fatalf("courier opened %d times", c.opened)
	}
	if left, _ := os.ReadDir(c.area); len(left) != 0 {
		t.Fatalf("transfer repositories left behind: %v", left)
	}
}
