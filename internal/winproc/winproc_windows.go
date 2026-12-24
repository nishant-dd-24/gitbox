// Package winproc starts the programs that Gitbox needs on Windows, Git
// above all. Each runs in a job object of its own, so that nothing it
// starts outlives the step, and gets nothing of Gitbox's but what is
// named: Go passes the standard handles and those listed, always names the
// standard ones (WINDOWS.md F-W16), and Env drops what could point Git
// somewhere else.
package winproc

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

const (
	createSuspended = 0x00000004
	createNoWindow  = 0x08000000

	// maxProcesses is far more than a Git command starts.
	maxProcesses = 256
	// killed is the exit status of a program that Gitbox ended.
	killed = 0x67627831
)

// ErrTimeLimit: the program ran longer than its limit and was ended.
var ErrTimeLimit = errors.New("it did not finish in time and was stopped")

// Run runs c to its end. The end of ctx does not stop it: Git must never
// stop part way through a change to the user's only copy and leave its
// lock files behind (as in Trusted Mode, D-076 and PLAN 18.10), so only
// its time limit does (0 is ten minutes). For the same reason a program
// goes on should Gitbox itself be ended. When c has ended, so has everything it started.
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
	if err := startIn(job, c); err != nil {
		return fmt.Errorf("starting %s: %w", c.Path, err)
	}
	// If the program ends but something it started still holds its output
	// open, Wait gives up on that output after WaitDelay.
	timer := time.AfterFunc(limit, func() { winsys.EndJob(job, killed) })
	err = c.Wait()
	inTime := timer.Stop()
	winsys.EndJob(job, killed) // whatever is left
	var ee *exec.ExitError
	if !inTime && errors.As(err, &ee) && uint32(ee.ExitCode()) == killed {
		return ErrTimeLimit
	}
	return err
}

// startIn starts c as a member of job before it runs its first
// instruction, so that nothing it starts can be outside.
func startIn(job syscall.Handle, c *exec.Cmd) error {
	if c.SysProcAttr == nil {
		c.SysProcAttr = &syscall.SysProcAttr{}
	}
	c.SysProcAttr.CreationFlags |= createSuspended | createNoWindow
	if c.WaitDelay == 0 {
		c.WaitDelay = 5 * time.Second
	}
	if err := c.Start(); err != nil {
		return err
	}
	var err error
	if herr := c.Process.WithHandle(func(h uintptr) { err = winsys.AssignToJob(job, syscall.Handle(h)) }); herr != nil {
		err = herr
	}
	if err == nil {
		err = winsys.ResumeProcess(uint32(c.Process.Pid))
	}
	if err != nil {
		c.Process.Kill()
		c.Wait()
		return fmt.Errorf("job: %w", err)
	}
	return nil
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
