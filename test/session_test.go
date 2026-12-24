//go:build !windows && integration

package test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/logx"
	"github.com/nishant-dd-24/gitbox/internal/pty"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/sysfilter"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

func sessionParams(t *testing.T, repo string, cmd ...string) (session.Params, *bytes.Buffer, string) {
	p, msgs, out, _ := sessionParamsGH(t, repo, cmd...)
	return p, msgs, out
}

// sessionParamsGH also returns the fake GitHub that serves repo (a public
// repository with one commit), or nil for the default workspace.
func sessionParamsGH(t *testing.T, repo string, cmd ...string) (session.Params, *bytes.Buffer, string, *fakeGitHub) {
	e := setup(t)
	base, _, err := runtimedir.Base()
	if err != nil {
		t.Skip("no memory-backed runtime directory: ", err)
	}
	cfg := config.Default()
	cfg.WorkspaceRoot = filepath.Join(filepath.Dir(e.ws), "gitbox", "workspaces")
	cfg.Limits.TmpfsMiB = 16
	out, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { out.Close() })
	devnull, _ := os.Open(os.DevNull)
	t.Cleanup(func() { devnull.Close() })
	msgs := &bytes.Buffer{}
	p := session.Params{
		Backend: testBackend(t, e), Config: cfg, Repo: repo, Command: cmd,
		RuntimeBase: base, Stdin: devnull, Stdout: out, Stderr: msgs,
		Log: logx.New(msgs, logx.LevelDebug),
	}
	syncLimits(&p)
	var gh *fakeGitHub
	if repo != "" {
		gh = newFakeGitHub(t)
		gh.addRepo(repo, false)
		p.GitHubURL = gh.srv.URL
	}
	return p, msgs, out.Name(), gh
}

func TestSessionLifecycle(t *testing.T) {
	p, msgs, outPath := sessionParams(t, "octo/hello", "/bin/sh", "-c", "echo $GITBOX_SESSION; echo data > /workspace/kept; echo tmp > /tmp/gone")
	before, _ := runtimedir.List(p.RuntimeBase)
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s", code, err, msgs)
	}
	for _, want := range []string{"PREPARING -> VERIFYING", "VERIFYING -> RUNNING", "CLEANING -> DESTROYED (cleanup verified)"} {
		if !strings.Contains(msgs.String(), want) {
			t.Errorf("missing transition %q in\n%s", want, msgs)
		}
	}
	out, _ := os.ReadFile(outPath)
	id := strings.TrimSpace(string(out))
	if !runtimedir.ValidSessionID(id) {
		t.Fatalf("session id %q", id)
	}
	// Runtime directory removed; nothing new left behind.
	if _, err := os.Stat(filepath.Join(p.RuntimeBase, id)); !os.IsNotExist(err) {
		t.Fatalf("runtime dir survived: %v", err)
	}
	after, _ := runtimedir.List(p.RuntimeBase)
	if len(after) != len(before) {
		t.Fatalf("runtime entries before %v after %v", before, after)
	}
	// Workspace persists; the sandbox's /tmp does not exist on the host.
	m, _ := workspace.NewManager(p.Config.WorkspaceRoot)
	if b, err := os.ReadFile(filepath.Join(m.Root, "hello", "kept")); err != nil || string(b) != "data\n" {
		t.Fatalf("workspace data: %q %v", b, err)
	}
	// The workspace lock was released.
	wid, _ := workspace.ParseID("octo/hello")
	rel, err := m.Lock(wid)
	if err != nil {
		t.Fatal("lock not released:", err)
	}
	rel()
	// A second session sees the same workspace.
	p.Command = []string{"/bin/cat", "/workspace/kept"}
	if code, err := session.Run(context.Background(), p); err != nil || code != 0 {
		t.Fatalf("second session: %d %v\n%s", code, err, msgs)
	}
}

func TestSessionRefusesBusyWorkspace(t *testing.T) {
	p, _, _ := sessionParams(t, "octo/busy", "/bin/true")
	m, _ := workspace.NewManager(p.Config.WorkspaceRoot)
	os.MkdirAll(filepath.Dir(m.Root), 0o700)
	wid, _ := workspace.ParseID("octo/busy")
	rel, err := m.Lock(wid)
	if err != nil {
		t.Fatal(err)
	}
	defer rel()
	if _, err := session.Run(context.Background(), p); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("busy workspace not refused: %v", err)
	}
}

// A descriptor that Gitbox inherited without close-on-exec (from a shell,
// terminal or CI runner) must never reach the sandbox; the session starts
// and the verification sees only its own descriptors.
func TestInheritedDescriptorNeverReachesSandbox(t *testing.T) {
	leak, err := os.Open("/etc/hostname")
	if err != nil {
		t.Skip(err)
	}
	defer leak.Close()
	if _, _, e := syscall.Syscall(syscall.SYS_FCNTL, leak.Fd(), syscall.F_SETFD, 0); e != 0 {
		t.Fatal(e)
	}
	p, msgs, _ := sessionParams(t, "", "/bin/true")
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s", code, err, msgs)
	}
}

// --allow-debugging (D-038): the sandbox installs the filter that lets
// ptrace through, and the verification accepts it only because the
// session asked for it (the filter's hash is compared).
func TestSessionAllowDebugging(t *testing.T) {
	p, msgs, _ := sessionParams(t, "", "/bin/true")
	p.AllowDebugging = true
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s", code, err, msgs)
	}
	hash, err := sysfilter.Hash(sysfilter.Options{Debugging: true})
	if err != nil {
		t.Skip(err)
	}
	for _, want := range []string{"system call filter " + hash[:12], "debugging allowed", "debugging is allowed in this session"} {
		if !strings.Contains(msgs.String(), want) {
			t.Errorf("missing %q in\n%s", want, msgs)
		}
	}
}

// Install scripts (D-044): off, the session sets the variables npm, pnpm
// and Yarn read and says so; on by flag, it sets none and says that too.
func TestSessionInstallScripts(t *testing.T) {
	show := "/bin/sh"
	script := "echo npm=${npm_config_ignore_scripts-unset} yarn1=${YARN_IGNORE_SCRIPTS-unset} yarn=${YARN_ENABLE_SCRIPTS-unset}"
	for _, c := range []struct {
		on, flag bool
		want     string
		notice   string
	}{
		{false, false, "npm=true yarn1=true yarn=false", "install scripts are off in this session (the strict profile)"},
		{true, true, "npm=unset yarn1=unset yarn=unset", "install scripts are on in this session (--install-scripts)"},
	} {
		p, msgs, outPath := sessionParams(t, "", show, "-c", script)
		p.InstallScripts, p.InstallScriptsByFlag = c.on, c.flag
		code, err := session.Run(context.Background(), p)
		if err != nil || code != 0 {
			t.Fatalf("code %d err %v\n%s", code, err, msgs)
		}
		out, _ := os.ReadFile(outPath)
		if got := strings.TrimSpace(string(out)); got != c.want {
			t.Errorf("on=%v: inside the sandbox %q, want %q", c.on, got, c.want)
		}
		if !strings.Contains(msgs.String(), c.notice) {
			t.Errorf("on=%v: missing %q in\n%s", c.on, c.notice, msgs)
		}
	}
}

// PLAN 13.10: with install scripts off, a package's message that its
// install step never ran is explained after the session; with them on,
// nothing is added.
func TestSessionInstallScriptsExplained(t *testing.T) {
	script := "echo 'Error: Could not locate the bindings file. Tried:' >&2; exit 1"
	for _, on := range []bool{false, true} {
		p, msgs, _ := sessionParams(t, "", "/bin/sh", "-c", script)
		p.InstallScripts = on
		if code, err := session.Run(context.Background(), p); err != nil || code != 1 {
			t.Fatalf("code %d err %v\n%s", code, err, msgs)
		}
		got := strings.Contains(msgs.String(), "looked like it needed its install script")
		if got == on {
			t.Errorf("scripts on=%v: explained %v\n%s", on, got, msgs)
		}
	}

	// In a terminal the message comes through the session's pty, which
	// the supervisor relays: it is seen there too.
	master, slave, err := pty.Open()
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	defer master.Close()
	var term syncBuffer
	done := make(chan struct{})
	go func() { io.Copy(&term, master); close(done) }()
	p, msgs, _ := sessionParams(t, "", "/bin/sh", "-c", "printf '\\033[31mError: Cannot find module ../build/Release/addon\\033[0m\\n'")
	p.Stdin, p.Stdout = slave, slave
	if code, err := session.Run(context.Background(), p); err != nil || code != 0 {
		t.Fatalf("in a terminal: code %d err %v\n%s", code, err, msgs)
	}
	slave.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	if !strings.Contains(term.String(), "Cannot find module") || !strings.Contains(msgs.String(), "looked like it needed its install script") {
		t.Errorf("not explained in a terminal\nterminal: %q\nmessages: %s", term.String(), msgs)
	}
}

// syncLimits copies the configured limits into Params.Limits for a
// backend that applies its own (a container engine); call it again after
// changing p.Config.Limits, or the engine enforces the old values.
func syncLimits(p *session.Params) {
	if !isContainer() {
		return
	}
	l := p.Config.Limits
	p.Limits = backend.Limits{MemoryMiB: l.MemoryMiB, CPUs: l.CPUs, Pids: l.Pids}
}

// D-050: a command that is not there exits 127 and one that cannot be
// run exits 126, as in a shell, so a script can tell them from Gitbox's
// own failures (125).
func TestSessionCommandNotRunnable(t *testing.T) {
	for _, c := range []struct {
		cmd  string
		want int
	}{
		{"/no/such/command", 127},
		{"no-such-command-gitbox", 127},
		{"/etc/hostname", 126},
	} {
		p, msgs, _ := sessionParams(t, "", c.cmd)
		code, err := session.Run(context.Background(), p)
		if err != nil || code != c.want {
			t.Errorf("%s: code %d err %v, want %d\n%s", c.cmd, code, err, c.want, msgs)
		}
	}
}
