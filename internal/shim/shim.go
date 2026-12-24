//go:build !windows

// Package shim forwards loopback TCP ports inside the sandbox to the
// supervisor's unix sockets (`gitbox __shim`). The sandbox has no network
// route; programs reach the egress proxy (and, from Phase 5, the Git
// broker) through these ports. The shim enforces nothing: every decision
// is made by the host-side service behind the socket.
package shim

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/nishant-dd-24/gitbox/internal/fdpass"
)

// ReadyFD is the descriptor on which the shim writes Ready once every
// port is listening.
const ReadyFD = 3

// Ready is the byte written on ReadyFD.
const Ready = 'R'

// Forward maps a loopback TCP address to a unix socket path, or to a
// service reached through an inherited control socket (fdpass, D-078 b).
type Forward struct {
	Listen string // 127.0.0.1:port
	Target string // absolute unix socket path, or "fd:N"
	FD     int    // the control socket's descriptor when Target is "fd:N"
}

// fdPrefix starts a target that names an inherited control socket.
const fdPrefix = "fd:"

func (f Forward) String() string { return f.Listen + "=" + f.Target }

// ParseForward parses "127.0.0.1:3128=/run/gitbox/egress.sock".
func ParseForward(s string) (Forward, error) {
	l, t, ok := strings.Cut(s, "=")
	if !ok {
		return Forward{}, fmt.Errorf("forward %q: want ADDR=SOCKET", s)
	}
	ap, err := netip.ParseAddrPort(l)
	if err != nil || !ap.Addr().IsLoopback() || ap.Port() == 0 {
		return Forward{}, fmt.Errorf("forward %q: listen address must be a loopback ip:port", s)
	}
	if n, ok := strings.CutPrefix(t, fdPrefix); ok {
		fd, err := strconv.Atoi(n)
		if err != nil || strconv.Itoa(fd) != n || fd <= ReadyFD || fd > 63 {
			return Forward{}, fmt.Errorf("forward %q: descriptor must be a number from %d to 63", s, ReadyFD+1)
		}
		return Forward{Listen: ap.String(), Target: t, FD: fd}, nil
	}
	if !filepath.IsAbs(t) || filepath.Clean(t) != t {
		return Forward{}, fmt.Errorf("forward %q: socket must be an absolute, clean path", s)
	}
	return Forward{Listen: ap.String(), Target: t}, nil
}

// Serve listens on every forward, then writes Ready to ready (if not nil)
// and closes it, and serves until a listener fails.
func Serve(fws []Forward, ready io.WriteCloser) error {
	if len(fws) == 0 {
		return errors.New("no forwards")
	}
	var lns []net.Listener
	dials := make([]func() (net.Conn, error), len(fws))
	fail := func(err error) error {
		for _, x := range lns {
			x.Close()
		}
		return err
	}
	for i, f := range fws {
		if f.FD != 0 {
			ctl, err := fdpass.Control(f.FD)
			if err != nil {
				return fail(err)
			}
			dials[i] = func() (net.Conn, error) { return fdpass.Dial(ctl) }
		} else {
			target := f.Target
			dials[i] = func() (net.Conn, error) { return net.Dial("unix", target) }
		}
		l, err := net.Listen("tcp", f.Listen)
		if err != nil {
			return fail(err)
		}
		lns = append(lns, l)
	}
	if ready != nil {
		_, err := ready.Write([]byte{Ready})
		ready.Close()
		if err != nil {
			return err
		}
	}
	errc := make(chan error, len(lns))
	for i, l := range lns {
		go func() { errc <- accept(l, dials[i]) }()
	}
	return <-errc
}

func accept(l net.Listener, dial func() (net.Conn, error)) error {
	for {
		c, err := l.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		go func() {
			defer c.Close()
			u, err := dial()
			if err != nil {
				// The service is gone (session ending); the client sees
				// the connection close.
				return
			}
			defer u.Close()
			splice(c, u)
		}()
	}
}

type halfCloser interface {
	net.Conn
	CloseWrite() error
}

func splice(a, b net.Conn) {
	var wg sync.WaitGroup
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		io.Copy(dst, src)
		if hc, ok := dst.(halfCloser); ok {
			hc.CloseWrite()
		} else {
			dst.Close()
		}
	}
	wg.Add(2)
	go cp(a, b)
	go cp(b, a)
	wg.Wait()
}

// Main runs `__shim FORWARD...`.
func Main(args []string) int {
	var fws []Forward
	for _, a := range args {
		f, err := ParseForward(a)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gitbox __shim:", err)
			return 2
		}
		fws = append(fws, f)
	}
	ready := os.NewFile(ReadyFD, "ready")
	if ready == nil {
		fmt.Fprintln(os.Stderr, "gitbox __shim: ready descriptor missing")
		return 2
	}
	if err := Serve(fws, ready); err != nil {
		fmt.Fprintln(os.Stderr, "gitbox: network forwarding stopped:", err)
		return 1
	}
	return 0
}
