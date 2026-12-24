//go:build !windows

package bwrap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/fdguard"
	"github.com/nishant-dd-24/gitbox/internal/pty"
	"github.com/nishant-dd-24/gitbox/internal/sandboxinit"
	"github.com/nishant-dd-24/gitbox/internal/sysfilter"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

// StartConfig describes a sandbox to start. Spec.Command is the command
// to run once verification passes; Start wraps it in `__init`.
type StartConfig struct {
	Bwrap  string
	Spec   Spec
	NoFile uint64
	// PTY makes __init allocate the terminal inside the sandbox and pass
	// the master back (ReceivePTY). Stdin/Stdout/Stderr then only carry
	// bwrap's own messages and must not be a terminal.
	PTY bool
	// Debugging builds the system call filter with ptrace and
	// process_vm_* allowed (D-038); the verification expects that filter.
	Debugging bool
	// Forward lists loopback ports inside the sandbox that `__shim`
	// forwards to sockets in Spec.Sockets ("127.0.0.1:3128=/run/gitbox/egress.sock").
	Forward []string
	// Broker, if set, is the sandbox's end of a control socket (fdpass,
	// D-078 b), inherited as descriptor 7 and named by a "fd:7" forward.
	Broker *os.File
	// Cgroup, if set, is the session cgroup directory; bwrap is created
	// directly inside it (CLONE_INTO_CGROUP), so no sandbox process ever
	// runs outside the limits.
	Cgroup *os.File
	Stdin  *os.File
	Stdout *os.File
	Stderr *os.File
	// ReportTimeout bounds how long the supervisor waits for the
	// in-sandbox report.
	ReportTimeout time.Duration
}

// Info is bwrap's --info-fd output.
type Info struct {
	ChildPID int    `json:"child-pid"`
	Cgroup   uint64 `json:"cgroup-namespace"`
	IPC      uint64 `json:"ipc-namespace"`
	Mnt      uint64 `json:"mnt-namespace"`
	Net      uint64 `json:"net-namespace"`
	PID      uint64 `json:"pid-namespace"`
	UTS      uint64 `json:"uts-namespace"`
}

// Sandbox is a started, not yet verified, Bubblewrap sandbox.
type Sandbox struct {
	cmd      *exec.Cmd
	cfg      StartConfig
	info     io.ReadCloser
	report   *os.File
	proceed  *os.File
	ptySock  *os.File
	waitErr  chan error
	verified bool
	nsInfo   *Info // set once bwrap reported its namespaces
}

// Descriptor numbers inside bwrap: ExtraFiles start at 3 (report, go-ahead,
// pty socket); bwrap closes its info descriptor and the one its options
// come on itself, so the sandbox inherits neither. The options come after
// the optional control socket (sandboxinit.BrokerFD).
const infoFDNum = 6

// closers are descriptors to close when Start fails.
type closers []io.Closer

func (c *closers) add(fs ...*os.File) {
	for _, f := range fs {
		*c = append(*c, f)
	}
}

func (c closers) close() {
	for _, f := range c {
		f.Close()
	}
}

// Start launches bwrap. The command inside does not run until Proceed is
// called after a successful Verify.
func Start(ctx context.Context, cfg StartConfig) (*Sandbox, error) {
	if cfg.ReportTimeout == 0 {
		cfg.ReportTimeout = 30 * time.Second
	}
	cfg.Spec.Broker = cfg.Broker != nil // the verification expects descriptor 7 too
	spec := cfg.Spec
	brokerTarget := "fd:" + strconv.Itoa(sandboxinit.BrokerFD)
	for _, f := range cfg.Forward {
		_, target, _ := strings.Cut(f, "=")
		if strings.HasPrefix(target, "fd:") {
			if target != brokerTarget || cfg.Broker == nil {
				return nil, fmt.Errorf("forward %q: no control socket is passed as %s", f, target)
			}
			continue
		}
		if _, ok := spec.Sockets[target]; !ok {
			return nil, fmt.Errorf("forward %q: no socket is bound at %s", f, target)
		}
	}
	spec.InfoFD = infoFDNum
	spec.Command = sandboxinit.ArgsFor(InsideBinary, sandboxinit.Options{
		NoFile: cfg.NoFile, PTY: cfg.PTY, Tmpfs: writableTmpfs, Forward: cfg.Forward,
		Debugging: cfg.Debugging, Command: cfg.Spec.Command,
	})
	spec.ArgsFD = infoFDNum + 1
	if cfg.Broker != nil {
		spec.ArgsFD = sandboxinit.BrokerFD + 1
	}
	args, options, err := CommandLine(spec)
	if err != nil {
		return nil, err
	}
	// Ends given to bwrap are closed here once it runs, ours only when it
	// does not.
	var theirs, ours closers
	fail := func(err error) (*Sandbox, error) {
		theirs.close()
		ours.close()
		return nil, err
	}
	reportR, reportW, err := os.Pipe()
	if err != nil {
		return fail(err)
	}
	ours.add(reportR)
	theirs.add(reportW)
	proceedR, proceedW, err := os.Pipe()
	if err != nil {
		return fail(err)
	}
	ours.add(proceedW)
	theirs.add(proceedR)
	infoR, infoW, err := os.Pipe()
	if err != nil {
		return fail(err)
	}
	ours.add(infoR)
	theirs.add(infoW)
	argsR, argsW, err := os.Pipe()
	if err != nil {
		return fail(err)
	}
	ours.add(argsW)
	theirs.add(argsR)
	cmd := exec.CommandContext(ctx, cfg.Bwrap, args...)
	cmd.Env = []string{} // bwrap itself needs nothing; --clearenv/--setenv build the sandbox env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = cfg.Stdin, cfg.Stdout, cfg.Stderr
	// Without a pty, fd 5 is /dev/null so the numbering stays fixed;
	// __init closes it (with 3 and 4) before running the command.
	var ptyParent, ptyChild *os.File
	if cfg.PTY {
		fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
		if err != nil {
			return fail(err)
		}
		ptyParent, ptyChild = os.NewFile(uintptr(fds[0]), "pty-parent"), os.NewFile(uintptr(fds[1]), "pty-child")
		ours.add(ptyParent)
	} else if ptyChild, err = os.Open(os.DevNull); err != nil {
		return fail(err)
	}
	theirs.add(ptyChild)
	cmd.ExtraFiles = []*os.File{reportW, proceedR, ptyChild, infoW} // 3, 4, 5, 6
	if cfg.Broker != nil {
		cmd.ExtraFiles = append(cmd.ExtraFiles, cfg.Broker) // 7 = sandboxinit.BrokerFD
	}
	cmd.ExtraFiles = append(cmd.ExtraFiles, argsR) // spec.ArgsFD
	// If the supervisor dies, the kernel kills bwrap, which kills the
	// whole sandbox (--die-with-parent inside).
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if cfg.Cgroup != nil {
		cmd.SysProcAttr.UseCgroupFD = true
		cmd.SysProcAttr.CgroupFD = int(cfg.Cgroup.Fd())
	}
	becomeSubreaper()
	// Nothing the supervisor inherited may reach the sandbox.
	if err := fdguard.CloseOnExecAbove(2); err != nil {
		return fail(fmt.Errorf("descriptors: %w", err))
	}
	// PDEATHSIG fires when the *thread* that forked bwrap exits, not only
	// the process. Fork from a locked OS thread that stays alive (waiting)
	// until bwrap has exited, so a Go runtime thread exit can never kill
	// a running sandbox early.
	waitErr := make(chan error, 1)
	started := make(chan error, 1)
	go func() {
		runtime.LockOSThread() // never unlocked: the thread ends with this goroutine
		if err := cmd.Start(); err != nil {
			started <- err
			return
		}
		started <- nil
		waitErr <- cmd.Wait()
	}()
	if err := <-started; err != nil {
		return fail(fmt.Errorf("start bwrap: %w", err))
	}
	theirs.close()
	// A pipe may hold less than all options. The write ends with an error
	// if bwrap is gone, and then there is nothing to tell.
	go func() {
		_, _ = argsW.Write(options)
		argsW.Close()
	}()
	return &Sandbox{cmd: cmd, cfg: cfg, info: infoR, report: reportR, proceed: proceedW, ptySock: ptyParent, waitErr: waitErr}, nil
}

// PID is the bwrap process id on the host.
func (s *Sandbox) PID() int { return s.cmd.Process.Pid }

func readAllTimeout(f *os.File, limit int64, d time.Duration) ([]byte, error) {
	_ = f.SetReadDeadline(time.Now().Add(d))
	return io.ReadAll(io.LimitReader(f, limit))
}

// Expectation is what the sandbox must look like, derived from the Spec.
type Expectation struct {
	Policy     verify.MountPolicy
	Tmpfs      map[string]uint64
	Env        map[string]bool
	FDs        []int
	NoFile     uint64
	MaxPids    int
	Namespaces []string
	Filter     sysfilter.Options // the filter __init must have installed
}

// Expect derives the expectation for a spec. It stats the host paths that
// are bound so the mount check can confirm their identity.
func Expect(spec Spec, nofile uint64) (*Expectation, error) {
	if spec.HostRoot == "" {
		spec.HostRoot = "/"
	}
	e := &Expectation{
		Tmpfs:  map[string]uint64{},
		Env:    map[string]bool{},
		FDs:    []int{0, 1, 2, sandboxinit.ReportFD, sandboxinit.ProceedFD, sandboxinit.PTYFD},
		NoFile: nofile,
		// bwrap's init (pid 1) and __init (pid 2).
		MaxPids:    2,
		Namespaces: []string{"user", "mnt", "pid", "net", "ipc", "uts", "cgroup"},
	}
	if spec.Broker {
		e.FDs = append(e.FDs, sandboxinit.BrokerFD)
	}
	for k := range spec.Env {
		e.Env[k] = true
	}
	p := verify.MountPolicy{
		Writable: map[string]string{"/proc": "proc", "/dev/pts": "devpts"},
		ReadOnly: []string{"/", "/usr", "/dev", "/etc/", sandboxRun, InsideBinary},
		Binds:    map[string]verify.BindExpect{},
		Required: []string{"/", "/usr", "/proc", "/dev", WorkspaceDir, sandboxRun, InsideBinary},
	}
	hidden := masked(spec.HostRoot)
	p.ReadOnly = append(p.ReadOnly, hidden...)
	p.Required = append(p.Required, hidden...)
	for _, t := range writableTmpfs {
		p.Writable[t] = "tmpfs"
		p.Required = append(p.Required, t)
		e.Tmpfs[t] = uint64(spec.TmpfsBytes)
	}
	for _, d := range []string{"null", "zero", "full", "random", "urandom", "tty"} {
		p.Writable["/dev/"+d] = "devtmpfs"
	}
	for in := range spec.Sockets {
		p.ReadOnly = append(p.ReadOnly, in)
		p.Required = append(p.Required, in)
	}
	bind := func(point, host string, writable bool) error {
		dev, err := devOf(host)
		if err != nil {
			return err
		}
		p.Binds[point] = verify.BindExpect{Dev: dev, HostPath: host, Writable: writable}
		return nil
	}
	links := RuntimeLinks(spec.HostRoot) // triples: op, source, target
	for i := 0; i+2 < len(links); i += 3 {
		if links[i] == "--ro-bind" {
			p.ReadOnly = append(p.ReadOnly, links[i+2])
		}
	}
	for _, x := range spec.ExtraRO {
		p.ReadOnly = append(p.ReadOnly, x)
		if err := bind(x, x, false); err != nil {
			return nil, err
		}
	}
	if err := bind("/usr", filepath.Join(spec.HostRoot, "usr"), false); err != nil {
		return nil, err
	}
	if err := bind(InsideBinary, spec.Self, false); err != nil {
		return nil, err
	}
	if spec.WorkspaceRO {
		p.ReadOnly = append(p.ReadOnly, WorkspaceDir)
	} else {
		p.Writable[WorkspaceDir] = ""
	}
	if err := bind(WorkspaceDir, spec.Workspace, !spec.WorkspaceRO); err != nil {
		return nil, err
	}
	for _, f := range spec.Etc {
		if err := bind(f.Target, f.Source, false); err != nil {
			return nil, err
		}
	}
	for in, host := range spec.Sockets {
		if err := bind(in, host, false); err != nil {
			return nil, err
		}
	}
	e.Policy = p
	return e, nil
}

// devOf returns "major:minor" of the filesystem holding path.
func devOf(path string) (string, error) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return "", err
	}
	d := uint64(st.Dev)
	major := (d>>8)&0xfff | (d>>32)&^uint64(0xfff)
	minor := d&0xff | (d>>12)&^uint64(0xff)
	return fmt.Sprintf("%d:%d", major, minor), nil
}

// Evaluate checks a report against the expectation and bwrap's info.
func Evaluate(r *verify.Report, info *Info, host map[string]string, e *Expectation) verify.Findings {
	var f verify.Findings
	f = append(f, verify.CheckCollectErrors(r))
	f = append(f, verify.CheckNamespaces(r, host, e.Namespaces)...)
	f = append(f, checkInfo(r, info))
	f = append(f, verify.CheckPrivileges(r)...)
	f = append(f, verify.CheckUID(r, -1))
	f = append(f, verify.CheckNestedUserNS(r))
	f = append(f, verify.CheckSyscallFilter(r, e.Filter))
	f = append(f, verify.CheckNetwork(r), verify.CheckRoutes(r), verify.CheckDirectEgress(r))
	f = append(f, verify.CheckPids(r, e.MaxPids))
	f = append(f, verify.CheckTmpfsSize(r, e.Tmpfs)...)
	f = append(f, verify.CheckFileLimit(r, e.NoFile), verify.CheckCoreLimit(r))
	f = append(f, verify.CheckMounts(r, e.Policy)...)
	f = append(f, verify.CheckFDs(r, e.FDs))
	f = append(f, verify.CheckEnv(r, e.Env))
	return f
}

// checkInfo ties the report to the sandbox bwrap created: every namespace
// bwrap reports must be the one the reporting process lives in.
func checkInfo(r *verify.Report, info *Info) verify.Finding {
	if info == nil || info.ChildPID <= 0 {
		return verify.Finding{Check: "bwrap-info", Detail: "no namespace information from bwrap"}
	}
	want := map[string]uint64{"cgroup": info.Cgroup, "ipc": info.IPC, "mnt": info.Mnt, "net": info.Net, "pid": info.PID, "uts": info.UTS}
	for ns, ino := range want {
		if r.Namespaces[ns] != fmt.Sprintf("%s:[%d]", ns, ino) {
			return verify.Finding{Check: "bwrap-info", Detail: fmt.Sprintf("report %s namespace %q is not bwrap's %d", ns, r.Namespaces[ns], ino)}
		}
	}
	return verify.Finding{Check: "bwrap-info", OK: true, Detail: fmt.Sprintf("report comes from bwrap child %d's namespaces", info.ChildPID)}
}

// ErrVerification is returned when the sandbox does not match the contract.
var ErrVerification = backend.ErrVerification

// Verify reads bwrap's info and the in-sandbox report and evaluates them.
// On any failure the sandbox is killed; the command never starts.
func (s *Sandbox) Verify() (verify.Findings, error) {
	fail := func(err error) (verify.Findings, error) {
		s.Abort()
		return nil, err
	}
	infoB, err := readAllTimeout(s.info.(*os.File), 1<<16, s.cfg.ReportTimeout)
	s.info.Close()
	if err != nil {
		return fail(fmt.Errorf("reading bwrap info: %w", err))
	}
	var info Info
	if err := json.Unmarshal(bytes.TrimSpace(infoB), &info); err != nil {
		return fail(fmt.Errorf("bwrap did not start the sandbox (no namespace info): %w", err))
	}
	s.nsInfo = &info
	repB, err := readAllTimeout(s.report, 1<<20, s.cfg.ReportTimeout)
	s.report.Close()
	if err != nil {
		return fail(fmt.Errorf("reading sandbox report: %w", err))
	}
	var rep verify.Report
	if err := json.Unmarshal(repB, &rep); err != nil {
		return fail(fmt.Errorf("sandbox report unreadable: %w", err))
	}
	host, err := verify.HostNamespaces()
	if err != nil {
		return fail(err)
	}
	exp, err := Expect(s.cfg.Spec, s.cfg.NoFile)
	if err == nil {
		exp.Filter.Debugging = s.cfg.Debugging
	}
	if err != nil {
		return fail(err)
	}
	findings := Evaluate(&rep, &info, host, exp)
	if err := findings.Err(); err != nil {
		s.Abort()
		return findings, fmt.Errorf("%w: %v", ErrVerification, err)
	}
	s.verified = true
	return findings, nil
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
// sandbox. Call PTYReady after configuring it (window size).
func (s *Sandbox) ReceivePTY(timeout time.Duration) (*os.File, error) {
	if s.ptySock == nil {
		return nil, errors.New("sandbox was started without a terminal")
	}
	return pty.RecvFD(s.ptySock, timeout)
}

// PTYReady tells __init the terminal is configured; it then starts the
// command on it.
func (s *Sandbox) PTYReady() error {
	if s.ptySock == nil {
		return errors.New("sandbox was started without a terminal")
	}
	_, err := s.ptySock.Write([]byte{sandboxinit.PTYReady})
	s.ptySock.Close()
	return err
}

// Abort closes the go-ahead channel (so __init exits) and kills bwrap.
func (s *Sandbox) Abort() {
	s.proceed.Close()
	s.Kill()
}

// Kill sends SIGKILL to bwrap; with --unshare-pid the kernel then kills
// every process in the sandbox.
func (s *Sandbox) Kill() {
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
}

// Wait waits for bwrap to exit and returns the sandboxed command's status.
func (s *Sandbox) Wait() (int, error) {
	err := <-s.waitErr
	s.waitErr <- err // allow repeated Wait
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

// Describe formats findings for the user, failures first.
var Describe = backend.Describe

// becomeSubreaper makes orphaned sandbox processes (bwrap's in-sandbox
// init outlives the outer bwrap briefly) children of the supervisor, so
// VerifyGone can reap them instead of waiting for the host's init.
func becomeSubreaper() {
	const prSetChildSubreaper = 36
	_, _, _ = syscall.RawSyscall(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0)
}

// VerifyGone waits up to timeout for bwrap to be reaped and for every
// process of the sandbox's PID namespace to have exited. It must be called
// after Kill.
func (s *Sandbox) VerifyGone(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		left, err := s.remaining()
		if err == nil && len(left) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return err
			}
			return fmt.Errorf("sandbox processes still running: %v", left)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// remaining lists host pids of the sandbox that have not exited. Exited
// processes (zombies) are reaped when they are the supervisor's children
// and otherwise ignored: they hold no resources and run no code.
func (s *Sandbox) remaining() ([]int, error) {
	select {
	case err := <-s.waitErr:
		s.waitErr <- err
	default:
		return []int{s.PID()}, nil // bwrap not reaped yet
	}
	if s.nsInfo == nil {
		return nil, nil // never got past bwrap setup: no namespace to scan
	}
	pids, err := pidsInNamespace("/proc", fmt.Sprintf("pid:[%d]", s.nsInfo.PID))
	if err != nil {
		return nil, err
	}
	var live []int
	for _, pid := range pids {
		if processState(pid) == "Z" {
			var ws syscall.WaitStatus
			_, _ = syscall.Wait4(pid, &ws, syscall.WNOHANG, nil)
			continue
		}
		live = append(live, pid)
	}
	return live, nil
}

func processState(pid int) string {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return ""
	}
	// pid (comm) S ...: comm may contain spaces and parentheses.
	i := bytes.LastIndexByte(b, ')')
	if i < 0 || i+2 >= len(b) {
		return ""
	}
	return string(b[i+2])
}

// pidsInNamespace scans proc for processes whose PID namespace is ns.
func pidsInNamespace(proc, ns string) ([]int, error) {
	ents, err := os.ReadDir(proc)
	if err != nil {
		return nil, err
	}
	var out []int
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if l, err := os.Readlink(filepath.Join(proc, e.Name(), "ns", "pid")); err == nil && l == ns {
			out = append(out, pid)
		}
	}
	return out, nil
}
