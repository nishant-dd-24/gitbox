//go:build integration

package test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/session"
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
	bare := filepath.Join(gh.projects, "octo/secret.git")
	p.SignIn = gh.flow(t)
	code, err := session.Run(context.Background(), p)
	b, _ := os.ReadFile(outPath)
	out := string(b)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s\n%s", code, err, out, msgs)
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
		"remote revocation SKIPPED", "cleanup: wipe GitHub credential: done", "cleanup: revoke GitHub credential: SKIPPED"} {
		if !strings.Contains(msgs.String(), want) {
			t.Errorf("missing %q in messages:\n%s", want, msgs)
		}
	}
	if got := gh.git(bare, "log", "-1", "--format=%s", "main"); got != "change" {
		t.Errorf("push did not reach the fake GitHub: head is %q", got)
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
}
