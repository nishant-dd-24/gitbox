//go:build !windows

package cli

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/cgroup"
	"github.com/nishant-dd-24/gitbox/internal/profile"
)

// scopeEnv marks a supervisor that already runs in the transient systemd
// scope, so it never re-executes a second time.
const scopeEnv = "GITBOX_SCOPE"

// cgroupPlan is what the CLI does about resource limits.
type cgroupPlan int

const (
	cgroupNone   cgroupPlan = iota // run without cgroup limits (announced)
	cgroupUse                      // the current cgroup is delegated: use it
	cgroupReexec                   // re-execute under systemd-run --user --scope
)

// planCgroups decides how a session gets its limits (DESIGN §9). caps are
// the selected backend's capabilities, which already account for
// systemd-run being available.
func planCgroups(caps profile.Set, info *cgroup.Info, inScope bool) (cgroupPlan, error) {
	for _, c := range []profile.Capability{profile.MemoryLimit, profile.PidsLimit, profile.CPULimit} {
		if !caps.Has(c) {
			return cgroupNone, nil
		}
	}
	switch {
	case info != nil && info.Usable():
		return cgroupUse, nil
	case inScope:
		return cgroupNone, errors.New("the systemd user scope did not give Gitbox a delegated cgroup")
	case info != nil && info.SystemdRun:
		return cgroupReexec, nil
	}
	return cgroupNone, errors.New("no delegated cgroup and no systemd user manager")
}

// probeScope checks that the systemd user manager will really start a
// delegated scope, by starting one that runs /bin/true. Finding
// systemd-run and a user bus does not prove that: the manager can be
// missing or refuse. Replaced in tests.
var probeScope = func() error {
	run, err := exec.LookPath("systemd-run")
	if err != nil {
		return err
	}
	tr, err := exec.LookPath("true")
	if err != nil {
		return err
	}
	out, err := exec.Command(run, "--user", "--scope", "--quiet", "--collect",
		"--property=Delegate=yes", "--", tr).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("systemd-run --user --scope failed: %s", msg)
	}
	return nil
}

// reexecInScope replaces this process with the same command inside a
// transient systemd user scope with cgroup delegation. Nothing is
// enabled or installed: the scope exists while Gitbox runs and is removed
// when it exits.
func reexecInScope(self string, args []string) error {
	run, err := exec.LookPath("systemd-run")
	if err != nil {
		return err
	}
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return err
	}
	argv := []string{run, "--user", "--scope", "--quiet", "--collect",
		"--unit=gitbox-" + hex.EncodeToString(b[:]), "--property=Delegate=yes", "--", self}
	argv = append(argv, args...)
	env := append(os.Environ(), scopeEnv+"=1")
	return fmt.Errorf("systemd-run: %w", syscall.Exec(run, argv, env))
}
