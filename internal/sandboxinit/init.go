// Package sandboxinit is the first Gitbox code that runs inside a sandbox
// (`gitbox __init`). It lowers its file limit, collects a verification
// report for the supervisor, waits for the supervisor's go-ahead, and only
// then executes the user's shell. No untrusted code runs before the
// supervisor has checked the report (SRS §8, VERIFYING state).
package sandboxinit

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/pty"
	"github.com/nishant-dd-24/gitbox/internal/shim"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

// Control descriptors inherited from the supervisor.
const (
	ReportFD  = 3 // write: JSON verify.Report, then closed
	ProceedFD = 4 // read: one byte; Proceed means start the command
	PTYFD     = 5 // unix socket (pty mode): master sent out, ack read back
)

// Proceed is the byte the supervisor sends after a successful verification.
// Anything else, including EOF, aborts.
const Proceed = 'G'

// Exit codes used before the command starts.
const (
	ExitUsage   = 120
	ExitAborted = 121
	ExitExec    = 122
)

// Options are the parsed `__init` arguments.
type Options struct {
	NoFile  uint64
	PTY     bool
	Tmpfs   []string
	Helper  string
	Forward []string // ADDR=SOCKET pairs served by `__shim`
	Command []string
}

type listFlag struct{ v *[]string }

func (l listFlag) String() string     { return "" }
func (l listFlag) Set(s string) error { *l.v = append(*l.v, s); return nil }

// ParseArgs parses `--nofile N --tmpfs a,b --helper path -- cmd args...`.
func ParseArgs(args []string) (*Options, error) {
	fs := flag.NewFlagSet("__init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	o := &Options{}
	tmpfs := fs.String("tmpfs", "", "")
	fs.Uint64Var(&o.NoFile, "nofile", 0, "")
	fs.StringVar(&o.Helper, "helper", "", "")
	fs.BoolVar(&o.PTY, "pty", false, "")
	fs.Var(listFlag{&o.Forward}, "forward", "")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if o.NoFile == 0 || o.Helper == "" {
		return nil, errors.New("--nofile and --helper are required")
	}
	for _, f := range o.Forward {
		if _, err := shim.ParseForward(f); err != nil {
			return nil, err
		}
	}
	if *tmpfs != "" {
		o.Tmpfs = strings.Split(*tmpfs, ",")
	}
	o.Command = fs.Args()
	if len(o.Command) == 0 {
		return nil, errors.New("no command")
	}
	return o, nil
}

// Main runs `__init`; it only returns on failure.
func Main(args []string) int {
	o, err := ParseArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gitbox __init:", err)
		return ExitUsage
	}
	report := os.NewFile(ReportFD, "report")
	proceed := os.NewFile(ProceedFD, "proceed")
	if report == nil || proceed == nil {
		fmt.Fprintln(os.Stderr, "gitbox __init: control descriptors missing")
		return ExitUsage
	}
	// The file limit is lowered before anything else so the report shows
	// the limit the command will run with; hard = soft, so it cannot be
	// raised again from inside.
	lim := syscall.Rlimit{Cur: o.NoFile, Max: o.NoFile}
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
		fmt.Fprintln(os.Stderr, "gitbox __init: RLIMIT_NOFILE:", err)
		return ExitAborted
	}
	rep := verify.Collect(o.Tmpfs, o.Helper)
	err = json.NewEncoder(report).Encode(rep)
	report.Close()
	if err != nil {
		return ExitAborted
	}
	var b [1]byte
	n, _ := proceed.Read(b[:])
	proceed.Close()
	if n != 1 || b[0] != Proceed {
		return ExitAborted
	}
	// The port forwarder starts before the terminal is attached, in a
	// session of its own, so terminal signals never reach it.
	if len(o.Forward) > 0 {
		if err := startShim(o.Helper, o.Forward); err != nil {
			fmt.Fprintln(os.Stderr, "gitbox __init: network forwarding:", err)
			return ExitAborted
		}
	}
	if o.PTY {
		if err := attachPTY(); err != nil {
			fmt.Fprintln(os.Stderr, "gitbox __init: terminal:", err)
			return ExitAborted
		}
	}
	path, err := exec.LookPath(o.Command[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "gitbox:", err)
		return ExitExec
	}
	// The command inherits exactly stdin, stdout and stderr.
	if err := cloexecAbove(2); err != nil {
		fmt.Fprintln(os.Stderr, "gitbox __init: descriptors:", err)
		return ExitAborted
	}
	err = syscall.Exec(path, o.Command, os.Environ())
	fmt.Fprintln(os.Stderr, "gitbox: exec", path+":", err)
	return ExitExec
}

// startShim starts `__shim` and waits until every port is listening.
func startShim(helper string, forwards []string) error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	cmd := exec.Command(helper, append([]string{"__shim"}, forwards...)...)
	cmd.Stderr = os.Stderr
	cmd.ExtraFiles = []*os.File{w} // fd 3 = shim.ReadyFD
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	w.Close()
	if err != nil {
		return err
	}
	// The shim is never waited for here: after exec it is a child of the
	// user's command, and it ends with the sandbox's PID namespace.
	_ = r.SetReadDeadline(time.Now().Add(10 * time.Second))
	var b [1]byte
	if n, _ := r.Read(b[:]); n != 1 || b[0] != shim.Ready {
		cmd.Process.Kill()
		return errors.New("port forwarder did not start")
	}
	return nil
}

// attachPTY allocates the session terminal inside the sandbox's own
// devpts, hands the master to the supervisor, waits until the supervisor
// has set the window size, and makes the slave this process's controlling
// terminal and standard descriptors.
func attachPTY() error {
	sock := os.NewFile(PTYFD, "pty-socket")
	if sock == nil {
		return errors.New("pty socket missing")
	}
	defer sock.Close()
	master, slave, err := pty.Open()
	if err != nil {
		return err
	}
	defer slave.Close()
	err = pty.SendFD(sock, master)
	master.Close()
	if err != nil {
		return err
	}
	var ack [1]byte
	if n, _ := sock.Read(ack[:]); n != 1 || ack[0] != PTYReady {
		return errors.New("supervisor did not accept the terminal")
	}
	// bwrap --new-session detaches the sandbox from the host terminal,
	// but this process is not necessarily the session leader; it must be
	// one to acquire a controlling terminal.
	if sid, _, _ := syscall.RawSyscall(syscall.SYS_GETSID, 0, 0, 0); int(sid) != os.Getpid() {
		if _, err := syscall.Setsid(); err != nil {
			return fmt.Errorf("setsid: %w", err)
		}
	}
	if err := pty.SetControlling(slave); err != nil {
		return fmt.Errorf("controlling terminal: %w", err)
	}
	for fd := 0; fd <= 2; fd++ {
		if err := syscall.Dup3(int(slave.Fd()), fd, 0); err != nil {
			return err
		}
	}
	return nil
}

// cloexecAbove marks every open descriptor above max close-on-exec.
func cloexecAbove(max int) error {
	d, err := os.Open("/proc/self/fd")
	if err != nil {
		return err
	}
	names, err := d.Readdirnames(-1)
	d.Close()
	if err != nil {
		return err
	}
	for _, n := range names {
		fd, err := strconv.Atoi(n)
		if err != nil || fd <= max {
			continue
		}
		syscall.CloseOnExec(fd)
	}
	return nil
}

// PTYReady is the supervisor's acknowledgement on the pty socket.
const PTYReady = 'R'

// Args builds the `__init` argument list for the supervisor.
func Args(helper string, nofile uint64, ptyMode bool, tmpfs, forward, command []string) []string {
	a := []string{helper, "__init", "--nofile", fmt.Sprint(nofile), "--helper", helper}
	if ptyMode {
		a = append(a, "--pty")
	}
	for _, f := range forward {
		a = append(a, "--forward", f)
	}
	if len(tmpfs) > 0 {
		a = append(a, "--tmpfs", strings.Join(tmpfs, ","))
	}
	return append(append(a, "--"), command...)
}
