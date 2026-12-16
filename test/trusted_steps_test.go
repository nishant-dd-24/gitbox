//go:build integration

package test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/trusted"
)

// TestTrustedNetworkSteps: a Trusted session's uploads, fetches and get
// latest through real network sandboxes, in both sign-in policies (D-073,
// D-078, D-079, PLAN 18.7 and 18.12). Signed in for the session, three
// operations sign in once; signed in for every operation, three times.
// The user's pre-push hook runs on this computer and never sees the
// credential; the credential is wiped each time a sandbox ends and is
// never written anywhere Gitbox or the user can find it afterwards.
func TestTrustedNetworkSteps(t *testing.T) {
	for _, every := range []bool{false, true} {
		name := map[bool]string{false: "session", true: "every-operation"}[every]
		t.Run(name, func(t *testing.T) {
			if !every {
				onlyBwrap(t, "the courier needs a backend that passes the broker's descriptor (D-078 b)")
			}
			trustedSteps(t, every)
		})
	}
}

func trustedSteps(t *testing.T, every bool) {
	ctx := context.Background()
	p, msgs, _, gh := sessionParamsGH(t, "octo/steps")
	p.SignIn = gh.flow(t)
	bare := filepath.Join(gh.projects, "octo/steps.git")
	root := t.TempDir()
	nat := filepath.Join(root, "native")
	hostGitIn(t, root, "clone", "-q", bare, nat)
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	marks := filepath.Join(root, "marks")
	os.Mkdir(marks, 0o755)
	os.WriteFile(filepath.Join(nat, ".git", "hooks", "pre-push"),
		[]byte("#!/bin/sh\nenv > "+filepath.Join(marks, "pre-push-env")+"\ncat >/dev/null\n"), 0o755)

	r, err := trusted.Open(nat, trusted.Places{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	objects, format, err := trusted.ObjectsOf(ctx, nat)
	if err != nil {
		t.Fatal(err)
	}
	area := filepath.Join(root, "area")
	if err := os.Mkdir(area, 0o700); err != nil {
		t.Fatal(err)
	}
	steps := &session.NetworkSteps{Params: p, Area: area, Objects: objects, EveryOperation: every}
	defer steps.Close(30 * time.Second)
	n := &trusted.Native{Repo: r, Self: os.Getenv("GITBOX_BIN"),
		BeforeWrite: func(context.Context, string) error { return nil },
		Net: &trusted.Network{Area: area, Objects: objects, Format: format,
			Open: func(ctx context.Context) (trusted.Courier, func(), error) {
				c, release, err := steps.Open(ctx)
				if err != nil {
					return nil, nil, err
				}
				return c, release, nil
			}}}
	run := func(req gitop.Request) *gitop.Result {
		t.Helper()
		req.Version = gitop.Version
		b, _ := json.Marshal(req)
		out, err := n.Run(ctx, req.Op, b, true, true)
		if err != nil {
			t.Fatalf("%s: %v\n%s", req.Op, err, msgs)
		}
		res, err := gitop.ParseResult(&req, out)
		if err != nil {
			t.Fatalf("%s: %v\n%s", req.Op, err, msgs)
		}
		return res
	}

	os.WriteFile(filepath.Join(nat, "ours.txt"), []byte("ours\n"), 0o644)
	hostGitIn(t, nat, "add", "ours.txt")
	hostGitIn(t, nat, "commit", "-q", "-m", "ours")
	ours := hostGitIn(t, nat, "rev-parse", "HEAD")
	if res := run(gitop.Request{Op: gitop.OpPush, Branch: "main"}); res.Moved.New != ours {
		t.Fatalf("upload: %+v", res.Moved)
	}
	if got := gh.git(bare, "rev-parse", "main"); got != ours {
		t.Fatalf("GitHub main %s, want %s", got, ours)
	}
	env, err := os.ReadFile(filepath.Join(marks, "pre-push-env"))
	if err != nil {
		t.Fatal("the pre-push hook did not run on this computer")
	}
	// The user's git inherits this test's environment, its GITBOX_TEST_
	// settings included, as it would the user's shell; anything else
	// named GITBOX_ would come from Gitbox's sandboxes.
	own := map[string]bool{}
	for _, e := range os.Environ() {
		own[e] = true
	}
	if strings.Contains(string(env), fakeToken) {
		t.Fatal("the pre-push hook saw the credential")
	}
	for _, e := range strings.Split(string(env), "\n") {
		if strings.HasPrefix(e, "GITBOX_") && !own[e] {
			t.Fatalf("the pre-push hook saw %q from Gitbox's sandbox", e)
		}
	}

	other := t.TempDir()
	gh.git(other, "clone", "-q", bare, ".")
	os.WriteFile(filepath.Join(other, "theirs.txt"), []byte("theirs\n"), 0o644)
	gh.git(other, "add", "theirs.txt")
	gh.git(other, "commit", "-q", "-m", "theirs")
	gh.git(other, "push", "-q", "origin", "main")
	theirs := gh.git(other, "rev-parse", "HEAD")
	run(gitop.Request{Op: gitop.OpFetch})
	if got := hostGitIn(t, nat, "rev-parse", "origin/main"); got != theirs {
		t.Fatalf("native origin/main %s, want %s", got, theirs)
	}
	if res := run(gitop.Request{Op: gitop.OpPull, Branch: "main"}); res.Moved.Old != ours || res.Moved.New != theirs {
		t.Fatalf("get latest: %+v", res.Moved)
	}
	if got := hostGitIn(t, nat, "rev-parse", "HEAD"); got != theirs {
		t.Fatalf("native HEAD %s, want %s", got, theirs)
	}

	if err := steps.Close(30 * time.Second); err != nil {
		t.Fatalf("courier: %v\n%s", err, msgs)
	}
	out := msgs.String()
	want := 1
	if every {
		want = 3
	}
	if k := strings.Count(out, "signed in to GitHub"); k != want {
		t.Fatalf("signed in %d times, want %d\n%s", k, want, out)
	}
	if k := strings.Count(out, "cleanup: wipe GitHub credential: done"); k != want {
		t.Fatalf("credential wiped %d times, want %d\n%s", k, want, out)
	}
	if strings.Contains(out, fakeToken) {
		t.Fatal("the credential is in the session's messages or log")
	}
	if left, _ := os.ReadDir(area); len(left) != 0 {
		t.Fatalf("transfer repositories left behind: %v", left)
	}
	grepTree(t, marks, fakeToken)
	grepTree(t, filepath.Join(nat, ".git"), fakeToken)
}
