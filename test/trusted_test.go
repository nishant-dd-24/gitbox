//go:build !windows && integration

package test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/cli"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/trusted"
)

// markCmd is a shell command that records that it ran, with its
// environment, on the host in marks, and inside a sandbox in the
// transfer repository (the one place there it could write).
func markCmd(marks, name string) string {
	return "echo ran >> " + marks + "/" + name + " 2>/dev/null; env >> " + marks + "/" + name + ".env 2>/dev/null; " +
		"touch /workspace/mark-" + name + " 2>/dev/null; true"
}

// makeHostile gives the native repository at dir every hook and setting
// that can make git run a program during a fetch or a push.
func makeHostile(t *testing.T, dir, marks string) {
	t.Helper()
	hooks := filepath.Join(filepath.Dir(marks), "hostile-hooks")
	for _, d := range []string{marks, hooks} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, h := range []string{"pre-push", "reference-transaction", "pre-receive", "update", "post-receive",
		"post-update", "push-to-checkout", "pre-auto-gc", "fsmonitor-watchman"} {
		body := "#!/bin/sh\n" + markCmd(marks, h) + "\ncat >/dev/null 2>&1\nexit 0\n"
		for _, d := range []string{hooks, filepath.Join(dir, ".git", "hooks")} {
			if err := os.WriteFile(filepath.Join(d, h), []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	include := filepath.Join(filepath.Dir(marks), "hostile-include")
	os.WriteFile(include, []byte("[core]\n\tpager = "+markCmd(marks, "includePager")+"\n"), 0o644)
	for _, kv := range [][2]string{
		{"core.hooksPath", hooks},
		{"core.alternateRefsCommand", markCmd(marks, "alternateRefsCommand")},
		{"core.fsmonitor", markCmd(marks, "fsmonitor")},
		{"core.sshCommand", markCmd(marks, "sshCommand")},
		{"core.askPass", markCmd(marks, "askPass")},
		{"core.pager", markCmd(marks, "pager")},
		{"credential.helper", "!" + markCmd(marks, "credentialHelper")},
		{"remote.origin.uploadpack", markCmd(marks, "uploadpack")},
		{"remote.origin.receivepack", markCmd(marks, "receivepack")},
		{"protocol.allow", "always"},
		{"url.ext::sh -c " + markCmd(marks, "insteadOf") + " #.insteadOf", "http://127.0.0.1"},
		{"filter.evil.clean", markCmd(marks, "filterClean")},
		{"filter.evil.smudge", markCmd(marks, "filterSmudge")},
		{"gc.auto", "1"},
		{"gc.autoDetach", "false"},
		{"include.path", include},
		{"http.proxy", "http://127.0.0.1:9"},
	} {
		hostGitIn(t, dir, "config", "--add", kv[0], kv[1])
	}
	os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("* filter=evil\n"), 0o644)
}

func hostGitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func listMarks(t *testing.T, marks string) []string {
	t.Helper()
	es, _ := os.ReadDir(marks)
	var n []string
	for _, e := range es {
		if !strings.HasSuffix(e.Name(), ".env") {
			n = append(n, e.Name())
		}
	}
	sort.Strings(n)
	return n
}

// treeHash fingerprints every file under dir: path, mode, size, content.
func treeHash(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		fi, _ := d.Info()
		rel, _ := filepath.Rel(dir, p)
		h.Write([]byte(rel + "\x00" + fi.Mode().String() + "\x00"))
		if d.Type().IsRegular() {
			b, _ := os.ReadFile(p)
			h.Write(b)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))
}

// grepTree fails the test if needle appears in any file under dir.
func grepTree(t *testing.T, dir, needle string) {
	t.Helper()
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), needle) {
				t.Errorf("the token is in %s", p)
			}
		}
		return nil
	})
}

// TestTrustedNetworkStep: the network step of Trusted Mode, sandboxed,
// signed in, against a native repository that tries everything a
// repository can try during a fetch or a push (PLAN 18.3).
func TestTrustedNetworkStep(t *testing.T) {
	ctx := context.Background()
	p, msgs, _, gh := sessionParamsGH(t, "octo/trust")
	p.SignIn = gh.flow(t)
	bare := filepath.Join(gh.projects, "octo/trust.git")
	root := t.TempDir()
	nat := filepath.Join(root, "native")
	hostGitIn(t, root, "clone", "-q", bare, nat)
	os.WriteFile(filepath.Join(nat, "ours.txt"), []byte("ours\n"), 0o644)
	hostGitIn(t, nat, "add", "ours.txt")
	hostGitIn(t, nat, "commit", "-q", "-m", "ours")
	ours := hostGitIn(t, nat, "rev-parse", "HEAD")
	old := hostGitIn(t, nat, "rev-parse", "origin/main")
	marks := filepath.Join(root, "marks")
	makeHostile(t, nat, marks)
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	objects, format, err := trusted.ObjectsOf(ctx, nat)
	if err != nil {
		t.Fatal(err)
	}

	step := func(tr *trusted.Transfer, req gitop.Request) *gitop.Result {
		t.Helper()
		req.Version = gitop.Version
		b, _ := json.Marshal(req)
		var out []byte
		p.GitOp = &session.GitOp{Name: req.Op, Request: b, Write: true, Network: true, Result: &out}
		p.Transfer = &session.Transfer{Dir: tr.Dir, Objects: tr.Objects}
		before := treeHash(t, objects)
		code, err := session.Run(ctx, p)
		if err != nil || code != 0 {
			t.Fatalf("%s: code %d err %v\n%s", req.Op, code, err, msgs)
		}
		if treeHash(t, objects) != before {
			t.Fatalf("%s changed the native objects", req.Op)
		}
		r, err := gitop.ParseResult(&req, out)
		if err != nil {
			t.Fatalf("%s: %v\n%s", req.Op, err, msgs)
		}
		// Nothing of the native repository's ran in the sandbox, which
		// could only have written into the transfer repository.
		if m, _ := filepath.Glob(filepath.Join(tr.Dir, "mark-*")); len(m) != 0 {
			t.Fatalf("%s ran repository programs in the sandbox: %v", req.Op, m)
		}
		if got := listMarks(t, marks); len(got) != 0 {
			t.Fatalf("%s ran repository programs on the host: %v", req.Op, got)
		}
		grepTree(t, tr.Dir, fakeToken)
		return r
	}
	reset := func() {
		os.RemoveAll(marks)
		os.Mkdir(marks, 0o755)
	}

	// Upload.
	reset()
	tr, err := trusted.NewTransfer(filepath.Join(t.TempDir(), "transfer"), objects, format)
	if err != nil {
		t.Fatal(err)
	}
	if err := trusted.Stage(ctx, nat, tr, "main"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(listMarks(t, marks), ","); got != "pre-push" {
		t.Fatalf("the local upload step ran %q, want the pre-push hook only", got)
	}
	reset()
	if r := step(tr, gitop.Request{Op: gitop.OpPush, Branch: "main", Lease: old}); r.Moved.New != ours || r.Moved.Old != old {
		t.Fatalf("upload: %+v", r.Moved)
	}
	if err := trusted.Collect(ctx, nat, tr, false); err != nil {
		t.Fatal(err)
	}
	tr.Remove()
	if got := gh.git(bare, "rev-parse", "main"); got != ours {
		t.Fatalf("GitHub main %s, want %s", got, ours)
	}
	if got := hostGitIn(t, nat, "rev-parse", "origin/main"); got != ours {
		t.Fatalf("native origin/main %s, want %s", got, ours)
	}

	// Someone else uploads; a fetch brings it in.
	other := t.TempDir()
	gh.git(other, "clone", "-q", bare, ".")
	os.WriteFile(filepath.Join(other, "theirs.txt"), []byte("theirs\n"), 0o644)
	gh.git(other, "add", "theirs.txt")
	gh.git(other, "commit", "-q", "-m", "theirs")
	gh.git(other, "push", "-q", "origin", "main")
	theirs := gh.git(other, "rev-parse", "HEAD")
	reset()
	tr, err = trusted.NewTransfer(filepath.Join(t.TempDir(), "transfer"), objects, format)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Remove()
	if err := trusted.SeedRemotes(ctx, nat, tr); err != nil {
		t.Fatal(err)
	}
	step(tr, gitop.Request{Op: gitop.OpFetch})
	if err := trusted.Collect(ctx, nat, tr, true); err != nil {
		t.Fatal(err)
	}
	if got := hostGitIn(t, nat, "rev-parse", "origin/main"); got != theirs {
		t.Fatalf("native origin/main %s, want %s", got, theirs)
	}

	// The broker's policy holds: no recovery branch through a transfer
	// repository either.
	hostGitIn(t, nat, "branch", "gitbox/recovery/x")
	reset()
	tr2, err := trusted.NewTransfer(filepath.Join(t.TempDir(), "transfer"), objects, format)
	if err != nil {
		t.Fatal(err)
	}
	defer tr2.Remove()
	if err := trusted.Stage(ctx, nat, tr2, "gitbox/recovery/x"); err != nil {
		t.Fatal(err)
	}
	reset()
	req := gitop.Request{Version: gitop.Version, Op: gitop.OpPush, Branch: "gitbox/recovery/x"}
	b, _ := json.Marshal(req)
	var out []byte
	p.GitOp = &session.GitOp{Name: "push", Request: b, Write: true, Network: true, Result: &out}
	p.Transfer = &session.Transfer{Dir: tr2.Dir, Objects: tr2.Objects}
	if code, err := session.Run(ctx, p); err != nil || code != 0 {
		t.Fatalf("push: %d %v", code, err)
	}
	if _, err := gitop.ParseResult(&req, out); err == nil {
		t.Fatal("a recovery branch was uploaded")
	}
	if got := gh.git(bare, "branch", "--list", "gitbox/*"); got != "" {
		t.Fatalf("GitHub has %q", got)
	}

	hostGitIn(t, nat, "fsck", "--strict", "--no-progress")
	if url := hostGitIn(t, nat, "config", "--get", "remote.origin.url"); url != bare {
		t.Fatalf("native origin changed to %q", url)
	}
	grepTree(t, marks, fakeToken)
	grepTree(t, filepath.Join(nat, ".git"), fakeToken)
}

// A transfer repository is only for a network operation.
func TestTrustedTransferRefusals(t *testing.T) {
	p, _, _, _ := sessionParamsGH(t, "octo/trust2")
	var out []byte
	p.GitOp = &session.GitOp{Name: "status", Request: []byte(`{"version":1,"op":"status"}`), Result: &out}
	p.Transfer = &session.Transfer{Dir: t.TempDir(), Objects: t.TempDir()}
	if _, err := session.Run(context.Background(), p); err == nil {
		t.Fatal("a local operation with a transfer repository")
	}
	p.GitOp.Network = true
	p.Transfer.Dir = "relative"
	if _, err := session.Run(context.Background(), p); err == nil {
		t.Fatal("a relative transfer repository")
	}
}

// TestTrustedCourier: one sign-in for the whole session (D-078). The
// courier stays up between operations, uploads and fetches in fresh
// transfer repositories, runs nothing of a hostile native repository,
// and its session ends, credential wiped, when it is closed.
func TestTrustedCourier(t *testing.T) {
	onlyBwrap(t, "the courier needs a backend that passes the broker's descriptor (D-078 b); TestCourierRefusedOnContainers covers the others")
	ctx := context.Background()
	p, msgs, _, gh := sessionParamsGH(t, "octo/courier")
	p.SignIn = gh.flow(t)
	bare := filepath.Join(gh.projects, "octo/courier.git")
	root := t.TempDir()
	nat := filepath.Join(root, "native")
	hostGitIn(t, root, "clone", "-q", bare, nat)
	os.WriteFile(filepath.Join(nat, "ours.txt"), []byte("ours\n"), 0o644)
	hostGitIn(t, nat, "add", "ours.txt")
	hostGitIn(t, nat, "commit", "-q", "-m", "ours")
	ours := hostGitIn(t, nat, "rev-parse", "HEAD")
	marks := filepath.Join(root, "marks")
	makeHostile(t, nat, marks)
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	objects, format, err := trusted.ObjectsOf(ctx, nat)
	if err != nil {
		t.Fatal(err)
	}
	area := filepath.Join(root, "area")
	if err := os.Mkdir(area, 0o700); err != nil {
		t.Fatal(err)
	}
	c, err := session.NewCourier(area, objects)
	if err != nil {
		t.Fatal(err)
	}
	p.Courier = c
	type ended struct {
		code int
		err  error
	}
	done := make(chan ended, 1)
	go func() { code, err := session.Run(ctx, p); done <- ended{code, err} }()
	t.Cleanup(func() { c.Close() })

	n := 0
	ask := func(prep func(*trusted.Transfer), req gitop.Request) (*gitop.Result, *trusted.Transfer) {
		t.Helper()
		n++
		dir := "t" + string(rune('0'+n))
		tr, err := trusted.NewTransfer(filepath.Join(area, dir), objects, format)
		if err != nil {
			t.Fatal(err)
		}
		prep(tr)
		os.RemoveAll(marks)
		os.Mkdir(marks, 0o755)
		before := treeHash(t, objects)
		req.Version = gitop.Version
		b, _ := json.Marshal(req)
		out, err := c.Do(dir, b)
		if err != nil {
			t.Fatalf("%s: %v\n%s", req.Op, err, msgs)
		}
		if treeHash(t, objects) != before {
			t.Fatalf("%s changed the native objects", req.Op)
		}
		if m, _ := filepath.Glob(filepath.Join(tr.Dir, "mark-*")); len(m) != 0 {
			t.Fatalf("%s ran repository programs in the sandbox: %v", req.Op, m)
		}
		if got := listMarks(t, marks); len(got) != 0 {
			t.Fatalf("%s ran repository programs: %v", req.Op, got)
		}
		grepTree(t, tr.Dir, fakeToken)
		r, err := gitop.ParseResult(&req, out)
		if err != nil {
			t.Fatalf("%s: %v\n%s", req.Op, err, msgs)
		}
		return r, tr
	}

	r, tr := ask(func(tr *trusted.Transfer) {
		if err := trusted.Stage(ctx, nat, tr, "main"); err != nil {
			t.Fatal(err)
		}
	}, gitop.Request{Op: gitop.OpPush, Branch: "main"})
	// No path leads to the broker: the runtime directory holds no
	// socket, and only the port forwarder holds the control socket.
	filepath.WalkDir(p.RuntimeBase, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Type()&fs.ModeSocket != 0 {
			t.Errorf("socket in the runtime directory: %s", path)
		}
		return nil
	})
	holders := controlHolders(t, os.Getpid())
	if len(holders) != 1 || !strings.Contains(holders[0], "__shim") {
		t.Fatalf("the broker's control socket is held by %q, want the port forwarder alone", holders)
	}
	if r.Moved.New != ours {
		t.Fatalf("upload: %+v", r.Moved)
	}
	// The courier's session says it is Trusted Mode's, signed in for the
	// session (D-071, 18.4).
	live, _ := runtimedir.List(p.RuntimeBase)
	trustedSeen := false
	for _, id := range live {
		if m, err := runtimedir.ReadMeta(p.RuntimeBase, id); err == nil && m.Workspace == "octo/courier" {
			trustedSeen = m.ModeName() == runtimedir.ModeTrusted && m.SignIn == "session"
		}
	}
	if !trustedSeen {
		t.Fatal("the courier's session.json does not say Trusted Mode, sign-in for the session")
	}
	if err := trusted.Collect(ctx, nat, tr, false); err != nil {
		t.Fatal(err)
	}
	tr.Remove()
	if got := gh.git(bare, "rev-parse", "main"); got != ours {
		t.Fatalf("GitHub main %s, want %s", got, ours)
	}

	// Idle, then someone else uploads; the same sign-in fetches it.
	time.Sleep(2 * time.Second)
	other := t.TempDir()
	gh.git(other, "clone", "-q", bare, ".")
	os.WriteFile(filepath.Join(other, "theirs.txt"), []byte("theirs\n"), 0o644)
	gh.git(other, "add", "theirs.txt")
	gh.git(other, "commit", "-q", "-m", "theirs")
	gh.git(other, "push", "-q", "origin", "main")
	theirs := gh.git(other, "rev-parse", "HEAD")
	_, tr = ask(func(tr *trusted.Transfer) {
		if err := trusted.SeedRemotes(ctx, nat, tr); err != nil {
			t.Fatal(err)
		}
	}, gitop.Request{Op: gitop.OpFetch})
	if err := trusted.Collect(ctx, nat, tr, true); err != nil {
		t.Fatal(err)
	}
	tr.Remove()
	if got := hostGitIn(t, nat, "rev-parse", "origin/main"); got != theirs {
		t.Fatalf("native origin/main %s, want %s", got, theirs)
	}
	select {
	case e := <-done:
		t.Fatalf("the courier's session ended early: %d %v\n%s", e.code, e.err, msgs)
	default:
	}

	c.Close()
	select {
	case e := <-done:
		if e.err != nil || e.code != 0 {
			t.Fatalf("courier session: %d %v\n%s", e.code, e.err, msgs)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the courier's session did not end after Close")
	}
	if _, err := c.Do("t9", []byte(`{}`)); err == nil {
		t.Fatal("a request after Close")
	}
	out := msgs.String()
	if strings.Contains(out, fakeToken) {
		t.Fatal("the credential is in the session's messages or log")
	}
	if k := strings.Count(out, "signed in to GitHub"); k != 1 {
		t.Fatalf("signed in %d times, want once\n%s", k, out)
	}
	if !strings.Contains(out, "cleanup: wipe GitHub credential: done") {
		t.Fatalf("credential not wiped\n%s", out)
	}
	grepTree(t, marks, fakeToken)
	grepTree(t, filepath.Join(nat, ".git"), fakeToken)
	hostGitIn(t, nat, "fsck", "--strict", "--no-progress")
}

// TestTrustedCourierCrash kills a supervisor that holds a signed-in
// courier and checks that nothing it started outlives it, that the next
// sweep removes its runtime state and says what GitHub still accepts,
// and that the crash left the credential in no file (D-080, D-081).
// The supervisor is this test binary run again as a child.
func TestTrustedCourierCrash(t *testing.T) {
	onlyBwrap(t, "the courier needs a backend that passes the broker's descriptor (D-078 b)")
	if os.Getenv("GITBOX_CRASH_CHILD") != "" {
		crashChild(t)
		return
	}
	var dumpable error
	pid, kids, tmp := crashSupervisor(t, "^TestTrustedCourierCrash$", func(kids []proc) bool {
		dumpable = notDumpable(kids[0].ppid())
		return true
	})
	if dumpable != nil {
		t.Fatal(dumpable)
	}
	if !isContainer() {
		var sandbox bool
		for _, k := range kids {
			if k.comm == "bwrap" {
				sandbox = true
			}
		}
		if !sandbox {
			t.Fatalf("no sandbox among the supervisor's processes: %+v", kids)
		}
	}
	found := sweepCrashed(t, pid)
	c := found.Meta.Credential
	if c == nil || c.Kind != "github-app" || c.Expires.IsZero() {
		t.Fatalf("credential record %+v, want the app's kind and the expiry GitHub reported", c)
	}
	advice := session.CrashAdvice(found, time.Now())
	for _, w := range []string{"nothing withdrew it from GitHub", "GitHub accepts it until", "settings/apps/authorizations"} {
		if !strings.Contains(advice, w) {
			t.Errorf("advice %q lacks %q", advice, w)
		}
	}
	grepTree(t, tmp, fakeToken)
}

// TestCrashKillsDetachedProcesses kills the supervisor of a session
// whose command left a process running in the background, detached
// from the command, and checks that it ends too: every process of the
// sandbox is in its process namespace, which ends with the sandbox.
func TestCrashKillsDetachedProcesses(t *testing.T) {
	if os.Getenv("GITBOX_CRASH_CHILD") != "" {
		ctx := context.Background()
		p, msgs, _, _ := sessionParamsGH(t, "", "sh", "-c", "(setsid sleep 600 &); exec sleep 601")
		if err := os.WriteFile(os.Getenv("GITBOX_CRASH_CHILD"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		code, err := session.Run(ctx, p)
		t.Fatalf("session ended: %d %v\n%s", code, err, msgs)
	}
	pid, kids, _ := crashSupervisor(t, "^TestCrashKillsDetachedProcesses$", func(kids []proc) bool {
		if isContainer() {
			return runningContainer()
		}
		n := 0
		for _, k := range kids {
			if k.comm == "sleep" {
				n++
			}
		}
		return n == 2
	})
	if isContainer() {
		sweepCrashed(t, pid)
		return
	}
	ns := map[string]bool{}
	for _, k := range kids {
		if l, err := os.Readlink(fmt.Sprintf("/proc/%d/ns/pid", k.pid)); err == nil {
			ns[l] = true
		}
	}
	t.Logf("process namespaces seen: %d", len(ns))
	sweepCrashed(t, pid)
}

// controlHolders lists the command lines of the processes below pid
// that hold an inherited SOCK_SEQPACKET socket, which in a courier
// session is only the broker's control socket. A process whose
// descriptors cannot be read is listed with "unreadable".
func controlHolders(t *testing.T, pid int) []string {
	t.Helper()
	var out []string
	seq := seqpackets(t)
	for _, k := range descendants(t, pid) {
		cmd, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", k.pid))
		name := strings.ReplaceAll(strings.TrimRight(string(cmd), "\x00"), "\x00", " ")
		dir := fmt.Sprintf("/proc/%d/fd", k.pid)
		ents, err := os.ReadDir(dir)
		if err != nil {
			if k.comm == "bwrap" || !alive(k) {
				continue // bwrap passes the descriptor on; an ended process holds nothing
			}
			out = append(out, "unreadable: "+k.comm+" "+name)
			continue
		}
		for _, e := range ents {
			if fd, err := strconv.Atoi(e.Name()); err != nil || fd < 3 {
				continue
			}
			l, _ := os.Readlink(filepath.Join(dir, e.Name()))
			ino, ok := strings.CutPrefix(l, "socket:[")
			if ok && seq[strings.TrimSuffix(ino, "]")] {
				out = append(out, name)
				break
			}
		}
	}
	return out
}

// seqpackets lists the inodes of SOCK_SEQPACKET unix sockets of this
// network namespace, where the supervisor made the control socket.
func seqpackets(t *testing.T) map[string]bool {
	t.Helper()
	b, err := os.ReadFile("/proc/self/net/unix")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n")[1:] {
		// Num RefCount Protocol Flags Type St Inode [Path]
		if f := strings.Fields(l); len(f) >= 7 && f[4] == "0005" {
			out[f[6]] = true
		}
	}
	return out
}

// runningContainer is true once a Gitbox session's container runs and
// its command has had time to start the background process.
func runningContainer() bool {
	out, err := exec.Command(backendKind(), "ps", "--filter", "label=io.gitbox.session", "--format", "{{.Names}}").Output()
	if err != nil || strings.TrimSpace(string(out)) == "" {
		return false
	}
	time.Sleep(2 * time.Second)
	return true
}

// sweepCrashed runs the sweep a later start runs, with the container
// removers, and checks that it removed the state, and for a container
// backend the container, of the session whose supervisor was pid.
func sweepCrashed(t *testing.T, pid int) runtimedir.Stale {
	t.Helper()
	base, _, err := runtimedir.Base()
	if err != nil {
		t.Fatal(err)
	}
	stale, err := session.SweepStale(base, cli.StaleRemovers())
	if err != nil {
		t.Fatal(err)
	}
	var found *runtimedir.Stale
	for i, st := range stale {
		if st.Meta != nil && st.Meta.SupervisorPID == pid {
			found = &stale[i]
		}
	}
	if found == nil {
		t.Fatalf("the sweep did not find the crashed session: %+v", stale)
	}
	if found.Err != nil {
		t.Fatalf("the crashed session's state was not removed: %v", found.Err)
	}
	if _, err := os.Stat(found.Path); !os.IsNotExist(err) {
		t.Fatalf("%s is still there: %v", found.Path, err)
	}
	if isContainer() {
		out, err := exec.Command(backendKind(), "ps", "--all", "--filter", "name=gitbox-"+found.ID, "--format", "{{.Names}}").Output()
		if err != nil {
			t.Fatal(err)
		}
		if s := strings.TrimSpace(string(out)); s != "" {
			t.Fatalf("container left after the sweep: %s", s)
		}
	}
	return *found
}

// crashSupervisor runs the named test again as a child supervisor,
// waits until it is ready and ready(its processes) holds, kills it with
// SIGKILL and checks that every process it started has ended. It
// returns the child's pid, the processes seen and the child's TMPDIR.
func crashSupervisor(t *testing.T, run string, ready func([]proc) bool) (int, []proc, string) {
	t.Helper()
	tmp := t.TempDir()
	flag := filepath.Join(tmp, "ready")
	cmd := exec.Command(os.Args[0], "-test.run="+run, "-test.count=1")
	cmd.Env = append(os.Environ(), "GITBOX_CRASH_CHILD="+flag, "TMPDIR="+tmp)
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	var kids []proc
	for deadline := time.Now().Add(120 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		select {
		case <-exited:
			t.Fatalf("the supervisor ended before it was ready:\n%s", out.String())
		default:
		}
		if _, err := os.Stat(flag); err == nil {
			if kids = descendants(t, cmd.Process.Pid); len(kids) > 0 && ready(kids) {
				break
			}
		}
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			<-exited
			t.Fatalf("the supervisor was not ready: %+v\n%s", kids, out.String())
		}
	}
	cmd.Process.Kill()
	<-exited
	var left []proc
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		left = left[:0]
		for _, k := range kids {
			if alive(k) {
				s, _ := readStat(k.pid)
				left = append(left, s.proc)
			}
		}
		if len(left) == 0 {
			return cmd.Process.Pid, kids, tmp
		}
	}
	t.Fatalf("processes outlived the killed supervisor: %+v", left)
	return 0, nil, ""
}

// crashChild signs in a courier, proves it answers, says so through
// the file named by GITBOX_CRASH_CHILD and waits to be killed.
func crashChild(t *testing.T) {
	ctx := context.Background()
	p, msgs, _, gh := sessionParamsGH(t, "octo/crash")
	p.SignIn = gh.flow(t)
	root := t.TempDir()
	nat := filepath.Join(root, "native")
	hostGitIn(t, root, "clone", "-q", filepath.Join(gh.projects, "octo/crash.git"), nat)
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	objects, format, err := trusted.ObjectsOf(ctx, nat)
	if err != nil {
		t.Fatal(err)
	}
	area := filepath.Join(root, "area")
	if err := os.Mkdir(area, 0o700); err != nil {
		t.Fatal(err)
	}
	c, err := session.NewCourier(area, objects)
	if err != nil {
		t.Fatal(err)
	}
	p.Courier = c
	go session.Run(ctx, p)
	tr, err := trusted.NewTransfer(filepath.Join(area, "t1"), objects, format)
	if err != nil {
		t.Fatal(err)
	}
	if err := trusted.SeedRemotes(ctx, nat, tr); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(gitop.Request{Version: gitop.Version, Op: gitop.OpFetch})
	if _, err := c.Do("t1", b); err != nil {
		t.Fatalf("fetch: %v\n%s", err, msgs)
	}
	if err := os.WriteFile(os.Getenv("GITBOX_CRASH_CHILD"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {}
}

type proc struct {
	pid   int
	comm  string
	start string
	state string
}

// descendants lists every process below pid, read from /proc.
func descendants(t *testing.T, pid int) []proc {
	t.Helper()
	ents, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	children := map[int][]proc{}
	for _, e := range ents {
		n, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		pp, ok := readStat(n)
		if !ok {
			continue
		}
		children[pp.ppid] = append(children[pp.ppid], pp.proc)
	}
	var out []proc
	queue := []int{pid}
	for len(queue) > 0 {
		for _, c := range children[queue[0]] {
			out = append(out, c)
			queue = append(queue, c.pid)
		}
		queue = queue[1:]
	}
	return out
}

type statLine struct {
	proc
	ppid int
}

// readStat reads a process's name, parent and start time; the start
// time tells a reused pid from the process that was seen.
func readStat(pid int) (statLine, bool) {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return statLine{}, false
	}
	s := string(b)
	open, close := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || close < open {
		return statLine{}, false
	}
	f := strings.Fields(s[close+1:])
	if len(f) < 20 {
		return statLine{}, false
	}
	ppid, err := strconv.Atoi(f[1])
	if err != nil {
		return statLine{}, false
	}
	return statLine{proc{pid, s[open+1 : close], f[19], f[0]}, ppid}, true
}

// ppid is the parent of p, or -1.
func (p proc) ppid() int {
	s, ok := readStat(p.pid)
	if !ok {
		return -1
	}
	return s.ppid
}

// notDumpable checks that the signed-in supervisor pid cannot be read
// by another process of the same user and writes no core dump: its
// memory and environment are closed to us, and its core limit is 0.
func notDumpable(pid int) error {
	for _, f := range []string{"environ", "mem"} {
		if _, err := os.ReadFile(fmt.Sprintf("/proc/%d/%s", pid, f)); !errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("reading the supervisor's /proc/%d/%s: %v, want permission denied", pid, f, err)
		}
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/limits", pid))
	if err != nil {
		return err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "Max core file size") {
			if f := strings.Fields(l); len(f) < 6 || f[4] != "0" || f[5] != "0" {
				return fmt.Errorf("supervisor core limit: %q", l)
			}
			return nil
		}
	}
	return errors.New("no core limit in /proc/limits")
}

// alive is true while p runs; a zombie has ended and waits only for
// its new parent to collect it.
func alive(p proc) bool {
	s, ok := readStat(p.pid)
	return ok && s.start == p.start && s.state != "Z" && s.state != "X"
}

// TestCourierRefusedOnContainers checks that a container backend, which
// cannot pass the broker's descriptor, refuses the courier and says
// that each fetch and upload signs in on its own there (D-078 b, D-079).
func TestCourierRefusedOnContainers(t *testing.T) {
	if !isContainer() {
		t.Skip("bwrap runs the courier (TestTrustedCourier)")
	}
	p, msgs, _, gh := sessionParamsGH(t, "octo/refused")
	p.SignIn = gh.flow(t)
	root := t.TempDir()
	area := filepath.Join(root, "area")
	objects := filepath.Join(root, "objects")
	for _, d := range []string{area, objects} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	c, err := session.NewCourier(area, objects)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	p.Courier = c
	_, err = session.Run(context.Background(), p)
	if !errors.Is(err, backend.ErrNoDescriptorPassing) || !strings.Contains(err.Error(), "signs in on its own") {
		t.Fatalf("got %v\n%s", err, msgs)
	}
	if strings.Contains(msgs.String(), fakeToken) {
		t.Fatal("the credential is in the messages")
	}
}
