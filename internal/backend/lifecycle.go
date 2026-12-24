//go:build !windows

package backend

import (
	"context"
	"errors"
	"fmt"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"os"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/sandboxfs"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

// The session lifecycle every backend implements (SRS §5.1, D-037):
// Detect and Capabilities (above), then Prepare, Start, Verify, Proceed,
// Terminate. The session manager drives these through the interfaces
// below and holds no code for a particular backend.

// LimitsBy says who applies a session's memory, process and CPU limits.
type LimitsBy int

const (
	// LimitsByBackend: the backend applies the limits in Launch.Limits
	// itself (container engines).
	LimitsByBackend LimitsBy = iota
	// LimitsBySupervisor: the supervisor creates the session cgroup and
	// the backend starts the sandbox inside it (Launch.Cgroup).
	LimitsBySupervisor
)

// Identity is what the supervisor needs to know about a backend before it
// prepares a session: where the gitbox binary is inside, which shell the
// sandbox has, which uid and gid the session runs as inside, and who
// applies the limits.
type Identity struct {
	Self         string // gitbox executable on the host, bound into the sandbox
	InsideBinary string // its path inside
	Shell        string // login shell inside
	UID, GID     int    // the session's ids inside
	LimitsBy     LimitsBy
}

// Limits are resource limits a backend applies itself. A zero field is
// not requested (the profile allowed running without it).
type Limits struct {
	MemoryMiB int
	CPUs      float64
	Pids      int
}

// ErrNoDescriptorPassing is returned by a backend that cannot give the
// sandbox an inherited control socket (Launch.Broker).
var ErrNoDescriptorPassing = errors.New("this backend cannot pass a descriptor into the sandbox")

// Launch describes one session's sandbox. Paths are on the host.
type Launch struct {
	ID        string // session id
	RunDir    string // the session's private runtime directory
	Workspace string // bound read-write at /workspace
	// WorkspaceReadOnly binds /workspace read-only instead (the recovery
	// file lister, D-046).
	WorkspaceReadOnly bool
	Etc               []sandboxfs.EtcFile // generated /etc files
	ExtraRO           []string            // extra read-only host paths
	Sockets           map[string]string   // inside path -> host socket
	Forward           []string            // loopback ports forwarded to Sockets
	// Broker is the sandbox's end of a service's control socket, reached
	// through a "fd:7" forward instead of a socket path (fdpass, D-078 b).
	// Only bwrap passes it; a container backend refuses a launch with it.
	Broker  *os.File
	Env     map[string]string
	Command []string
	// TmpfsBytes bounds each writable tmpfs; NoFile is RLIMIT_NOFILE.
	TmpfsBytes int64
	NoFile     uint64
	// Cgroup is the session cgroup directory (LimitsBySupervisor only).
	Cgroup *os.File
	// Limits are applied by the backend (LimitsByBackend only).
	Limits Limits
	// PTY makes the sandbox allocate its terminal and pass the master
	// back; Stdin, Stdout and Stderr then carry only the backend's own
	// messages.
	PTY bool
	// Debugging lets ptrace and process_vm_* through the sandbox's
	// system call filter (`--allow-debugging`, D-038).
	Debugging             bool
	Stdin, Stdout, Stderr *os.File
}

// Sandbox is a started sandbox whose command has not run yet.
type Sandbox interface {
	// Verify checks the in-sandbox report against the contract. An
	// error wraps ErrVerification when the sandbox is not acceptable.
	Verify() (verify.Findings, error)
	// Proceed lets the command run; only after a successful Verify.
	Proceed() error
	// ReceivePTY and PTYReady complete the terminal hand-over (Launch.PTY).
	ReceivePTY(timeout time.Duration) (*os.File, error)
	PTYReady() error
	// Wait returns the command's exit status.
	Wait() (int, error)
	// PID is the host process the backend started.
	PID() int
	// Terminate kills everything in the sandbox and returns an error
	// unless it has confirmed that nothing is left.
	Terminate() error
}

// StaleRemover is implemented by a backend whose sandbox can outlive a
// killed supervisor (D-034 k). RemoveStale removes what is left of the
// dead session and reports an error unless it is gone.
type StaleRemover interface {
	RemoveStale(ctx context.Context, session string) error
}

// SessionBackend is a backend that can run sessions.
type SessionBackend interface {
	Backend
	// Identity is valid after a successful Detect.
	Identity() Identity
	// Start launches the sandbox. The command waits for Proceed.
	Start(ctx context.Context, l Launch) (Sandbox, error)
}

// ErrVerification is returned when a sandbox does not match the contract.
var ErrVerification = errors.New("sandbox verification failed")

// Describe formats verification findings for the user, failures first.
func Describe(f verify.Findings) string {
	var b strings.Builder
	for _, x := range f {
		if !x.OK {
			fmt.Fprintf(&b, "  FAIL %s: %s\n", textsafe.Line(x.Check, 0), textsafe.Line(x.Detail, 0))
		}
	}
	for _, x := range f {
		if x.OK {
			fmt.Fprintf(&b, "  ok   %s: %s\n", textsafe.Line(x.Check, 0), textsafe.Line(x.Detail, 0))
		}
	}
	return b.String()
}
