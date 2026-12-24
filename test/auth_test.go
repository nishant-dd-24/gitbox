//go:build !windows && integration

package test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// The token is rebuilt from halves inside the sandbox so the script's own
// text never contains it.
var tokenHalves = [2]string{fakeToken[:12], fakeToken[12:]}

// cred-sandbox-*, git-hooks: sign in with the device flow, clone a private
// repository through the broker, commit with a hook that hunts for the
// credential, push, and confirm the credential is nowhere in the sandbox,
// its output or the logs, and is wiped at the end.
func TestSignInClonePushThroughBroker(t *testing.T) {
	script := `
T="` + tokenHalves[0] + `""` + tokenHalves[1] + `"
echo "readme: $(cat README)"
echo "origin: $(git remote get-url origin)"
mkdir -p .git/hooks
cat > .git/hooks/post-commit <<'HOOK'
#!/bin/sh
echo "hook ran" > /tmp/hook-ran
HOOK
chmod +x .git/hooks/post-commit
echo change >> README
git -c user.name=t -c user.email=t@example.com commit -qam change
cat /tmp/hook-ran
git push -q origin HEAD:main && echo pushed
git ls-remote http://127.0.0.1:3129/octo/other.git >/dev/null 2>&1 && echo "other repo: reachable" || echo "other repo: refused"
env | grep -qF "$T" && echo "token in env" || echo "env clean"
P=$(mktemp -p /tmp); printf '%s\n' "$T" > "$P"
printf 'x%sx' "$T" > /tmp/control # proves the search finds a planted copy
grep -rlsF -f "$P" /workspace /tmp /run /etc /home 2>/dev/null | grep -vxF "$P" | sed 's/^/token in file: /'
grep -lsF -f "$P" /tmp/hook-ran /proc/[0-9]*/environ /proc/[0-9]*/cmdline 2>/dev/null | sed 's/^/token in process: /'
rm -f "$P"
echo done
`
	p, msgs, outPath, gh := sessionParamsGH(t, "octo/secret", "/bin/bash", "-c", script)
	gh.mu.Lock()
	gh.private["octo/secret"] = true
	gh.mu.Unlock()
	// The app is installed on a second repository, and the private
	// repository's number cannot be read before sign-in: the user must be
	// told that the credential reaches both (D-040).
	gh.addRepo("octo/extra", false)
	bare := filepath.Join(gh.projects, "octo/secret.git")
	p.SignIn = gh.flow(t)
	var shown []string
	p.SignInCode = func(c *auth.Code) {
		if c == nil {
			shown = append(shown, "ended")
		} else {
			shown = append(shown, c.UserCode+" "+c.VerificationURI)
		}
	}
	code, err := session.Run(context.Background(), p)
	b, _ := os.ReadFile(outPath)
	out := string(b)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s\n%s", code, err, out, msgs)
	}
	if len(shown) != 2 || !strings.HasPrefix(shown[0], "ABCD-1234 ") || shown[1] != "ended" {
		t.Errorf("the interface heard %q; want the code, then the end", shown)
	}
	for _, want := range []string{
		"readme: hello from octo/secret", "origin: http://127.0.0.1:3129/octo/secret.git",
		"hook ran", "pushed", "other repo: refused", "env clean", "done",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in sandbox output:\n%s", want, out)
		}
	}
	if strings.Count(out, "token in") != 1 || !strings.Contains(out, "token in file: /tmp/control") {
		t.Errorf("credential search: want only the planted control file:\n%s", out)
	}
	if strings.Contains(out, fakeToken) || strings.Contains(msgs.String(), fakeToken) || strings.Contains(msgs.String(), "ghr_") {
		t.Fatal("credential in output or log")
	}
	for _, want := range []string{"Sign in to GitHub on your phone", "ABCD-1234", "signed in to GitHub",
		"remote revocation of the GitHub credential: confirmed", "cleanup: wipe GitHub credential: done", "cleanup: revoke GitHub credential: done",
		"It reaches 2 repositories where the app is installed, not only octo/secret: GitHub does not show this repository before sign-in",
		"It stops working at "} {
		if !strings.Contains(msgs.String(), want) {
			t.Errorf("missing %q in messages:\n%s", want, msgs)
		}
	}
	if got := gh.git(bare, "log", "-1", "--format=%s", "main"); got != "change" {
		t.Errorf("push did not reach the fake GitHub: head is %q", got)
	}
	if gh.repoAsked != "" {
		t.Errorf("repository_id %q sent for a repository whose number is not visible", gh.repoAsked)
	}
	if gh.revokes != 1 || len(gh.revokeBad) > 0 || !gh.revoked {
		t.Errorf("revocation: %d requests, refused %q, revoked %v; want one accepted", gh.revokes, gh.revokeBad, gh.revoked)
	}
}

// Addendum §10 "Remote revocation failure": when GitHub refuses the
// revocation, the session still ends cleanly, Gitbox's copy is wiped,
// and the user is told the credential was not revoked and until when it
// works, never that it was revoked.
func TestRevocationFailure(t *testing.T) {
	for _, status := range []int{422, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			p, msgs, outPath, gh := sessionParamsGH(t, "octo/secret", "/bin/true")
			gh.mu.Lock()
			gh.private["octo/secret"] = true
			gh.revokeStatus = status
			gh.mu.Unlock()
			p.SignIn = gh.flow(t)
			code, err := session.Run(context.Background(), p)
			b, _ := os.ReadFile(outPath)
			if err != nil || code != 0 {
				t.Fatalf("code %d err %v\n%s\n%s", code, err, b, msgs)
			}
			out := msgs.String()
			for _, want := range []string{
				"remote revocation of the GitHub credential: not done (GitHub",
				fmt.Sprintf("HTTP %d", status),
				"this GitHub App credential stops working at ", "https://github.com/settings/apps/authorizations",
				"cleanup: revoke GitHub credential: SKIPPED", "cleanup: wipe GitHub credential: done",
			} {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q in messages:\n%s", want, out)
				}
			}
			if strings.Contains(out, "revoked") || strings.Contains(out, "confirmed") || strings.Contains(out, fakeToken) {
				t.Errorf("messages claim revocation or hold the credential:\n%s", out)
			}
			if gh.revokes != 1 || len(gh.revokeBad) > 0 {
				t.Errorf("GitHub got %d revocation requests (want 1, never retried); refused %q", gh.revokes, gh.revokeBad)
			}
		})
	}
}

// cred-anonymous: without sign-in configured, a public repository is
// cloned, pushing is refused by the broker, and git never prompts.
func TestAnonymousSessionFetchesButCannotPush(t *testing.T) {
	script := `
echo "readme: $(cat README)"
echo x >> README
git -c user.name=t -c user.email=t@example.com commit -qam x
git push origin HEAD:main 2>&1 | tail -2
`
	p, msgs, outPath, gh := sessionParamsGH(t, "octo/public", "/bin/bash", "-c", script)
	code, err := session.Run(context.Background(), p)
	b, _ := os.ReadFile(outPath)
	out := string(b)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s\n%s", code, err, out, msgs)
	}
	if !strings.Contains(out, "readme: hello from octo/public") || !strings.Contains(out, "pushing needs GitHub sign-in") {
		t.Fatalf("output:\n%s", out)
	}
	if !strings.Contains(msgs.String(), "GitHub sign-in is not configured") {
		t.Errorf("no notice about missing sign-in:\n%s", msgs)
	}
	for _, a := range gh.authSeen {
		if a != "" {
			t.Fatalf("anonymous session sent credentials %q", a)
		}
	}
	// PLAN 9.9: a push that failed leaves the work kept, at the commit
	// that was not pushed.
	all, err := recoveryStore(t, p, "public").List()
	if err != nil || len(all) != 1 || all[0].Status != recovery.StatusOK {
		t.Fatalf("%+v %v", all, err)
	}
	m := all[0].Manifest
	readme := snapshotFile(m, "README")
	upstream := gh.git(filepath.Join(gh.projects, "octo/public.git"), "rev-parse", "main")
	if readme == nil || len(m.BaseCommit) != 40 || m.BaseCommit == upstream {
		t.Fatalf("unpushed work not kept: %+v", m)
	}
}

// git-push-policy (D-039): through the broker a real git can create and
// update branches and create tags; deleting a branch, moving a tag and
// writing outside refs/heads and refs/tags are refused before GitHub sees
// the push, and git shows the reason next to the ref.
func TestPushPolicyThroughBroker(t *testing.T) {
	script := `
c() { git -c user.name=t -c user.email=t@example.com "$@"; }
try() { name=$1; shift; if out=$("$@" 2>&1); then echo "$name: pushed"; else echo "$name: refused"; printf '%s\n' "$out" | sed "s/^/$name| /"; fi; }
c checkout -qb feature
echo f >> README; c commit -qam feature
try branch git push origin feature
c tag v1
try tag git push origin v1
echo g >> README; c commit -qam more
c tag -f v1 >/dev/null
try move-tag git push -f origin v1
try delete git push origin :feature
try notes git push origin HEAD:refs/notes/x
try gitbox-ref git push origin HEAD:refs/gitbox/recovery/x
try recovery-branch git push origin HEAD:refs/heads/gitbox/recovery/x
c commit -q --amend -m amended
try force git push -f origin feature
`
	p, msgs, outPath, gh := sessionParamsGH(t, "octo/policy", "/bin/bash", "-c", script)
	bare := filepath.Join(gh.projects, "octo/policy.git")
	p.SignIn = gh.flow(t)
	code, err := session.Run(context.Background(), p)
	b, _ := os.ReadFile(outPath)
	out := string(b)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s\n%s", code, err, out, msgs)
	}
	for _, want := range []string{
		"branch: pushed", "tag: pushed",
		"move-tag: refused", "[remote rejected] v1 -> v1 (gitbox: changing an existing tag",
		"delete: refused", "[remote rejected] feature (gitbox: deleting a ref",
		"notes: refused", "gitbox-ref: refused",
		"recovery-branch: refused", "(gitbox: recovery branches are created only by 'gitbox recover upload'",
		// Not detected by design until D-039's non-fast-forward check
		// exists: a force push whose old id is current goes through.
		"force: pushed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(gh.git(bare, "for-each-ref", "--format=%(refname)"), "refs/notes/") {
		t.Error("a refused ref reached the fake GitHub")
	}
	if got := gh.git(bare, "log", "-1", "--format=%s", "refs/tags/v1"); got != "feature" {
		t.Errorf("tag v1 moved on the fake GitHub: %q", got)
	}
	if !strings.Contains(msgs.String(), "git broker: refused push refs/heads/feature") {
		t.Errorf("refusal not logged:\n%s", msgs)
	}
	// A public repository's number is read before sign-in and the
	// credential is asked for that repository only (D-040).
	if want := fmt.Sprint(gh.ids["octo/policy"]); gh.repoAsked != want {
		t.Errorf("repository_id %q, want %s", gh.repoAsked, want)
	}
	if !strings.Contains(msgs.String(), "It reaches octo/policy only.") {
		t.Errorf("credential reach not reported:\n%s", msgs)
	}
}

// A second session for a repository already in use stops before the
// user is asked to sign in.
func TestSessionInUseStopsBeforeSignIn(t *testing.T) {
	p, msgs, _, gh := sessionParamsGH(t, "octo/busy", "/bin/true")
	gh.mu.Lock()
	gh.private["octo/busy"] = true
	gh.mu.Unlock()
	p.SignIn = gh.flow(t)
	mgr, err := workspace.NewManager(p.Config.WorkspaceRoot)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := workspace.ParseID("octo/busy")
	release, err := mgr.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	code, err := session.Run(context.Background(), p)
	if err == nil || !strings.Contains(err.Error(), "in use by another Gitbox session") {
		t.Fatalf("code %d err %v\n%s", code, err, msgs)
	}
	gh.mu.Lock()
	defer gh.mu.Unlock()
	if gh.polls != 0 || strings.Contains(msgs.String(), "ABCD-1234") {
		t.Fatalf("the user was asked to sign in for a busy workspace:\n%s", msgs)
	}
}
