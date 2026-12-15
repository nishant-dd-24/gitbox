package session

import (
	"bytes"
	"os"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/pty"
)

func TestSignalCause(t *testing.T) {
	for sig, want := range map[syscall.Signal]Terminated{
		syscall.SIGHUP:  {"SIGHUP", 129},
		syscall.SIGINT:  {"SIGINT", 130},
		syscall.SIGQUIT: {"SIGQUIT", 131},
		syscall.SIGTERM: {"SIGTERM", 143},
	} {
		if got := signalCause(sig); *got != want {
			t.Errorf("%v: %+v, want %+v", sig, *got, want)
		}
	}
	if terminalClosed.Code != 129 {
		t.Errorf("terminal closure code %d", terminalClosed.Code)
	}
}

func TestCRLFWriter(t *testing.T) {
	var b bytes.Buffer
	var on atomic.Bool
	w := crlfWriter{w: &b, on: &on}
	w.Write([]byte("a\nb\n"))
	on.Store(true)
	if n, err := w.Write([]byte("c\nd\n")); n != 4 || err != nil {
		t.Fatal(n, err)
	}
	if b.String() != "a\nb\nc\r\nd\r\n" {
		t.Fatalf("%q", b.String())
	}
}

// No host terminal descriptor may reach bwrap in either mode.
func TestTerminalNeverPassesHostTerminal(t *testing.T) {
	r, w, _ := os.Pipe()
	defer r.Close()
	defer w.Close()
	tm, err := newTerminal(r, w, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	var c bwrap.StartConfig
	tm.configure(&c)
	if c.PTY || c.Stdin != r || c.Stdout != w || c.Stderr != tm.msgW {
		t.Fatalf("pipes: %+v", c)
	}
	tm.started()
	tm.close()

	m, s, err := pty.Open()
	if err != nil {
		t.Skip("no pty:", err)
	}
	defer m.Close()
	defer s.Close()
	for _, io := range [][2]*os.File{{s, w}, {r, s}, {s, s}} {
		tm, err := newTerminal(io[0], io[1], &bytes.Buffer{})
		if err != nil {
			t.Fatal(err)
		}
		var c bwrap.StartConfig
		tm.configure(&c)
		for _, f := range []*os.File{c.Stdin, c.Stdout, c.Stderr} {
			if pty.IsTerminal(f.Fd()) {
				t.Fatalf("terminal passed to bwrap: %+v", c)
			}
		}
		if !c.PTY {
			t.Fatal("interactive session without a sandbox pty")
		}
		tm.started()
		tm.close()
	}
}
