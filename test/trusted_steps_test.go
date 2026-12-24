//go:build !windows && integration

package test

import (
	"context"
	"encoding/json"
	"fmt"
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
//
// The hostile runs repeat it all against a native repository that tries
// everything a repository can try during a fetch or a push (makeHostile,
// PLAN 18.12): its hooks, filters and fsmonitor may run on this computer
// in the user's own local Git steps, as the user's Git always runs them,
// but nothing of the repository's runs during a network step, here or in
// the sandbox, no program meant only for the network (upload-pack,
// receive-pack, ssh, askpass, credential helper, ext:: transport) runs at
// all, and none of them sees the credential.
func TestTrustedNetworkSteps(t *testing.T) {
	for _, hostile := range []bool{false, true} {
		for _, every := range []bool{false, true} {
			name := map[bool]string{false: "session", true: "every-operation"}[every]
			if hostile {
				name += "/hostile"
			}
			t.Run(name, func(t *testing.T) {
				if !every {
					onlyBwrap(t, "the courier needs a backend that passes the broker's descriptor (D-078 b)")
				}
				trustedSteps(t, every, hostile)
			})
		}
	}
}

// networkOnly are the programs that only a fetch or a push from the
// native repository itself would run.
var networkOnly = []string{"uploadpack", "receivepack", "sshCommand", "askPass", "credentialHelper", "insteadOf", "alternateRefsCommand"}

// watchedCourier checks each network step as it ends, before its
// transfer repository is removed and while its sandbox is still up.
type watchedCourier struct {
	t           *testing.T
	inner       trusted.Courier
	area, marks string
}

func (w watchedCourier) Do(dir string, request []byte) ([]byte, error) {
	before := listMarks(w.t, w.marks)
	out, err := w.inner.Do(dir, request)
	if m, _ := filepath.Glob(filepath.Join(w.area, dir, "mark-*")); len(m) != 0 {
		w.t.Errorf("a network step ran repository programs in the sandbox: %v", m)
	}
	if after := listMarks(w.t, w.marks); strings.Join(after, ",") != strings.Join(before, ",") {
		w.t.Errorf("a network step ran repository programs on this computer: %v, before %v", after, before)
	}
	grepTree(w.t, filepath.Join(w.area, dir), fakeToken)
	// The sandbox is still up: none of the session's processes, this one
	// (the supervisor) included, carries the credential in its arguments
	// or environment.
	for _, pid := range append([]int{os.Getpid()}, pidsOf(descendants(w.t, os.Getpid()))...) {
		for _, f := range []string{"cmdline", "environ"} {
			if b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/%s", pid, f)); strings.Contains(string(b), fakeToken) {
				w.t.Errorf("the credential is in /proc/%d/%s", pid, f)
			}
		}
	}
	return out, err
}

func trustedSteps(t *testing.T, every, hostile bool) {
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
	pushEnv := filepath.Join(marks, "pre-push-env")
	if hostile {
		// core.hooksPath now names the hostile hooks, so their pre-push
		// runs instead, writing its environment beside its mark.
		makeHostile(t, nat, marks)
		pushEnv = filepath.Join(marks, "pre-push.env")
	}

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
				return watchedCourier{t, c, area, marks}, release, nil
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
	env, err := os.ReadFile(pushEnv)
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
	// D-073 b, D-078: GitHub is asked once per sign-in, after the
	// courier or the operation has finished with the credential.
	if k := strings.Count(out, "remote revocation of the GitHub credential: confirmed"); k != want {
		t.Fatalf("revocation confirmed %d times, want %d\n%s", k, want, out)
	}
	gh.mu.Lock()
	revokes, bad := gh.revokes, gh.revokeBad
	gh.mu.Unlock()
	if revokes != want || len(bad) > 0 {
		t.Fatalf("GitHub got %d revocation requests, want %d; refused: %q", revokes, want, bad)
	}
	if strings.Contains(out, fakeToken) {
		t.Fatal("the credential is in the session's messages or log")
	}
	if left, _ := os.ReadDir(area); len(left) != 0 {
		t.Fatalf("transfer repositories left behind: %v", left)
	}
	grepTree(t, marks, fakeToken)
	grepTree(t, filepath.Join(nat, ".git"), fakeToken)
	if hostile {
		ran := listMarks(t, marks)
		for _, m := range networkOnly {
			for _, r := range ran {
				if r == m {
					t.Errorf("%s ran", m)
				}
			}
		}
		if len(ran) == 0 {
			t.Fatal("no hostile program ran at all: the hostile repository is not set up")
		}
		envs, _ := filepath.Glob(filepath.Join(marks, "*.env"))
		for _, f := range envs {
			b, _ := os.ReadFile(f)
			for _, e := range strings.Split(string(b), "\n") {
				if strings.HasPrefix(e, "GITBOX_") && !own[e] {
					t.Errorf("%s saw %q from Gitbox's sandbox", filepath.Base(f), e)
				}
			}
		}
		hostGitIn(t, nat, "fsck", "--strict", "--no-progress")
		if url := hostGitIn(t, nat, "config", "--get", "remote.origin.url"); url != bare {
			t.Fatalf("native origin changed to %q", url)
		}
		t.Logf("ran on this computer in the user's own local steps: %v", ran)
	}
}

func pidsOf(ps []proc) []int {
	var out []int
	for _, p := range ps {
		out = append(out, p.pid)
	}
	return out
}
