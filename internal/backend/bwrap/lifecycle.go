//go:build !windows

package bwrap

import (
	"context"
	"os"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/sandboxfs"
)

// Detected returns a backend for a bwrap executable already known to be
// usable, without probing (tests, and a supervisor re-executed in a
// systemd scope that has already selected it).
func Detected(path, self string) *Backend {
	return &Backend{path: path, self: self}
}

// Identity implements backend.SessionBackend. The session runs as the
// invoking user; limits come from the supervisor's session cgroup.
func (b *Backend) Identity() backend.Identity {
	return backend.Identity{
		Self: b.self, InsideBinary: InsideBinary, Shell: sandboxfs.ShellFor("/usr"),
		UID: os.Getuid(), GID: os.Getgid(), LimitsBy: backend.LimitsBySupervisor,
	}
}

// Start implements backend.SessionBackend.
func (b *Backend) Start(ctx context.Context, l backend.Launch) (backend.Sandbox, error) {
	sb, err := Start(ctx, StartConfig{
		Bwrap: b.path, NoFile: l.NoFile, Forward: l.Forward, Cgroup: l.Cgroup, Broker: l.Broker,
		PTY: l.PTY, Debugging: l.Debugging, Stdin: l.Stdin, Stdout: l.Stdout, Stderr: l.Stderr,
		Spec: Spec{
			Self: b.self, Workspace: l.Workspace, WorkspaceRO: l.WorkspaceReadOnly, Etc: l.Etc, ExtraRO: l.ExtraRO,
			TmpfsBytes: l.TmpfsBytes, Env: l.Env, Sockets: l.Sockets, Command: l.Command,
		},
	})
	if err != nil {
		return nil, err
	}
	return sb, nil
}

// terminateTimeout bounds waiting for the sandbox's processes to go.
const terminateTimeout = 5 * time.Second

// Terminate implements backend.Sandbox.
func (s *Sandbox) Terminate() error {
	s.Kill()
	return s.VerifyGone(terminateTimeout)
}
