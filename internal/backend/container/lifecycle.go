//go:build !windows

package container

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
)

// Shell is the login shell in a container session; the runtime image
// (contrib/container) provides it.
const Shell = "/bin/bash"

// Identity implements backend.SessionBackend. Under Podman the session
// keeps the user's uid (--userns keep-id); under rootless Docker it is
// uid 0 of the engine's namespace, which is the user on the host (D-034 g).
// The engine applies the limits.
func (b *Backend) Identity() backend.Identity {
	id := backend.Identity{
		Self: b.self, InsideBinary: InsideBinary, Shell: Shell,
		UID: os.Getuid(), GID: os.Getgid(), LimitsBy: backend.LimitsByBackend,
	}
	if b.RootAs() >= 0 {
		id.UID, id.GID = 0, 0
	}
	return id
}

// Start implements backend.SessionBackend.
func (b *Backend) Start(ctx context.Context, l backend.Launch) (backend.Sandbox, error) {
	if l.Broker != nil {
		return nil, fmt.Errorf("%s: %w", b.Kind, backend.ErrNoDescriptorPassing)
	}
	sb, err := Start(ctx, StartConfig{
		Engine: b.path, Run: b.Run, RunDir: l.RunDir, Env: l.Env,
		NoFile: l.NoFile, PTY: l.PTY, Debugging: l.Debugging, Forward: l.Forward, RootAs: b.RootAs(),
		Stdin: l.Stdin, Stdout: l.Stdout, Stderr: l.Stderr,
		Spec: Spec{
			Kind: b.Kind, Image: b.Image, Name: "gitbox-" + l.ID, Label: l.ID,
			Self: b.self, Workspace: l.Workspace, WorkspaceRO: l.WorkspaceReadOnly, Etc: l.Etc,
			ExtraRO: l.ExtraRO, Sockets: l.Sockets,
			TmpfsBytes: l.TmpfsBytes, UID: os.Getuid(), GID: os.Getgid(),
			MemoryMiB: l.Limits.MemoryMiB, CPUs: l.Limits.CPUs, Pids: l.Limits.Pids,
			Command: l.Command,
		},
	})
	if err != nil {
		return nil, err
	}
	return sb, nil
}

// PID is the engine client process (`docker run`/`podman run`).
func (s *Sandbox) PID() int { return s.cmd.Process.Pid }

// terminateTimeout bounds waiting for the engine to remove the container.
const terminateTimeout = 15 * time.Second

// Terminate implements backend.Sandbox.
func (s *Sandbox) Terminate() error {
	s.Kill()
	return s.VerifyGone(terminateTimeout)
}
