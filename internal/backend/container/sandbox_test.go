//go:build !windows

package container

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/sandboxinit"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

const fakeEngineEnv = "GITBOX_TEST_FAKE_ENGINE"

// TestMain lets the test binary act as a container engine client. It
// does not isolate anything: it plays `__init` on the host, so every
// namespace check must fail while the plumbing around it is exercised.
func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeEngineEnv); mode != "" {
		os.Exit(fakeEngine(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

func fakeEngine(mode string, args []string) int {
	if mode == "exit" {
		return 125
	}
	var ctl string
	for i, a := range args {
		if a == "--volume" && i+1 < len(args) && strings.HasSuffix(args[i+1], ":"+ControlDir+":ro") {
			ctl = strings.TrimSuffix(args[i+1], ":"+ControlDir+":ro")
		}
	}
	if ctl == "" {
		return 126
	}
	dial := func(n string) net.Conn {
		c, err := net.Dial("unix", filepath.Join(ctl, n))
		if err != nil {
			os.Exit(127)
		}
		return c
	}
	report, proceed := dial(sandboxinit.ReportSocket), dial(sandboxinit.ProceedSocket)
	rep := verify.Report{Namespaces: map[string]string{}}
	for _, k := range verify.NamespaceKinds {
		rep.Namespaces[k], _ = os.Readlink("/proc/self/ns/" + k)
	}
	_ = json.NewEncoder(report).Encode(rep)
	report.Close()
	b := make([]byte, 1)
	if n, _ := proceed.Read(b); n == 1 && b[0] == sandboxinit.Proceed {
		return 7
	}
	time.Sleep(30 * time.Second) // stays until killed
	return 1
}

// fakeRunner answers inspect with the test process's pid (the parent of
// the fake engine, so it plays the container init), records kills and
// lists no containers.
type fakeRunner struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeRunner) run(_ context.Context, _ string, args ...string) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, strings.Join(args, " "))
	f.mu.Unlock()
	switch args[0] {
	case "container":
		return []byte(strconv.Itoa(os.Getpid()) + "\n"), nil
	case "kill", "ps":
		return nil, nil
	}
	return nil, errors.New("unexpected " + args[0])
}

func (f *fakeRunner) called(prefix string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func startFake(t *testing.T, mode string, f *fakeRunner) *Sandbox {
	t.Helper()
	t.Setenv(fakeEngineEnv, mode)
	spec := testSpec(t, Docker)
	spec.Control, spec.EnvFile = "", ""
	run := t.TempDir()
	if err := os.Chmod(run, 0o700); err != nil {
		t.Fatal(err)
	}
	sb, err := Start(context.Background(), StartConfig{
		Engine: os.Args[0], Run: f.run, Spec: spec, RunDir: run,
		Env: map[string]string{"HOME": "/home/gitbox"}, NoFile: 1024, RootAs: -1,
		ReportTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(run, "env.json"))
	if err != nil || string(b) != `{"HOME":"/home/gitbox"}` {
		t.Fatalf("environment file %q %v", b, err)
	}
	return sb
}

// A host process that answers the protocol is tied to the "container"
// correctly but fails every isolation check; the sandbox is killed and
// the command never starts.
func TestVerifyRefusesHostProcess(t *testing.T) {
	f := &fakeRunner{}
	sb := startFake(t, "host", f)
	findings, err := sb.Verify()
	if !errors.Is(err, ErrVerification) {
		t.Fatalf("err %v", err)
	}
	byName := map[string]verify.Finding{}
	for _, x := range findings {
		byName[x.Check] = x
	}
	if !byName["container-tie"].OK {
		t.Errorf("tie: %+v", byName["container-tie"])
	}
	if byName["ns-mnt"].OK || byName["ns-pid"].OK {
		t.Errorf("host namespaces accepted: %+v", findings)
	}
	if !f.called("kill --signal KILL gitbox-abc") {
		t.Errorf("container not killed: %q", f.calls)
	}
	if code, _ := sb.Wait(); code == 7 {
		t.Fatal("command started after a failed verification")
	}
	if err := sb.VerifyGone(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if err := sb.Proceed(); err == nil {
		t.Fatal("proceeded unverified")
	}
	// The control sockets are gone once accepted.
	if _, err := os.Stat(filepath.Join(sb.cfg.Spec.Control, sandboxinit.ReportSocket)); !os.IsNotExist(err) {
		t.Errorf("report socket left behind: %v", err)
	}
}

func TestVerifyEngineExitsEarly(t *testing.T) {
	f := &fakeRunner{}
	sb := startFake(t, "exit", f)
	start := time.Now()
	_, err := sb.Verify()
	if err == nil || !strings.Contains(err.Error(), "exited before the sandbox reported") {
		t.Fatalf("err %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("waited for the report timeout instead of noticing the exit")
	}
	if code, _ := sb.Wait(); code != 125 {
		t.Fatalf("exit %d", code)
	}
}

func TestStartRejectsUnboundForward(t *testing.T) {
	spec := testSpec(t, Docker)
	_, err := Start(context.Background(), StartConfig{
		Engine: "/bin/false", Spec: spec, RunDir: t.TempDir(),
		Env: map[string]string{"A": "b"}, Forward: []string{"127.0.0.1:1=/run/gitbox/nope.sock"},
	})
	if err == nil {
		t.Fatal("accepted")
	}
}
