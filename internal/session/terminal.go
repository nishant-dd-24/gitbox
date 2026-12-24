//go:build !windows

package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/pty"
)

// Terminated is the cancellation cause when the session is ended by a
// termination trigger (SRS §8.2) rather than by the command exiting.
type Terminated struct {
	Reason string // e.g. "SIGTERM", "terminal closed"
	Code   int    // exit status reported for the session (128+signal)
}

func (t *Terminated) Error() string { return "session terminated: " + t.Reason }

var (
	// Signals that end the session. While a terminal is attached the host
	// terminal is in raw mode, so ^C and ^\ reach the sandbox as bytes
	// through its own pty and do not produce these signals.
	terminatingSignals = []os.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT}
	// Signals the supervisor catches and drops. Catching (not ignoring)
	// keeps the default disposition for bwrap, since ignored signals are
	// inherited across exec. SIGPIPE must be caught: otherwise a write to
	// a closed stdout or stderr kills the supervisor before cleanup.
	droppedSignals = []os.Signal{syscall.SIGTSTP, syscall.SIGTTIN, syscall.SIGTTOU, syscall.SIGPIPE}
)

// watchSignals cancels the session on a terminating signal. The returned
// function stops watching; call it only after cleanup has finished, so a
// second ^C during cleanup cannot kill the supervisor.
func watchSignals(cancel context.CancelCauseFunc) (stop func()) {
	term := make(chan os.Signal, 4)
	drop := make(chan os.Signal, 4)
	signal.Notify(term, terminatingSignals...)
	signal.Notify(drop, droppedSignals...)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-term:
				cancel(signalCause(s))
			case <-drop:
			case <-done:
				return
			}
		}
	}()
	return func() {
		signal.Stop(term)
		signal.Stop(drop)
		close(done)
	}
}

func signalCause(s os.Signal) *Terminated {
	n := 0
	if sig, ok := s.(syscall.Signal); ok {
		n = int(sig)
	}
	name := map[os.Signal]string{syscall.SIGHUP: "SIGHUP", syscall.SIGINT: "SIGINT",
		syscall.SIGTERM: "SIGTERM", syscall.SIGQUIT: "SIGQUIT"}[s]
	if name == "" {
		name = s.String()
	}
	return &Terminated{Reason: name, Code: 128 + n}
}

// terminalClosed is the cause when the host terminal goes away.
var terminalClosed = &Terminated{Reason: "terminal closed", Code: 128 + int(syscall.SIGHUP)}

// terminal connects the user's stdio to the sandbox (D-008). No host
// terminal descriptor is ever passed to bwrap:
//
//   - interactive (stdin or stdout is a terminal): the command runs on a
//     pty allocated inside the sandbox; the supervisor relays between it
//     and the host terminal, which is put in raw mode while stdin is one;
//   - otherwise: stdin and stdout (pipes or files) are passed through.
//
// bwrap's and __init's own messages always arrive on a pipe that the
// supervisor copies to the user's stderr.
type terminal struct {
	stdin, stdout *os.File
	stderr        io.Writer
	interactive   bool
	inTTY         bool    // stdin is a terminal: raw mode, closure on EOF
	sizeFD        uintptr // host terminal whose size the sandbox follows

	msgR, msgW *os.File
	msgDone    chan struct{}
	devnull    *os.File

	mu      sync.Mutex
	saved   *syscall.Termios // host mode while raw
	raw     atomic.Bool
	master  *os.File
	outDone chan struct{}
	stopRun func()
	act     activity // terminal input/output, for the idle limit
	hints   *scriptHints
}

// activity returns the terminal's activity record, or nil when the session
// has no terminal (the idle limit then does not apply).
func (t *terminal) activity() *activity {
	if !t.interactive {
		return nil
	}
	return &t.act
}

// newTerminal sets up the session's terminal; hints, when not nil, gets
// a copy of the output that passes through the supervisor.
func newTerminal(stdin, stdout *os.File, stderr io.Writer, hints *scriptHints) (*terminal, error) {
	t := &terminal{stdin: stdin, stdout: stdout, stderr: stderr, hints: hints}
	t.inTTY = pty.IsTerminal(stdin.Fd())
	outTTY := pty.IsTerminal(stdout.Fd())
	t.interactive = t.inTTY || outTTY
	if t.inTTY {
		t.sizeFD = stdin.Fd()
		// Raw mode from a background process group would stop the
		// supervisor (SIGTTOU) with the session half set up.
		fg, err := pty.ForegroundGroup(stdin.Fd())
		if err == nil && fg != syscall.Getpgrp() {
			return nil, errors.New("an interactive session must run in the foreground of its terminal")
		}
	} else if outTTY {
		t.sizeFD = stdout.Fd()
	}
	var err error
	if t.msgR, t.msgW, err = os.Pipe(); err != nil {
		return nil, err
	}
	if t.devnull, err = os.Open(os.DevNull); err != nil {
		t.msgR.Close()
		t.msgW.Close()
		return nil, err
	}
	t.msgDone = make(chan struct{})
	msgHints := hints.watch()
	go func() {
		io.Copy(io.MultiWriter(crlfWriter{w: stderr, on: &t.raw}, msgHints), t.msgR)
		close(t.msgDone)
	}()
	return t, nil
}

// stdio is how the sandbox (bwrap or the container engine client) is
// started: its standard descriptors and whether __init allocates a pty.
type stdio struct {
	PTY                   bool
	Stdin, Stdout, Stderr *os.File
}

// configure returns the stdio and terminal mode of the sandbox.
func (t *terminal) configure() stdio {
	if t.interactive {
		return stdio{PTY: true, Stdin: t.devnull, Stdout: t.msgW, Stderr: t.msgW}
	}
	return stdio{Stdin: t.stdin, Stdout: t.stdout, Stderr: t.msgW}
}

// ptySource is the part of a sandbox the terminal hand-over uses.
type ptySource interface {
	ReceivePTY(timeout time.Duration) (*os.File, error)
	PTYReady() error
}

// started releases the supervisor's copy of descriptors bwrap inherited.
func (t *terminal) started() {
	t.msgW.Close()
	t.devnull.Close()
}

// attach completes the terminal hand-over after Proceed: it receives the
// sandbox pty, sizes it, puts the host terminal in raw mode and starts the
// relays. end is called when the host terminal goes away.
func (t *terminal) attach(sb ptySource, end func(*Terminated)) error {
	if !t.interactive {
		return nil
	}
	master, err := sb.ReceivePTY(10 * time.Second)
	if err != nil {
		return fmt.Errorf("sandbox terminal: %w", err)
	}
	t.master = master
	size, err := pty.GetSize(t.sizeFD)
	if err != nil || size.Rows == 0 || size.Cols == 0 {
		size = pty.Size{Rows: 24, Cols: 80}
	}
	if err := pty.SetSize(master.Fd(), size); err != nil {
		return fmt.Errorf("sandbox terminal size: %w", err)
	}
	if t.inTTY {
		t.mu.Lock()
		saved, err := pty.MakeRaw(t.stdin.Fd())
		if err == nil {
			t.saved = saved
			t.raw.Store(true)
		}
		t.mu.Unlock()
		if err != nil {
			return fmt.Errorf("host terminal raw mode: %w", err)
		}
	}
	if err := sb.PTYReady(); err != nil {
		return fmt.Errorf("sandbox terminal: %w", err)
	}

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-winch:
				if s, err := pty.GetSize(t.sizeFD); err == nil && s.Rows > 0 && s.Cols > 0 {
					_ = pty.SetSize(master.Fd(), s)
				}
			case <-stop:
				return
			}
		}
	}()
	t.stopRun = func() { signal.Stop(winch); close(stop) }

	t.outDone = make(chan struct{})
	outHints := t.hints.watch()
	go func() {
		defer close(t.outDone)
		buf := make([]byte, 32*1024)
		for {
			n, rerr := master.Read(buf)
			if n > 0 {
				t.act.touch()
				if _, werr := t.stdout.Write(buf[:n]); werr != nil {
					end(terminalClosed)
					return
				}
				outHints.Write(buf[:n])
			}
			if rerr != nil { // EIO once every slave descriptor is closed
				return
			}
		}
	}()
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, rerr := t.stdin.Read(buf)
			if n > 0 {
				t.act.touch()
				if _, werr := master.Write(buf[:n]); werr != nil {
					return // sandbox side gone
				}
			}
			if rerr != nil {
				if t.inTTY {
					end(terminalClosed) // EOF/EIO: the host terminal hung up
				} else {
					_, _ = master.Write([]byte{0x04}) // end of input (^D) on the sandbox terminal
				}
				return
			}
		}
	}()
	return nil
}

// detach is called once the sandbox has exited: it lets the output relay
// drain and restores the host terminal.
func (t *terminal) detach() {
	if t.stopRun != nil {
		t.stopRun()
		t.stopRun = nil
	}
	if t.outDone != nil {
		select {
		case <-t.outDone:
		case <-time.After(2 * time.Second):
		}
	}
	if t.master != nil {
		t.master.Close()
	}
	_ = t.restore()
}

// restore puts the host terminal back into the mode it had. Idempotent.
func (t *terminal) restore() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.saved == nil {
		return nil
	}
	err := pty.Restore(t.stdin.Fd(), t.saved)
	t.saved = nil
	t.raw.Store(false)
	return err
}

// close restores the terminal and waits briefly for bwrap's messages.
// The message pipe ends when bwrap and everything in the sandbox exited.
func (t *terminal) close() error {
	t.detach()
	t.msgW.Close()
	t.devnull.Close()
	select {
	case <-t.msgDone:
	case <-time.After(2 * time.Second):
		t.msgR.Close()
	}
	return t.restore()
}

// crlfWriter turns LF into CRLF while the host terminal is in raw mode.
type crlfWriter struct {
	w  io.Writer
	on *atomic.Bool
}

func (c crlfWriter) Write(p []byte) (int, error) {
	if !c.on.Load() {
		return c.w.Write(p)
	}
	out := make([]byte, 0, len(p)+8)
	for _, b := range p {
		if b == '\n' {
			out = append(out, '\r')
		}
		out = append(out, b)
	}
	if _, err := c.w.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}
