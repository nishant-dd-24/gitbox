//go:build !windows

package fdpass

import (
	"errors"
	"io"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
)

func pair(t *testing.T) (*Listener, *net.UnixConn) {
	t.Helper()
	sup, sbx, err := Pair()
	if err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.Dup(int(sbx.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	sbx.Close()
	ctl, err := Control(fd)
	if err != nil {
		t.Fatal(err)
	}
	l := Listen(sup)
	t.Cleanup(func() { l.Close(); ctl.Close() })
	return l, ctl
}

func TestRoundTrip(t *testing.T) {
	l, ctl := pair(t)
	for i := 0; i < 3; i++ {
		c, err := Dial(ctl)
		if err != nil {
			t.Fatal(err)
		}
		s, err := l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		go func() { c.Write([]byte("ping")); c.(*net.UnixConn).CloseWrite() }()
		b, err := io.ReadAll(s)
		if err != nil || string(b) != "ping" {
			t.Fatalf("got %q %v", b, err)
		}
		s.Write([]byte("pong"))
		s.Close()
		b, _ = io.ReadAll(c)
		if string(b) != "pong" {
			t.Fatalf("back %q", b)
		}
		c.Close()
	}
}

func TestAcceptEndsWhenSandboxEndCloses(t *testing.T) {
	l, ctl := pair(t)
	ctl.Close()
	if _, err := l.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("got %v", err)
	}
}

func TestCloseUnblocksAccept(t *testing.T) {
	l, _ := pair(t)
	done := make(chan error, 1)
	go func() { _, err := l.Accept(); done <- err }()
	time.Sleep(50 * time.Millisecond)
	l.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("accept after close")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not unblock Accept")
	}
}

// send writes a raw message as a hostile sandbox might.
func send(t *testing.T, ctl *net.UnixConn, b []byte, fds ...int) {
	t.Helper()
	var oob []byte
	if len(fds) > 0 {
		oob = syscall.UnixRights(fds...)
	}
	if _, _, err := ctl.WriteMsgUnix(b, oob, nil); err != nil {
		t.Fatal(err)
	}
}

func TestRefuses(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	stream := func() (int, int) {
		fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		return fds[0], fds[1]
	}
	dgram, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(dgram[0])
	defer syscall.Close(dgram[1])
	unconnected, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(unconnected)
	a1, b1 := stream()
	a2, b2 := stream()
	defer func() {
		for _, fd := range []int{a1, b1, a2, b2} {
			syscall.Close(fd)
		}
	}()
	for _, c := range []struct {
		name string
		b    []byte
		fds  []int
	}{
		{"a pipe", []byte{tag}, []int{int(r.Fd())}},
		{"a datagram socket", []byte{tag}, []int{dgram[0]}},
		{"an unconnected socket", []byte{tag}, []int{unconnected}},
		{"two sockets", []byte{tag}, []int{a1, a2}},
		{"no socket", []byte{tag}, nil},
		{"a wrong tag", []byte{'x'}, []int{a1}},
		{"two bytes", []byte{tag, tag}, []int{a1}},
		{"an empty message", []byte{}, []int{a1}},
	} {
		l, ctl := pair(t)
		send(t, ctl, c.b, c.fds...)
		if conn, err := l.Accept(); err == nil {
			conn.Close()
			t.Errorf("%s: accepted", c.name)
		}
		// One bad message ends the listener.
		if _, err := Dial(ctl); err == nil {
			if conn, err := l.Accept(); err == nil {
				conn.Close()
				t.Errorf("%s: the listener still accepts", c.name)
			}
		}
	}
}

func TestControlRefusesOtherDescriptors(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fds[0])
	defer syscall.Close(fds[1])
	if _, err := Control(fds[0]); err == nil {
		t.Fatal("a stream socket taken as the control socket")
	}
	if _, err := Control(999); err == nil {
		t.Fatal("a closed descriptor taken as the control socket")
	}
}
