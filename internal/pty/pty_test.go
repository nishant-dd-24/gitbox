package pty

import (
	"io"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestOpenAndRelay(t *testing.T) {
	m, s, err := Open()
	if err != nil {
		t.Skip("no pty support here:", err)
	}
	defer m.Close()
	defer s.Close()
	if !IsTerminal(s.Fd()) || !IsTerminal(m.Fd()) {
		t.Fatal("pty ends are not terminals")
	}
	if err := SetSize(m.Fd(), Size{Rows: 40, Cols: 132}); err != nil {
		t.Fatal(err)
	}
	if sz, err := GetSize(s.Fd()); err != nil || sz.Rows != 40 || sz.Cols != 132 {
		t.Fatalf("%+v %v", sz, err)
	}
	if _, err := MakeRaw(s.Fd()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(m, buf); err != nil || string(buf) != "hi" {
		t.Fatalf("%q %v", buf, err)
	}
}

func TestIsTerminalOnFile(t *testing.T) {
	f, _ := os.CreateTemp(t.TempDir(), "x")
	defer f.Close()
	if IsTerminal(f.Fd()) {
		t.Fatal("regular file reported as terminal")
	}
}

func TestSendRecvFD(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	a, b := os.NewFile(uintptr(fds[0]), "a"), os.NewFile(uintptr(fds[1]), "b")
	defer a.Close()
	defer b.Close()
	f, _ := os.CreateTemp(t.TempDir(), "x")
	f.WriteString("payload")
	if err := SendFD(a, f); err != nil {
		t.Fatal(err)
	}
	f.Close()
	g, err := RecvFD(b, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	g.Seek(0, 0)
	if data, _ := io.ReadAll(g); string(data) != "payload" {
		t.Fatalf("%q", data)
	}
	// Peer closes without sending: error, not a hang.
	a.Close()
	if _, err := RecvFD(b, time.Second); err == nil {
		t.Fatal("expected error")
	}
	// Nothing sent within the timeout.
	fds2, _ := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	c, d := os.NewFile(uintptr(fds2[0]), "c"), os.NewFile(uintptr(fds2[1]), "d")
	defer c.Close()
	defer d.Close()
	start := time.Now()
	if _, err := RecvFD(d, 100*time.Millisecond); err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("timeout not honoured: %v", err)
	}
}
