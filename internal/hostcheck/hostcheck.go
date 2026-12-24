//go:build !windows

// Package hostcheck gathers host facts that do not depend on a particular
// backend: architecture, kernel, namespace sysctls, cgroup v2 delegation and
// the memory-backed runtime directory (SRS §3.2). Facts are read from the
// running system; nothing is inferred from the distribution or kernel
// version.
package hostcheck

import (
	"os"
	"runtime"
	"strings"
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/cgroup"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
)

// Facts is a snapshot of host properties.
type Facts struct {
	Arch          string
	ArchSupported bool // x86_64 is supported; arm64 is planned
	ArchNote      string
	Kernel        string
	UID           int
	IsRoot        bool

	MaxUserNS           int // user.max_user_namespaces, -1 if unknown
	UnprivUsernsClone   int // kernel.unprivileged_userns_clone (Debian), -1 if absent
	AppArmorRestrictsNS int // kernel.apparmor_restrict_unprivileged_userns (Ubuntu), -1 if absent

	Cgroup    *cgroup.Info
	CgroupErr error

	RuntimeBase       string
	RuntimeCandidates []runtimedir.Candidate
	RuntimeErr        error
}

// Gather reads all facts. It never fails as a whole; individual errors are
// recorded in the corresponding fields.
func Gather() *Facts {
	f := &Facts{
		Arch:   runtime.GOARCH,
		UID:    os.Getuid(),
		IsRoot: os.Geteuid() == 0,
	}
	switch f.Arch {
	case "amd64":
		f.ArchSupported = true
	case "arm64":
		f.ArchNote = "arm64 is planned but not yet tested"
	default:
		f.ArchNote = "unsupported architecture"
	}
	var u syscall.Utsname
	if err := syscall.Uname(&u); err == nil {
		f.Kernel = utsString(u.Release[:])
	}
	f.MaxUserNS = readInt("/proc/sys/user/max_user_namespaces")
	f.UnprivUsernsClone = readInt("/proc/sys/kernel/unprivileged_userns_clone")
	f.AppArmorRestrictsNS = readInt("/proc/sys/kernel/apparmor_restrict_unprivileged_userns")
	f.Cgroup, f.CgroupErr = cgroup.Discover()
	f.RuntimeBase, f.RuntimeCandidates, f.RuntimeErr = runtimedir.Base()
	return f
}

func utsString(b []int8) string {
	var sb strings.Builder
	for _, c := range b {
		if c == 0 {
			break
		}
		sb.WriteByte(byte(c))
	}
	return sb.String()
}

func readInt(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return -1
	}
	n := 0
	s := strings.TrimSpace(string(b))
	if s == "" {
		return -1
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return -1
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// UserNSHint explains why unprivileged user namespaces may be blocked.
// It is advisory; the backend probe is authoritative.
func (f *Facts) UserNSHint() string {
	var hints []string
	if f.MaxUserNS == 0 {
		hints = append(hints, "user.max_user_namespaces is 0")
	}
	if f.UnprivUsernsClone == 0 {
		hints = append(hints, "kernel.unprivileged_userns_clone is 0")
	}
	if f.AppArmorRestrictsNS == 1 {
		hints = append(hints, "kernel.apparmor_restrict_unprivileged_userns is 1 (bwrap needs an AppArmor profile that allows user namespaces; gitbox --apparmor-profile writes one)")
	}
	return strings.Join(hints, "; ")
}
