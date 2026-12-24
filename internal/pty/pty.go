//go:build !windows

// Package pty allocates pseudo-terminals and handles terminal modes, window
// sizes and descriptor passing for the sandbox terminal (DESIGN §5, D-008).
// The sandbox's terminal is always a pty created inside the sandbox; the
// host terminal is never given to sandboxed processes.
package pty

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const tiocgptpeer = 0x5441 // _IO('T', 0x41), Linux >= 4.13

func ioctl(fd, req, arg uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg); e != 0 {
		return e
	}
	return nil
}

// Open allocates a new pty pair from /dev/ptmx. Neither end becomes the
// caller's controlling terminal; both are close-on-exec.
func Open() (master, slave *os.File, err error) {
	mfd, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open /dev/ptmx: %w", err)
	}
	master = os.NewFile(uintptr(mfd), "/dev/ptmx")
	unlock := int32(0)
	if err := ioctl(uintptr(mfd), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); err != nil {
		master.Close()
		return nil, nil, fmt.Errorf("unlock pty: %w", err)
	}
	// TIOCGPTPEER opens the slave through the master, so the slave cannot
	// be swapped by a path race.
	sfd, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(mfd), tiocgptpeer, uintptr(syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC))
	if e == 0 {
		return master, os.NewFile(sfd, "pty-slave"), nil
	}
	var n uint32
	if err := ioctl(uintptr(mfd), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); err != nil {
		master.Close()
		return nil, nil, fmt.Errorf("pty number: %w", err)
	}
	name := fmt.Sprintf("/dev/pts/%d", n)
	s, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	return master, s, nil
}

// SetControlling makes f the controlling terminal of the calling process,
// which must be a session leader without one.
func SetControlling(f *os.File) error {
	return ioctl(f.Fd(), syscall.TIOCSCTTY, 0)
}

// IsTerminal reports whether fd refers to a terminal.
func IsTerminal(fd uintptr) bool {
	var t syscall.Termios
	return ioctl(fd, syscall.TCGETS, uintptr(unsafe.Pointer(&t))) == nil
}

// Size is a terminal window size.
type Size struct {
	Rows, Cols, X, Y uint16
}

// GetSize reads the window size of a terminal.
func GetSize(fd uintptr) (Size, error) {
	var s Size
	err := ioctl(fd, syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&s)))
	return s, err
}

// SetSize sets the window size of a terminal (on a pty master it reaches
// the slave and signals SIGWINCH to its foreground process group).
func SetSize(fd uintptr, s Size) error {
	return ioctl(fd, syscall.TIOCSWINSZ, uintptr(unsafe.Pointer(&s)))
}

// GetMode returns the current terminal mode.
func GetMode(fd uintptr) (*syscall.Termios, error) {
	var t syscall.Termios
	if err := ioctl(fd, syscall.TCGETS, uintptr(unsafe.Pointer(&t))); err != nil {
		return nil, err
	}
	return &t, nil
}

// ForegroundGroup returns the terminal's foreground process group.
func ForegroundGroup(fd uintptr) (int, error) {
	var pgrp int32
	if err := ioctl(fd, syscall.TIOCGPGRP, uintptr(unsafe.Pointer(&pgrp))); err != nil {
		return 0, err
	}
	return int(pgrp), nil
}

// MakeRaw puts a terminal into raw mode (like cfmakeraw) and returns the
// previous mode for Restore.
func MakeRaw(fd uintptr) (*syscall.Termios, error) {
	var old syscall.Termios
	if err := ioctl(fd, syscall.TCGETS, uintptr(unsafe.Pointer(&old))); err != nil {
		return nil, err
	}
	t := old
	t.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP | syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	t.Oflag &^= syscall.OPOST
	t.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	t.Cflag &^= syscall.CSIZE | syscall.PARENB
	t.Cflag |= syscall.CS8
	t.Cc[syscall.VMIN] = 1
	t.Cc[syscall.VTIME] = 0
	if err := ioctl(fd, syscall.TCSETS, uintptr(unsafe.Pointer(&t))); err != nil {
		return nil, err
	}
	return &old, nil
}

// Restore sets a terminal mode saved by MakeRaw.
func Restore(fd uintptr, t *syscall.Termios) error {
	if t == nil {
		return nil
	}
	return ioctl(fd, syscall.TCSETS, uintptr(unsafe.Pointer(t)))
}

// SendFD sends f over a connected unix socket.
func SendFD(sock *os.File, f *os.File) error {
	rights := syscall.UnixRights(int(f.Fd()))
	return syscall.Sendmsg(int(sock.Fd()), []byte{'P'}, rights, nil, 0)
}

// ErrNoFD is returned when the peer closed the socket without a descriptor.
var ErrNoFD = errors.New("no descriptor received")

// RecvFD receives one descriptor from a unix socket, waiting at most
// timeout. Extra descriptors in the message are closed.
func RecvFD(sock *os.File, timeout time.Duration) (*os.File, error) {
	fd := int(sock.Fd())
	tv := syscall.NsecToTimeval(timeout.Nanoseconds())
	if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv); err != nil {
		return nil, err
	}
	buf := make([]byte, 1)
	oob := make([]byte, syscall.CmsgSpace(4*4))
	n, oobn, _, _, err := syscall.Recvmsg(fd, buf, oob, syscall.MSG_CMSG_CLOEXEC)
	if err != nil {
		return nil, err
	}
	msgs, err := syscall.ParseSocketControlMessage(oob[:oobn])
	if err != nil {
		return nil, err
	}
	var got []int
	for _, m := range msgs {
		fds, err := syscall.ParseUnixRights(&m)
		if err == nil {
			got = append(got, fds...)
		}
	}
	if n != 1 || len(got) == 0 {
		for _, x := range got {
			syscall.Close(x)
		}
		return nil, ErrNoFD
	}
	for _, x := range got[1:] {
		syscall.Close(x)
	}
	return os.NewFile(uintptr(got[0]), "pty-master"), nil
}
