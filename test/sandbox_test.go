//go:build !windows && integration

// Integration tests run real sandboxes. They need bubblewrap, a static
// gitbox binary in $GITBOX_BIN (make integration builds it) and must run
// as an unprivileged user.
package test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/sandboxfs"
)

type env struct {
	bwrap, self, rt, ws string
}

func setup(t *testing.T) env {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("integration tests must run as an unprivileged user")
	}
	self := os.Getenv("GITBOX_BIN")
	if self == "" {
		t.Skip("GITBOX_BIN not set (use make integration)")
	}
	bw, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("bubblewrap not installed")
	}
	base := t.TempDir()
	os.Chmod(base, 0o700)
	e := env{bwrap: bw, self: self, rt: filepath.Join(base, "rt"), ws: filepath.Join(base, "ws")}
	os.Mkdir(e.rt, 0o700)
	os.Mkdir(e.ws, 0o700)
	return e
}

func spec(t *testing.T, e env, cmd ...string) bwrap.Spec {
	onlyBwrap(t, "drives the bwrap package directly; the session tests cover every backend")
	t.Helper()
	etc, err := sandboxfs.WriteEtc(filepath.Join(e.rt, "etc"), os.Getuid(), os.Getgid(), sandboxfs.ShellFor("/usr"))
	if err != nil {
		t.Fatal(err)
	}
	return bwrap.Spec{
		Self: e.self, Workspace: e.ws, Etc: etc, TmpfsBytes: 16 << 20,
		Env:     bwrap.SandboxEnv("0123456789abcdef", "/bin/sh", "xterm", nil),
		Command: cmd,
	}
}

// run starts, verifies and runs a sandbox, returning combined output.
func run(t *testing.T, s bwrap.Spec) (string, int) {
	t.Helper()
	out, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	devnull, _ := os.Open(os.DevNull)
	defer devnull.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	sb, err := bwrap.Start(ctx, bwrap.StartConfig{Bwrap: setupBwrap(t), Spec: s, NoFile: 256, Stdin: devnull, Stdout: out, Stderr: out})
	if err != nil {
		t.Fatal(err)
	}
	f, err := sb.Verify()
	if err != nil {
		b, _ := os.ReadFile(out.Name())
		t.Fatalf("verify: %v\n%s\nbwrap output: %s", err, bwrap.Describe(f), b)
	}
	if err := sb.Proceed(); err != nil {
		t.Fatal(err)
	}
	code, err := sb.Wait()
	if err != nil {
		t.Fatal(err)
	}
	sb.Kill()
	if err := sb.VerifyGone(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out.Name())
	return string(b), code
}

func setupBwrap(t *testing.T) string {
	p, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("bubblewrap not installed")
	}
	return p
}

func TestSandboxRunsCommandAfterVerification(t *testing.T) {
	e := setup(t)
	out, code := run(t, spec(t, e, "/bin/sh", "-c", "echo hello >/workspace/proof; id -un; pwd; ulimit -n; ulimit -Hn"))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if got := strings.Fields(out); strings.Join(got, " ") != "gitbox /workspace 256 256" {
		t.Fatalf("output %q", out)
	}
	if b, _ := os.ReadFile(filepath.Join(e.ws, "proof")); string(b) != "hello\n" {
		t.Fatal("workspace write did not persist")
	}
}

func TestSandboxExitCodePropagates(t *testing.T) {
	e := setup(t)
	if _, code := run(t, spec(t, e, "/bin/sh", "-c", "exit 7")); code != 7 {
		t.Fatalf("exit code %d", code)
	}
}

// Background and daemonised processes die with the sandbox: the PID
// namespace ends when the command exits.
func TestSandboxBackgroundProcessesDie(t *testing.T) {
	e := setup(t)
	n := strconv.Itoa(os.Getpid())
	cmd := "sleep 3001." + n + " & echo $! >/workspace/bg; setsid sleep 3002." + n + " & echo $! >/workspace/daemon; sleep 0.2; exit 0"
	_, code := run(t, spec(t, e, "/bin/sh", "-c", cmd))
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, f := range []string{"bg", "daemon"} {
		if b, err := os.ReadFile(filepath.Join(e.ws, f)); err != nil || len(strings.TrimSpace(string(b))) == 0 {
			t.Fatalf("%s process was not started: %v", f, err)
		}
	}
	out, _ := exec.Command("pgrep", "-f", "sleep 300[12]\\."+n).Output()
	if len(strings.TrimSpace(string(out))) > 0 {
		t.Fatalf("sandbox process survived: %s", out)
	}
}

// A sandbox that is not given the go-ahead never runs its command.
func TestUnverifiedSandboxNeverRunsCommand(t *testing.T) {
	e := setup(t)
	devnull, _ := os.Open(os.DevNull)
	defer devnull.Close()
	sb, err := bwrap.Start(context.Background(), bwrap.StartConfig{Bwrap: setupBwrap(t),
		Spec: spec(t, e, "/bin/sh", "-c", "touch /workspace/ran"), NoFile: 256, Stdin: devnull, Stdout: devnull, Stderr: devnull})
	if err != nil {
		t.Fatal(err)
	}
	if err := sb.Proceed(); err == nil {
		t.Fatal("Proceed before Verify succeeded")
	}
	sb.Wait()
	if err := sb.VerifyGone(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.ws, "ran")); !os.IsNotExist(err) {
		t.Fatal("command ran without verification")
	}
}
