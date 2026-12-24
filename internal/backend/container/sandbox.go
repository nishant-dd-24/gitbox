//go:build !windows

package container

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/fdguard"
	"github.com/nishant-dd-24/gitbox/internal/pty"
	"github.com/nishant-dd-24/gitbox/internal/sandboxinit"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

// StartConfig describes one container session.
type StartConfig struct {
	Engine string // path of the docker or podman binary
	Run    Runner // for inspect, kill and ps; Exec when nil
	Spec   Spec   // Command is the user's command; Control and EnvFile are set by Start
	RunDir string // session runtime directory on the host (private, 0700)
	Env    map[string]string
	NoFile uint64
	PTY    bool
	// Debugging builds the system call filter with ptrace and
	// process_vm_* allowed (D-038); the verification expects that filter.
	Debugging bool
	Forward   []string
	RootAs    int // Backend.RootAs
	Stdin     *os.File
	Stdout    *os.File
	Stderr    *os.File
	// ReportTimeout bounds waiting for the container to connect and
	// report (an image that is slow to start counts against it).
	ReportTimeout time.Duration
	// Proc and CgroupRoot are /proc and /sys/fs/cgroup except in tests.
	Proc       string
	CgroupRoot string
}

// Sandbox is a started, not yet verified, container.
type Sandbox struct {
	cfg       StartConfig
	cmd       *exec.Cmd
	listeners []*net.UnixListener
	report    *net.UnixConn
	proceed   *net.UnixConn
	ptySock   *os.File
	peerPID   int
	waitErr   chan error
	done      chan struct{} // closed when the engine client has exited
	verified  bool
}

// Start writes the environment file, opens the control sockets and runs
// the engine. The command inside does not run until Proceed is called
// after a successful Verify.
func Start(ctx context.Context, cfg StartConfig) (*Sandbox, error) {
	if cfg.ReportTimeout == 0 {
		cfg.ReportTimeout = 60 * time.Second
	}
	if cfg.Run == nil {
		cfg.Run = Exec
	}
	if cfg.Proc == "" {
		cfg.Proc = "/proc"
	}
	if cfg.CgroupRoot == "" {
		cfg.CgroupRoot = "/sys/fs/cgroup"
	}
	for _, f := range cfg.Forward {
		_, target, _ := strings.Cut(f, "=")
		if _, ok := cfg.Spec.Sockets[target]; !ok {
			return nil, fmt.Errorf("forward %q: no socket is bound at %s", f, target)
		}
	}
	if len(cfg.Env) == 0 {
		return nil, errors.New("empty sandbox environment")
	}
	spec := cfg.Spec
	spec.Control = filepath.Join(cfg.RunDir, "ctl")
	spec.EnvFile = filepath.Join(cfg.RunDir, "env.json")
	envJSON, err := json.Marshal(cfg.Env)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(spec.EnvFile, envJSON, 0o600); err != nil {
		return nil, err
	}
	if err := os.Mkdir(spec.Control, 0o700); err != nil {
		return nil, err
	}
	spec.Command = sandboxinit.ArgsFor(InsideBinary, sandboxinit.Options{
		NoFile: cfg.NoFile, PTY: cfg.PTY, Tmpfs: WritableTmpfs, Forward: cfg.Forward,
		Control: ControlDir, EnvFile: EnvFile, Debugging: cfg.Debugging, Command: cfg.Spec.Command,
	})
	args, err := Args(spec)
	if err != nil {
		return nil, err
	}
	cfg.Spec = spec
	s := &Sandbox{cfg: cfg, waitErr: make(chan error, 1), done: make(chan struct{})}
	names := []string{sandboxinit.ReportSocket, sandboxinit.ProceedSocket}
	if cfg.PTY {
		names = append(names, sandboxinit.PTYSocket)
	}
	for _, n := range names {
		l, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(spec.Control, n), Net: "unix"})
		if err != nil {
			s.closeListeners()
			return nil, err
		}
		s.listeners = append(s.listeners, l)
	}
	cmd := exec.Command(cfg.Engine, args...)
	// The engine's client needs its own settings (DOCKER_HOST,
	// XDG_RUNTIME_DIR, ...); nothing reaches the container but the
	// environment file, because no -e/--env is ever passed.
	cmd.Env = os.Environ()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = cfg.Stdin, cfg.Stdout, cfg.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := fdguard.CloseOnExecAbove(2); err != nil {
		s.closeListeners()
		return nil, fmt.Errorf("descriptors: %w", err)
	}
	started := make(chan error, 1)
	go func() {
		runtime.LockOSThread() // PDEATHSIG follows the forking thread (see bwrap.Start)
		if err := cmd.Start(); err != nil {
			started <- err
			return
		}
		started <- nil
		s.waitErr <- cmd.Wait()
		close(s.done)
	}()
	if err := <-started; err != nil {
		s.closeListeners()
		return nil, fmt.Errorf("start %s: %w", filepath.Base(cfg.Engine), err)
	}
	s.cmd = cmd
	go func() {
		select {
		case <-ctx.Done():
			s.Kill()
		case <-s.done:
		}
	}()
	return s, nil
}

func (s *Sandbox) closeListeners() {
	for _, l := range s.listeners {
		l.Close() // also removes the socket file
	}
	s.listeners = nil
}

// exited reports whether the engine client has exited, without waiting.
func (s *Sandbox) exited() (error, bool) {
	select {
	case err := <-s.waitErr:
		s.waitErr <- err
		return err, true
	default:
		return nil, false
	}
}

// accept waits for one connection per control socket, all from one
// process, and returns that process's credentials. Once accepted, the
// sockets are removed so nothing else can connect.
func (s *Sandbox) accept() ([]*net.UnixConn, *syscall.Ucred, error) {
	type result struct {
		conns []*net.UnixConn
		cred  *syscall.Ucred
		err   error
	}
	done := make(chan result, 1)
	deadline := time.Now().Add(s.cfg.ReportTimeout)
	go func() {
		var r result
		for _, l := range s.listeners {
			_ = l.SetDeadline(deadline)
			c, err := l.AcceptUnix()
			if err != nil {
				r.err = err
				break
			}
			r.conns = append(r.conns, c)
			cred, err := peerCred(c)
			if err != nil {
				r.err = err
				break
			}
			if r.cred != nil && (cred.Pid != r.cred.Pid || cred.Uid != r.cred.Uid) {
				r.err = fmt.Errorf("control sockets opened by different processes (%d, %d)", r.cred.Pid, cred.Pid)
				break
			}
			r.cred = cred
		}
		done <- r
	}()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case r := <-done:
			s.closeListeners()
			if r.err != nil {
				for _, c := range r.conns {
					c.Close()
				}
				return nil, nil, r.err
			}
			return r.conns, r.cred, nil
		case <-tick.C:
			if err, ok := s.exited(); ok {
				s.closeListeners() // unblocks the accept loop
				r := <-done
				for _, c := range r.conns {
					c.Close()
				}
				return nil, nil, fmt.Errorf("the container engine exited before the sandbox reported (%v)", err)
			}
		}
	}
}

func peerCred(c *net.UnixConn) (*syscall.Ucred, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return nil, err
	}
	var cred *syscall.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return nil, err
	}
	return cred, cerr
}

// ErrVerification is returned when the container does not match the
// contract.
var ErrVerification = backend.ErrVerification

// Verify waits for the container's report and evaluates it with the
// host's view of the container. On any failure the container is killed;
// the command never starts.
func (s *Sandbox) Verify() (verify.Findings, error) {
	fail := func(err error) (verify.Findings, error) {
		s.Abort()
		return nil, err
	}
	conns, cred, err := s.accept()
	if err != nil {
		return fail(fmt.Errorf("container control sockets: %w", err))
	}
	s.report, s.proceed = conns[0], conns[1]
	if len(conns) > 2 {
		f, err := conns[2].File() // a blocking duplicate, as pty.RecvFD expects
		conns[2].Close()
		if err != nil {
			return fail(err)
		}
		s.ptySock = f
	}
	s.peerPID = int(cred.Pid)
	_ = s.report.SetReadDeadline(time.Now().Add(s.cfg.ReportTimeout))
	repB, err := io.ReadAll(io.LimitReader(s.report, 1<<20))
	s.report.Close()
	if err != nil {
		return fail(fmt.Errorf("reading sandbox report: %w", err))
	}
	var rep verify.Report
	if err := json.Unmarshal(repB, &rep); err != nil {
		return fail(fmt.Errorf("sandbox report unreadable: %w", err))
	}
	initPID, err := s.initPID()
	if err != nil {
		return fail(err)
	}
	view := ReadHostView(s.cfg.Proc, s.cfg.CgroupRoot, int(cred.Pid), int(cred.Uid), initPID)
	host, err := verify.HostNamespaces()
	if err != nil {
		return fail(err)
	}
	env := make([]string, 0, len(s.cfg.Env))
	for k := range s.cfg.Env {
		env = append(env, k)
	}
	sort.Strings(env)
	exp, err := Expect(s.cfg.Spec, s.cfg.NoFile, env, s.cfg.RootAs)
	if err == nil {
		exp.Filter.Debugging = s.cfg.Debugging
	}
	if err != nil {
		return fail(err)
	}
	findings := Evaluate(&rep, view, host, exp)
	if err := findings.Err(); err != nil {
		s.Abort()
		return findings, fmt.Errorf("%w: %v", ErrVerification, err)
	}
	s.verified = true
	return findings, nil
}

// initPID asks the engine for the host pid of the container's init.
func (s *Sandbox) initPID() (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := s.cfg.Run(ctx, s.cfg.Engine, "container", "inspect", "--format", "{{.State.Pid}}", s.cfg.Spec.Name)
	if err != nil {
		return 0, fmt.Errorf("inspect %s: %w", s.cfg.Spec.Name, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pid <= 0 {
		return 0, fmt.Errorf("inspect %s: no running init (%q)", s.cfg.Spec.Name, out)
	}
	return pid, nil
}

// Proceed lets the verified sandbox start its command.
func (s *Sandbox) Proceed() error {
	if !s.verified {
		s.Abort()
		return errors.New("refusing to start an unverified sandbox")
	}
	_, err := s.proceed.Write([]byte{sandboxinit.Proceed})
	s.proceed.Close()
	return err
}

// ReceivePTY returns the terminal master that __init allocated inside the
// container. Call PTYReady after configuring it.
func (s *Sandbox) ReceivePTY(timeout time.Duration) (*os.File, error) {
	if s.ptySock == nil {
		return nil, errors.New("sandbox was started without a terminal")
	}
	return pty.RecvFD(s.ptySock, timeout)
}

// PTYReady tells __init the terminal is configured.
func (s *Sandbox) PTYReady() error {
	if s.ptySock == nil {
		return errors.New("sandbox was started without a terminal")
	}
	_, err := s.ptySock.Write([]byte{sandboxinit.PTYReady})
	s.ptySock.Close()
	return err
}

// Abort closes the go-ahead channel (so __init exits) and kills the
// container.
func (s *Sandbox) Abort() {
	if s.proceed != nil {
		s.proceed.Close()
	}
	s.closeListeners()
	s.Kill()
}

// Kill has the engine kill the container (the whole PID namespace goes
// with its init) and then stops the engine client.
func (s *Sandbox) Kill() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, _ = s.cfg.Run(ctx, s.cfg.Engine, "kill", "--signal", "KILL", s.cfg.Spec.Name)
	if s.cmd != nil && s.cmd.Process != nil {
		if _, done := s.exited(); !done {
			// Give the client a moment to report the exit status.
			t := time.NewTimer(2 * time.Second)
			select {
			case err := <-s.waitErr:
				s.waitErr <- err
			case <-t.C:
				_ = s.cmd.Process.Kill()
			}
			t.Stop()
		}
	}
}

// Wait waits for the engine client to exit and returns the container's
// exit status (the engine reports the command's).
func (s *Sandbox) Wait() (int, error) {
	err := <-s.waitErr
	s.waitErr <- err
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal()), nil
		}
		return ee.ExitCode(), nil
	}
	if err != nil {
		return -1, err
	}
	return 0, nil
}

// VerifyGone waits up to timeout until the engine client has exited, the
// process that reported is gone and the engine lists no container with
// this session's label. It must be called after Kill.
func (s *Sandbox) VerifyGone(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		left, err := s.remaining()
		if err == nil && left == "" {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return err
			}
			return errors.New(left)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (s *Sandbox) remaining() (string, error) {
	if _, done := s.exited(); !done {
		return "the container engine client is still running", nil
	}
	if s.peerPID > 0 {
		if _, err := os.Stat(filepath.Join(s.cfg.Proc, strconv.Itoa(s.peerPID))); err == nil {
			return fmt.Sprintf("sandbox process %d still exists", s.peerPID), nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := s.cfg.Run(ctx, s.cfg.Engine, "ps", "--all", "--quiet", "--filter", "label=io.gitbox.session="+s.cfg.Spec.Label)
	if err != nil {
		return "", fmt.Errorf("listing containers: %w", err)
	}
	if ids := strings.Fields(string(out)); len(ids) > 0 {
		return fmt.Sprintf("container %s still exists", strings.Join(ids, " ")), nil
	}
	return "", nil
}
