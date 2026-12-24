//go:build !windows

package trusted

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

// stepCommand makes the process of a local step that may write: the
// user's git, or Gitbox's Git helper running it. It runs in its own
// process group and is not stopped when ctx is cancelled (a quit, or
// SIGINT, SIGTERM or SIGHUP to Gitbox), so that Git never stops part way through
// a change to the user's only copy and leaves its lock files behind
// (PLAN 18.10). Only the step's own time limit ends it, and then the
// whole group, so no process of the step outlives it (D-076). The
// returned context ends at the time limit; its cancel releases the timer.
func stepCommand(ctx context.Context, limit time.Duration, name string, args ...string) (*exec.Cmd, context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
	c := exec.CommandContext(ctx, name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 10 * time.Second
	return c, ctx, cancel
}

// localStepLimit bounds one local step.
const localStepLimit = 10 * time.Minute
