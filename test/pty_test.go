//go:build !windows && integration

package test

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/pty"
)

// ptyStep waits until the terminal has shown waitFor (if set), then types
// send. Typing ahead of the program is unreliable on a real terminal: a
// ^C flushes the input queue, so a scripted session waits for prompts.
type ptyStep struct{ waitFor, send string }

// syncBuffer collects terminal output for concurrent inspection.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// runPTY runs a command on a sandbox-allocated terminal, drives it with
// steps and returns what the terminal showed.
func runPTY(t *testing.T, s bwrap.Spec, steps ...ptyStep) (string, int) {
	t.Helper()
	devnull, _ := os.Open(os.DevNull)
	defer devnull.Close()
	errOut, _ := os.CreateTemp(t.TempDir(), "err")
	defer errOut.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sb, err := bwrap.Start(ctx, bwrap.StartConfig{Bwrap: setupBwrap(t), Spec: s, NoFile: 256, PTY: true,
		Stdin: devnull, Stdout: errOut, Stderr: errOut})
	if err != nil {
		t.Fatal(err)
	}
	if f, err := sb.Verify(); err != nil {
		t.Fatalf("%v\n%s", err, bwrap.Describe(f))
	}
	if err := sb.Proceed(); err != nil {
		t.Fatal(err)
	}
	master, err := sb.ReceivePTY(10 * time.Second)
	if err != nil {
		b, _ := os.ReadFile(errOut.Name())
		t.Fatalf("receive pty: %v %s", err, b)
	}
	defer master.Close()
	if err := pty.SetSize(master.Fd(), pty.Size{Rows: 40, Cols: 132}); err != nil {
		t.Fatal(err)
	}
	if err := sb.PTYReady(); err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	done := make(chan struct{})
	go func() { io.Copy(&out, master); close(done) }() // ends with EIO when the sandbox is gone
	for _, st := range steps {
		deadline := time.Now().Add(10 * time.Second)
		for st.waitFor != "" && !strings.Contains(out.String(), st.waitFor) {
			if time.Now().After(deadline) {
				sb.Kill()
				t.Fatalf("terminal never showed %q:\n%s", st.waitFor, out.String())
			}
			time.Sleep(10 * time.Millisecond)
		}
		master.Write([]byte(st.send))
	}
	code, err := sb.Wait()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("terminal output did not end after the sandbox exited")
	}
	sb.Kill()
	if err := sb.VerifyGone(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if code != 0 {
		b, _ := os.ReadFile(errOut.Name())
		t.Logf("bwrap/init messages: %s", b)
	}
	return strings.ReplaceAll(out.String(), "\r\n", "\n"), code
}

func TestSandboxTerminalIsFreshPTY(t *testing.T) {
	e := setup(t)
	out, code := runPTY(t, spec(t, e, "/bin/sh", "-c",
		"tty; stty size; test -t 0 && test -t 1 && test -t 2 && echo all-tty; ls /proc/self/fd | tr '\\n' ' '; echo; ps -o tty=,stat= -p $$"))
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 5 {
		t.Fatalf("output:\n%s", out)
	}
	if lines[0] != "/dev/pts/0" {
		t.Errorf("terminal %q, want the sandbox's own /dev/pts/0", lines[0])
	}
	if lines[1] != "40 132" {
		t.Errorf("window size %q", lines[1])
	}
	if lines[2] != "all-tty" {
		t.Errorf("stdio not all on the terminal: %q", lines[2])
	}
	if strings.TrimSpace(lines[3]) != "0 1 2 3" { // 3 is ls's own directory handle
		t.Errorf("descriptors: %q", lines[3])
	}
	if f := strings.Fields(lines[4]); len(f) < 2 || f[0] != "pts/0" || !strings.Contains(f[1], "s") {
		t.Errorf("shell is not a session leader on its own terminal: %q", lines[4])
	}
}

func TestSandboxTerminalInputAndCtrlC(t *testing.T) {
	e := setup(t)
	// ^C must reach the sandboxed foreground job through the pty's line
	// discipline (SIGINT), not kill the session.
	out, code := runPTY(t, spec(t, e, "/bin/bash", "--norc", "-i"),
		ptyStep{"$ ", "trap 'echo got-sigint' INT; echo sleep-start; sleep 30\n"},
		ptyStep{"sleep-start\r\n", "\x03"},
		ptyStep{"got-sigint", "read x; echo you-typed-$x\n"},
		ptyStep{"echo you-typed-$x\r\n", "hello\n"},
		ptyStep{"you-typed-hello", "exit 5\n"})
	if code != 5 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	for _, want := range []string{"got-sigint", "you-typed-hello"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
