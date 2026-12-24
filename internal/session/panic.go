//go:build !windows

package session

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
)

// Emergency stop (D-016; PLAN 10.1). `gitbox --panic` kills the
// supervisor of every running session of this user at once, with no
// cleanup of its own: bwrap dies with its supervisor, and the sweep that
// follows kills what is left in each session cgroup, removes surviving
// containers and deletes every runtime directory. Workspaces, the
// recovery store and the session journals are kept, so the next start of
// each workspace keeps the interrupted work (PLAN 9.11).

// Killed is one session --panic stopped.
type Killed struct {
	ID  string
	PID int
	Err error // the supervisor could not be confirmed gone
}

// supervisorGrace is how long --panic waits for a killed supervisor to be
// gone before reporting it.
const supervisorGrace = 5 * time.Second

// Panic kills every live session under base and then sweeps all stale
// state, as gitbox --cleanup does.
func Panic(base string, removers map[string]backend.StaleRemover) ([]Killed, []runtimedir.Stale, error) {
	ids, err := runtimedir.List(base)
	if err != nil {
		return nil, nil, err
	}
	var killed []Killed
	for _, id := range ids {
		m, err := runtimedir.ReadMeta(base, id)
		if err != nil || !m.SupervisorAlive() {
			continue // the sweep handles it
		}
		k := Killed{ID: id, PID: m.SupervisorPID}
		k.Err = killSupervisor(m, supervisorGrace)
		killed = append(killed, k)
	}
	stale, err := SweepStale(base, removers)
	return killed, stale, err
}

// killSupervisor sends SIGKILL to the supervisor recorded in m, only if
// that process is still the one that wrote m (same start time) and
// belongs to this user, and waits until it is gone. A pidfd pins the
// process between the check and the signal, so a reused PID is never
// signalled.
func killSupervisor(m runtimedir.Meta, grace time.Duration) error {
	pid := m.SupervisorPID
	fd, perr := pidfdOpen(pid)
	if errors.Is(perr, syscall.ESRCH) {
		return nil
	}
	if perr == nil {
		defer syscall.Close(fd)
	}
	if !runtimedir.ProcessRunning(pid, m.SupervisorStart) {
		return nil // gone, or the PID now belongs to another process
	}
	if uid, err := processUID(pid); err != nil || uid != os.Getuid() {
		return fmt.Errorf("process %d is not this user's", pid)
	}
	var err error
	if perr == nil {
		err = pidfdSendSignal(fd, syscall.SIGKILL)
	} else {
		// No pidfd (kernel before 5.3): the identity was checked just above.
		err = syscall.Kill(pid, syscall.SIGKILL)
	}
	if err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("killing supervisor %d: %w", pid, err)
	}
	deadline := time.Now().Add(grace)
	for runtimedir.ProcessRunning(pid, m.SupervisorStart) {
		if time.Now().After(deadline) {
			return fmt.Errorf("supervisor %d is still running", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil
}

// processUID returns the real user id of pid.
func processUID(pid int) (int, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return -1, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(line, "Uid:"); ok {
			f := strings.Fields(rest)
			if len(f) > 0 {
				return strconv.Atoi(f[0])
			}
		}
	}
	return -1, errors.New("no Uid line")
}

// pidfd_open and pidfd_send_signal have the same numbers on every
// architecture (they were added after the syscall tables were unified).
const (
	sysPidfdSendSignal = 424
	sysPidfdOpen       = 434
)

func pidfdOpen(pid int) (int, error) {
	fd, _, e := syscall.Syscall(sysPidfdOpen, uintptr(pid), 0, 0)
	if e != 0 {
		return -1, e
	}
	return int(fd), nil
}

func pidfdSendSignal(fd int, sig syscall.Signal) error {
	_, _, e := syscall.Syscall6(sysPidfdSendSignal, uintptr(fd), uintptr(sig), 0, 0, 0, 0)
	if e != 0 {
		return e
	}
	return nil
}
