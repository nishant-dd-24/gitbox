//go:build !windows

// Package features reports the isolation capabilities that Gitbox's own
// supervisor provides on top of a backend (egress proxy, fresh pty, rlimits,
// cgroup limits). A capability is reported only when the code enforcing it
// exists in this build and the host supports it (SRS §16.10).
package features

import (
	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
	"github.com/nishant-dd-24/gitbox/internal/profile"
)

// implemented lists supervisor capabilities whose enforcement code is in
// this build. Entries are added in the commit that implements them.
var implemented = profile.NewSet(
	profile.FileLimit, // sandboxinit sets it; bwrap.Verify checks soft and hard
	profile.FreshPTY,  // sandboxinit allocates it inside the sandbox; session never passes host ttys
	profile.Egress,    // egress proxy + __shim; bwrap.Verify checks interfaces, routes and direct reach
	// cgroup.Create writes and reads back the limits; session.Run starts
	// bwrap inside the cgroup and checks placement before verification.
	profile.MemoryLimit,
	profile.PidsLimit,
	profile.CPULimit,
	profile.CgroupKill,
)

// Supervisor returns findings for every supervisor-provided capability.
func Supervisor(f *hostcheck.Facts) []backend.Finding {
	var out []backend.Finding
	report := func(c profile.Capability, hostOK bool, detail string) {
		switch {
		case !implemented.Has(c):
			out = append(out, backend.Finding{Capability: c, OK: false, Detail: "not implemented in this build yet"})
		case !hostOK:
			out = append(out, backend.Finding{Capability: c, OK: false, Detail: detail})
		default:
			out = append(out, backend.Finding{Capability: c, OK: true, Detail: detail})
		}
	}
	report(profile.Egress, true, "network namespace + host-side allowlisting proxy")
	report(profile.FreshPTY, true, "sandbox gets a new pty, never the host terminal")
	report(profile.FileLimit, true, "RLIMIT_NOFILE set before untrusted code")

	cg := f.Cgroup
	cgOK := cg != nil && cg.Mount != "" && (cg.Usable() || cg.SystemdRun)
	detail := cgroupDetail(f)
	report(profile.MemoryLimit, cgOK && cg.Has("memory"), detail)
	report(profile.PidsLimit, cgOK && cg.Has("pids"), detail)
	report(profile.CPULimit, cgOK && cg.Has("cpu"), detail)
	report(profile.CgroupKill, cgOK && cg.HasKill, detail)
	return out
}

func cgroupDetail(f *hostcheck.Facts) string {
	cg := f.Cgroup
	switch {
	case f.CgroupErr != nil:
		return "cgroup discovery failed: " + f.CgroupErr.Error()
	case cg == nil || cg.Mount == "":
		return "no cgroup v2 hierarchy mounted"
	case !cg.Usable() && !cg.SystemdRun:
		return "cgroup " + cg.Path + " is not delegated to you and systemd-run --user is unavailable"
	}
	s := "cgroup v2 at " + cg.Mount
	if cg.Hybrid {
		s += " (hybrid v1/v2)"
	}
	s += ", controllers: "
	if len(cg.Controllers) == 0 {
		s += "none"
	}
	for i, c := range cg.Controllers {
		if i > 0 {
			s += " "
		}
		s += c
	}
	if !cg.Usable() {
		s += "; delegation via systemd-run --user --scope (confirmed at session start)"
	}
	return s
}
