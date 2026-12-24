//go:build !windows

// Package fdpass connects a sandbox to a supervisor service without a
// socket path (D-078 b). The supervisor keeps one end of a socket pair
// and the sandbox inherits the other; for each connection a program
// inside opens, the sandbox's forwarder makes a new connected socket
// pair and sends one end to the supervisor over the inherited socket
// (SCM_RIGHTS). Nothing in any file system leads to the service, so no
// other process can reach it.
package fdpass

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"syscall"
)

// tag is the byte each message carries with its descriptor.
const tag = 'c'

// ErrProtocol is returned for a message that does not carry exactly
// one connected unix stream socket.
var ErrProtocol = errors.New("descriptor passing: bad message")

// Pair returns the two ends of a new control socket: the supervisor's,
// ready for Listen, and the sandbox's, as a file to hand to the
// sandbox's process (closed in the supervisor once handed over).
func Pair() (*net.UnixConn, *os.File, error) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	sup, err := fileConn(fds[0], "fdpass-supervisor")
	if err != nil {
		syscall.Close(fds[1])
		return nil, nil, err
	}
	return sup, os.NewFile(uintptr(fds[1]), "fdpass-sandbox"), nil
}

// fileConn turns fd into a *net.UnixConn and closes fd.
func fileConn(fd int, name string) (*net.UnixConn, error) {
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	c, err := net.FileConn(f)
	if err != nil {
		return nil, err
	}
	u, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		return nil, fmt.Errorf("%s: not a unix socket", name)
	}
	return u, nil
}

// Listener accepts the connections the sandbox sends over its control
// socket.
type Listener struct {
	ctl  *net.UnixConn
	once sync.Once
}

// Listen serves the supervisor's end of a control socket.
func Listen(ctl *net.UnixConn) *Listener { return &Listener{ctl: ctl} }

// Accept waits for the next connection. It fails, and the listener is
// of no further use, on any message other than one byte with exactly
// one connected unix stream socket: the sandbox is not following the
// protocol.
func (l *Listener) Accept() (net.Conn, error) {
	var b [2]byte
	oob := make([]byte, syscall.CmsgSpace(4*4))
	n, oobn, flags, _, err := l.ctl.ReadMsgUnix(b[:], oob)
	fds, perr := rights(oob[:oobn])
	if err != nil {
		// An empty message reads as end of file, descriptors or not:
		// either way the sandbox is done with this socket.
		closeAll(fds)
		l.Close()
		if errors.Is(err, io.EOF) {
			return nil, net.ErrClosed
		}
		return nil, err
	}
	switch {
	case perr != nil:
	case n != 1 || b[0] != tag || flags&(syscall.MSG_CTRUNC|syscall.MSG_TRUNC) != 0 || len(fds) != 1:
		perr = ErrProtocol
	default:
		perr = checkStream(fds[0])
	}
	if perr != nil {
		closeAll(fds)
		l.Close()
		return nil, perr
	}
	syscall.CloseOnExec(fds[0])
	return fileConn(fds[0], "fdpass-conn")
}

// rights extracts the descriptors of SCM_RIGHTS messages in oob.
func rights(oob []byte) ([]int, error) {
	msgs, err := syscall.ParseSocketControlMessage(oob)
	if err != nil {
		return nil, ErrProtocol
	}
	var fds []int
	for _, m := range msgs {
		if m.Header.Level != syscall.SOL_SOCKET || m.Header.Type != syscall.SCM_RIGHTS {
			closeAll(fds)
			return nil, ErrProtocol
		}
		r, err := syscall.ParseUnixRights(&m)
		if err != nil {
			closeAll(fds)
			return nil, ErrProtocol
		}
		fds = append(fds, r...)
	}
	return fds, nil
}

// checkStream requires fd to be a connected unix stream socket.
func checkStream(fd int) error {
	dom, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_DOMAIN)
	if err != nil || dom != syscall.AF_UNIX {
		return fmt.Errorf("%w: not a unix socket", ErrProtocol)
	}
	typ, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_TYPE)
	if err != nil || typ != syscall.SOCK_STREAM {
		return fmt.Errorf("%w: not a stream socket", ErrProtocol)
	}
	if _, err := syscall.Getpeername(fd); err != nil {
		return fmt.Errorf("%w: not connected", ErrProtocol)
	}
	return nil
}

func closeAll(fds []int) {
	for _, fd := range fds {
		syscall.Close(fd)
	}
}

// Close ends the listener and the control socket.
func (l *Listener) Close() error {
	var err error
	l.once.Do(func() { err = l.ctl.Close() })
	return err
}

// Addr names the listener; it has no address anyone could connect to.
func (l *Listener) Addr() net.Addr { return &net.UnixAddr{Name: "fdpass", Net: "unix"} }

// Dial opens a connection to the supervisor's service: it sends one end
// of a new socket pair over ctl and returns the other.
func Dial(ctl *net.UnixConn) (net.Conn, error) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	_, _, err = ctl.WriteMsgUnix([]byte{tag}, syscall.UnixRights(fds[1]), nil)
	syscall.Close(fds[1])
	if err != nil {
		syscall.Close(fds[0])
		return nil, err
	}
	return fileConn(fds[0], "fdpass-dial")
}

// Control turns an inherited descriptor into a control socket for Dial.
func Control(fd int) (*net.UnixConn, error) {
	typ, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_TYPE)
	if err != nil || typ != syscall.SOCK_SEQPACKET {
		return nil, fmt.Errorf("descriptor %d is not the control socket", fd)
	}
	syscall.CloseOnExec(fd)
	return fileConn(fd, "fdpass-control")
}
