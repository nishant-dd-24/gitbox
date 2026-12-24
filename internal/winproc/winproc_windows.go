// Package winproc starts the programs that Gitbox needs on Windows, Git
// above all. Each runs in a job object of its own, so that nothing it
// starts outlives the step, and gets nothing of Gitbox's but the standard
// handles, which are always named (WINDOWS.md F-W16). Env drops what could
// point Git somewhere else.
package winproc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

const (
	// maxProcesses is far more than a Git command starts.
	maxProcesses = 256
	// killed is the exit status of a program that Gitbox ended.
	killed = 0x67627831
	// patience is how long something that a program started may hold its
	// output open once it has ended itself.
	patience = 5 * time.Second
	// errPipeClosing is ERROR_NO_DATA: nobody reads any more.
	errPipeClosing = syscall.Errno(232)
)

// ErrTimeLimit: the program ran longer than its limit and was ended.
var ErrTimeLimit = errors.New("it did not finish in time and was stopped")

// Run runs c to its end. The end of ctx does not stop it: Git must never
// stop part way through a change to the user's only copy and leave its
// lock files behind (as in Trusted Mode, D-076 and PLAN 18.10), so only
// its time limit does (0 is ten minutes). For the same reason a program
// goes on should Gitbox itself be ended. When c has ended, so has
// everything it started. c gives the program, its arguments, folder,
// environment and standard streams; it is refused if it asks for more.
func Run(ctx context.Context, c *exec.Cmd, limit time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err // not even started
	}
	if limit == 0 {
		limit = 10 * time.Minute
	}
	job, err := winsys.CreateJob(winsys.JobActiveProcesses|winsys.JobNoErrorDialogs, maxProcesses, 0)
	if err != nil {
		return fmt.Errorf("starting %s: job: %w", c.Path, err)
	}
	defer syscall.CloseHandle(job)
	p, err := start(job, c)
	if err != nil {
		return fmt.Errorf("starting %s: %w", c.Path, err)
	}
	timer := time.AfterFunc(limit, func() { winsys.EndJob(job, killed) })
	err = p.wait(job)
	inTime := timer.Stop()
	winsys.EndJob(job, killed) // whatever is left
	var ee *exec.ExitError
	if !inTime && errors.As(err, &ee) && uint32(ee.ExitCode()) == killed {
		return ErrTimeLimit
	}
	return err
}

// running is a program that was started, and the copying of what it reads
// and writes.
type running struct {
	process *os.Process
	copies  int
	copied  chan error
}

// start starts c as a member of job. Windows puts it there when it makes
// the process: with a moment in between, a Gitbox that is killed then would
// leave a process that never runs and never ends.
func start(job syscall.Handle, c *exec.Cmd) (*running, error) {
	switch {
	case c.Err != nil:
		return nil, c.Err
	case !filepath.IsAbs(c.Path):
		return nil, errors.New("not an absolute path")
	case c.SysProcAttr != nil || c.ExtraFiles != nil || c.Cancel != nil:
		return nil, errors.New("this command asks for more than winproc does")
	}
	var (
		theirs []syscall.Handle // the program's: it has its own once it runs
		pipes  []*os.File       // this process's ends
		copies []func() error
		begun  bool
	)
	defer func() {
		for _, h := range theirs {
			syscall.CloseHandle(h)
		}
		if !begun {
			for _, f := range pipes {
				f.Close()
			}
		}
	}()
	give := func(f *os.File) (h syscall.Handle, err error) {
		me, err := syscall.GetCurrentProcess()
		if err != nil {
			return 0, err
		}
		if err := syscall.DuplicateHandle(me, syscall.Handle(f.Fd()), me, &h, 0, true, syscall.DUPLICATE_SAME_ACCESS); err != nil {
			return 0, err
		}
		theirs = append(theirs, h)
		return h, nil
	}
	// piped gives the program one end of a pipe, which it reads or writes.
	piped := func(reads bool, copy func(mine *os.File) error) (syscall.Handle, error) {
		r, w, err := os.Pipe()
		if err != nil {
			return 0, err
		}
		mine, other := r, w
		if reads {
			mine, other = w, r
		}
		pipes = append(pipes, mine)
		copies = append(copies, func() error { defer mine.Close(); return copy(mine) })
		defer other.Close()
		return give(other)
	}
	nothing := func() (syscall.Handle, error) {
		f, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		return give(f)
	}
	writer := func(to io.Writer) (syscall.Handle, error) {
		if to == nil {
			return nothing()
		}
		if f, ok := to.(*os.File); ok {
			return give(f)
		}
		return piped(false, func(mine *os.File) error { _, err := io.Copy(to, mine); return err })
	}
	p := &winsys.Program{Path: c.Path, Dir: c.Dir, Env: c.Environ(), Job: job, HiddenConsole: true}
	if len(c.Args) > 0 {
		p.Args = c.Args[1:]
	}
	var err error
	if f, ok := c.Stdin.(*os.File); ok {
		p.Stdin, err = give(f)
	} else if c.Stdin == nil {
		p.Stdin, err = nothing()
	} else {
		p.Stdin, err = piped(true, func(mine *os.File) error {
			// A program may end without reading all of it.
			if _, err := io.Copy(mine, c.Stdin); !errors.Is(err, syscall.ERROR_BROKEN_PIPE) && !errors.Is(err, errPipeClosing) {
				return err
			}
			return nil
		})
	}
	if err == nil {
		p.Stdout, err = writer(c.Stdout)
	}
	if err == nil && c.Stdout != nil && same(c.Stdout, c.Stderr) {
		p.Stderr = p.Stdout // one writer cannot take two at a time
	} else if err == nil {
		p.Stderr, err = writer(c.Stderr)
	}
	if err != nil {
		return nil, err
	}
	h, pid, err := winsys.Spawn(p)
	if err != nil {
		return nil, err
	}
	// While h is open, no other process gets this number.
	defer syscall.CloseHandle(h)
	r := &running{copies: len(copies), copied: make(chan error, len(copies))}
	if r.process, err = os.FindProcess(int(pid)); err != nil {
		winsys.EndJob(job, killed)
		return nil, err
	}
	begun = true
	for _, f := range copies {
		go func() { r.copied <- f() }()
	}
	return r, nil
}

// same is whether a and b are one writer. Some kinds cannot be compared.
func same(a, b io.Writer) bool {
	defer func() { recover() }()
	return a == b
}

// wait waits for the program's end and for what it wrote. Something that it
// started may hold its output open for longer: that ends after patience.
func (r *running) wait(job syscall.Handle) error {
	state, err := r.process.Wait()
	if err == nil && !state.Success() {
		err = &exec.ExitError{ProcessState: state}
	}
	late := time.AfterFunc(patience, func() { winsys.EndJob(job, killed) })
	for range r.copies {
		if e := <-r.copied; err == nil {
			err = e
		}
	}
	if !late.Stop() && err == nil {
		err = exec.ErrWaitDelay
	}
	return err
}

// dropped are the variables by which programs other than Git's own (its
// GIT_ ones all go) change what Git does or whom it asks.
var dropped = []string{"SSH_ASKPASS", "SSH_ASKPASS_REQUIRE", "GCM_", "XDG_CONFIG_HOME", "HOME", "HOMEDRIVE", "HOMEPATH",
	"EDITOR", "VISUAL", "PAGER", "LESS", "BASH_ENV", "ENV", "PERL5LIB", "PERL5OPT", "CURL_HOME", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"}

// Env is env for a Git command: without any of Git's variables, without
// those that make it start something else, and with set, given as
// NAME=VALUE.
func Env(env []string, set ...string) []string {
	out := make([]string, 0, len(env)+len(set))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		name = strings.ToUpper(name) // names of variables have no case
		drop := strings.HasPrefix(name, "GIT_")
		for _, d := range dropped {
			drop = drop || name == d || strings.HasSuffix(d, "_") && strings.HasPrefix(name, d)
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return append(out, set...)
}
