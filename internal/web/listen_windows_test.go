package web

import (
	"context"
	"net"
	"syscall"
	"testing"
)

// On Windows a program can ask to share a port that another one listens
// on (SO_REUSEADDR). It must not get Gitbox's, and Gitbox must not end up
// on a port with it.
func TestPortIsNotShared(t *testing.T) {
	sharing := func(addr string) (net.Listener, error) {
		lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) (err error) {
			c.Control(func(fd uintptr) {
				err = syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
			})
			return err
		}}
		return lc.Listen(context.Background(), "tcp", addr)
	}
	ours, err := net.Listen("tcp", "127.0.0.1:0") // as Listen does
	if err != nil {
		t.Fatal(err)
	}
	defer ours.Close()
	if ln, err := sharing(ours.Addr().String()); err == nil {
		ln.Close()
		t.Error("another program could listen on Gitbox's port")
	} else if !portInUse(err) {
		t.Errorf("not recognized as a port in use: %v", err)
	}

	theirs, err := sharing("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer theirs.Close()
	if ln, err := net.Listen("tcp", theirs.Addr().String()); err == nil {
		ln.Close()
		t.Error("Gitbox could listen on a port that another program shares")
	} else if !portInUse(err) {
		t.Errorf("not recognized as a port in use: %v", err)
	}
}
