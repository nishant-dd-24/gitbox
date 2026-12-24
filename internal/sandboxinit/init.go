//go:build !windows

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
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fdguard"
	"github.com/nishant-dd-24/gitbox/internal/pty"
	"github.com/nishant-dd-24/gitbox/internal/shim"
	"github.com/nishant-dd-24/gitbox/internal/sysfilter"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

// Control descriptors inherited from the supervisor.
const (
	ReportFD  = 3 // write: JSON verify.Report, then closed
	ProceedFD = 4 // read: one byte; Proceed means start the command
	PTYFD     = 5 // unix socket (pty mode): master sent out, ack read back
	// BrokerFD is the control socket of a service reached without a
	// socket path (fdpass, D-078 b), given to the port forwarder only;
	// 6 is bwrap's own info descriptor, which the sandbox never sees.
	BrokerFD = 7
)

// Proceed is the byte the supervisor sends after a successful verification.
// Anything else, including EOF, aborts.
const Proceed = 'G'

// Exit codes used before the command starts. 126 and 127 follow the
// shell (D-050); 120 and 121 mean Gitbox's own start inside the sandbox
// failed after verification, which a command could also return.
const (
	ExitUsage    = 120
	ExitAborted  = 121
	ExitExec     = 126 // found but could not be run
	ExitNotFound = 127
)

// Options are the parsed `__init` arguments.
type Options struct {
	NoFile  uint64
	PTY     bool
	Tmpfs   []string
	Helper  string
	Forward []string // ADDR=SOCKET pairs served by `__shim`
	// Control, if set, is a directory holding the report, go-ahead and
	// terminal sockets; __init connects to them and places them on
	// descriptors 3, 4 and 5 (container backends, DECISIONS D-034 d).
	Control string
	// EnvFile, if set, is a JSON object that replaces the environment
	// before the report is collected (container engines add their own).
	EnvFile string
	// Debugging lets ptrace and process_vm_* through the system call
	// filter (`--allow-debugging`, D-038).
	Debugging bool
	Command   []string
}

// Socket names in a control directory.
const (
	ReportSocket  = "report.sock"
	ProceedSocket = "proceed.sock"
	PTYSocket     = "pty.sock"
)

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
	fs.StringVar(&o.Control, "control", "", "")
	fs.StringVar(&o.EnvFile, "env", "", "")
	fs.BoolVar(&o.Debugging, "allow-debugging", false, "")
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
	for _, p := range []string{o.Control, o.EnvFile} {
		if p != "" && !strings.HasPrefix(p, "/") {
			return nil, fmt.Errorf("%q is not an absolute path", p)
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
	if o.Control != "" {
		if err := connectControl(o.Control, o.PTY); err != nil {
			fmt.Fprintln(os.Stderr, "gitbox __init: control sockets:", err)
			return ExitAborted
		}
	}
	// Gitbox's own system call filter, in both backends, before anything
	// is probed or run; the report shows it (D-035).
	if err := sysfilter.Install(sysfilter.Options{Debugging: o.Debugging}); err != nil {
		fmt.Fprintln(os.Stderr, "gitbox __init:", err)
		return ExitAborted
	}
	if o.EnvFile != "" {
		if err := loadEnv(o.EnvFile); err != nil {
			fmt.Fprintln(os.Stderr, "gitbox __init: environment:", err)
			return ExitAborted
		}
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
	// No core dumps from the sandbox (D-036); a container does not inherit
	// the supervisor's limit, so __init sets it in both backends.
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		fmt.Fprintln(os.Stderr, "gitbox __init: RLIMIT_CORE:", err)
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
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return ExitNotFound
		}
		return ExitExec
	}
	// The command inherits exactly stdin, stdout and stderr.
	if err := fdguard.CloseOnExecAbove(2); err != nil {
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
	// A forward to an inherited control socket (fd:N) hands that
	// descriptor to the shim alone, renumbered after the ready pipe; this
	// process closes its copy, so the command never holds it.
	extra := []*os.File{w} // fd 3 = shim.ReadyFD
	args := []string{"__shim"}
	for _, a := range forwards {
		f, err := shim.ParseForward(a)
		if err != nil {
			w.Close()
			return err
		}
		if f.FD != 0 {
			ctl := os.NewFile(uintptr(f.FD), "control")
			if ctl == nil {
				w.Close()
				return fmt.Errorf("descriptor %d is not open", f.FD)
			}
			defer ctl.Close()
			a = f.Listen + "=fd:" + strconv.Itoa(shim.ReadyFD+len(extra))
			extra = append(extra, ctl)
		}
		args = append(args, a)
	}
	cmd := exec.Command(helper, args...)
	cmd.Stderr = os.Stderr
	cmd.ExtraFiles = extra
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
	if err := becomeSessionLeader(); err != nil {
		return err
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

// becomeSessionLeader makes this process the leader of a new session, as
// it must be to acquire a controlling terminal. bwrap --new-session
// detaches the sandbox from the host terminal, but this process is not
// necessarily the session leader. A container engine's init may start it
// as a process group leader, and setsid refuses a group leader (EPERM);
// it then first joins its parent's group, which is in the same session,
// so that its own group no longer exists.
func becomeSessionLeader() error {
	pid := os.Getpid()
	if sid, _, _ := syscall.RawSyscall(syscall.SYS_GETSID, 0, 0, 0); int(sid) == pid {
		return nil
	}
	_, err := syscall.Setsid()
	if err != syscall.EPERM || syscall.Getpgrp() != pid {
		if err != nil {
			return fmt.Errorf("setsid: %w", err)
		}
		return nil
	}
	parent, err := syscall.Getpgid(os.Getppid())
	if err != nil || parent == pid {
		return fmt.Errorf("setsid: this process leads its process group and its parent's group is unusable (%v)", err)
	}
	if err := syscall.Setpgid(0, parent); err != nil {
		return fmt.Errorf("setsid: leaving the process group: %w", err)
	}
	if _, err := syscall.Setsid(); err != nil {
		return fmt.Errorf("setsid: %w", err)
	}
	return nil
}

// connectControl connects to the control sockets in dir and places them
// on ReportFD, ProceedFD and PTYFD (/dev/null there without a terminal),
// exactly the descriptors bwrap passes. Raw system calls keep the Go
// runtime's poller out of the low descriptor numbers.
func connectControl(dir string, ptyMode bool) error {
	names := []string{ReportSocket, ProceedSocket, PTYSocket}
	var fds []int
	defer func() {
		for _, fd := range fds {
			syscall.Close(fd)
		}
	}()
	for i, n := range names {
		if i == 2 && !ptyMode {
			fd, err := syscall.Open(os.DevNull, syscall.O_RDWR|syscall.O_CLOEXEC, 0)
			if err != nil {
				return err
			}
			fds = append(fds, fd)
			continue
		}
		fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
		if err != nil {
			return err
		}
		fds = append(fds, fd)
		if err := syscall.Connect(fd, &syscall.SockaddrUnix{Name: dir + "/" + n}); err != nil {
			return fmt.Errorf("%s: %w", n, err)
		}
	}
	// A target held by something else (the Go runtime's poller, say)
	// must not be overwritten; that would be silent corruption.
	for _, target := range []int{ReportFD, ProceedFD, PTYFD} {
		if fdOpen(target) && !contains(fds, target) {
			return fmt.Errorf("descriptor %d is already in use", target)
		}
	}
	// Move out of the way first so no target number is still in use.
	high := make([]int, len(fds))
	for i, fd := range fds {
		h, err := dupAbove(fd, 64)
		if err != nil {
			return err
		}
		high[i] = h
	}
	for _, fd := range fds {
		syscall.Close(fd)
	}
	fds = high
	for i, target := range []int{ReportFD, ProceedFD, PTYFD} {
		if err := syscall.Dup3(high[i], target, 0); err != nil {
			return err
		}
	}
	return nil
}

func fdOpen(fd int) bool {
	_, _, e := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
	return e == 0
}

func contains(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func dupAbove(fd, min int) (int, error) {
	r, _, e := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_DUPFD_CLOEXEC, uintptr(min))
	if e != 0 {
		return -1, e
	}
	return int(r), nil
}

// loadEnv replaces the environment with the JSON object in path.
func loadEnv(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	env, err := parseEnv(b)
	if err != nil {
		return err
	}
	os.Clearenv()
	for k, v := range env {
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	return nil
}

// parseEnv decodes and checks an environment file: a non-empty JSON
// object of names to values, no name with "=" or NUL, no value with NUL.
func parseEnv(b []byte) (map[string]string, error) {
	var env map[string]string
	if err := json.Unmarshal(b, &env); err != nil {
		return nil, err
	}
	if len(env) == 0 {
		return nil, errors.New("empty environment")
	}
	for k, v := range env {
		if k == "" || strings.ContainsAny(k, "=\x00") || strings.ContainsRune(v, 0) {
			return nil, fmt.Errorf("invalid variable %q", k)
		}
	}
	return env, nil
}

// PTYReady is the supervisor's acknowledgement on the pty socket.
const PTYReady = 'R'

// Args builds the `__init` argument list for the supervisor.
func Args(helper string, nofile uint64, ptyMode bool, tmpfs, forward, command []string) []string {
	return ArgsFor(helper, Options{NoFile: nofile, PTY: ptyMode, Tmpfs: tmpfs, Forward: forward, Command: command})
}

// ArgsFor builds the `__init` argument list from options.
func ArgsFor(helper string, o Options) []string {
	ptyMode, forward, tmpfs, command := o.PTY, o.Forward, o.Tmpfs, o.Command
	a := []string{helper, "__init", "--nofile", fmt.Sprint(o.NoFile), "--helper", helper}
	if o.Control != "" {
		a = append(a, "--control", o.Control)
	}
	if o.EnvFile != "" {
		a = append(a, "--env", o.EnvFile)
	}
	if ptyMode {
		a = append(a, "--pty")
	}
	if o.Debugging {
		a = append(a, "--allow-debugging")
	}
	for _, f := range forward {
		a = append(a, "--forward", f)
	}
	if len(tmpfs) > 0 {
		a = append(a, "--tmpfs", strings.Join(tmpfs, ","))
	}
	return append(append(a, "--"), command...)
}
