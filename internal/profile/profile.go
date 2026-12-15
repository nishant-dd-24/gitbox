// Package profile defines Gitbox's security profiles and the capabilities
// each one requires (SRS §6.1, §6.7; DESIGN §4; DECISIONS D-005).
package profile

import (
	"fmt"
	"sort"
	"strings"
)

// Capability is one isolation property a backend can enforce on a host.
type Capability string

const (
	UserNS       Capability = "userns"           // separate user namespace
	MountNS      Capability = "mountns"          // separate mount namespace
	PIDNS        Capability = "pidns"            // separate PID namespace
	NetNS        Capability = "netns"            // separate network namespace (loopback only)
	IPCNS        Capability = "ipcns"            // separate IPC namespace
	UTSNS        Capability = "utsns"            // separate UTS namespace
	NoNewPrivs   Capability = "no-new-privs"     // PR_SET_NO_NEW_PRIVS
	NoCaps       Capability = "no-capabilities"  // empty effective and bounding sets
	NoNestedUser Capability = "no-nested-userns" // sandbox cannot create user namespaces
	SysFilter    Capability = "syscall-filter"   // Gitbox's seccomp filter in force (D-035)
	TmpfsSize    Capability = "tmpfs-size"       // size-limited tmpfs mounts
	FileLimit    Capability = "rlimit-nofile"    // open-file limit
	Unprivileged Capability = "unprivileged"     // runtime not setuid/rootful
	Egress       Capability = "controlled-egress"
	RuntimeDir   Capability = "memory-runtime-dir" // memory-backed 0700 session dir
	MemoryLimit  Capability = "cgroup-memory"
	PidsLimit    Capability = "cgroup-pids"
	CPULimit     Capability = "cgroup-cpu"
	CgroupKill   Capability = "cgroup-kill" // kernel-managed tree kill
	FreshPTY     Capability = "fresh-pty"   // sandbox never gets the host tty
)

// Set is a set of capabilities.
type Set map[Capability]bool

// NewSet builds a set.
func NewSet(cs ...Capability) Set {
	s := Set{}
	for _, c := range cs {
		s[c] = true
	}
	return s
}

// Has reports whether c is in s.
func (s Set) Has(c Capability) bool { return s[c] }

// Sorted returns the members in a stable order.
func (s Set) Sorted() []Capability {
	out := make([]Capability, 0, len(s))
	for c, ok := range s {
		if ok {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Name identifies a profile.
type Name string

const (
	Strict   Name = "strict"
	Standard Name = "standard"
)

// base is required by every profile. No profile relaxes these.
var base = []Capability{
	UserNS, MountNS, PIDNS, NetNS, IPCNS, UTSNS,
	NoNewPrivs, NoCaps, NoNestedUser, SysFilter,
	TmpfsSize, FileLimit, Unprivileged, Egress, RuntimeDir, FreshPTY,
}

// resource are the cgroup-backed limits.
var resource = []Capability{MemoryLimit, PidsLimit, CPULimit, CgroupKill}

// Profile is a named set of requirements.
type Profile struct {
	Name Name
	// Required capabilities: missing any one refuses the session.
	Required Set
	// BestEffort capabilities are applied when available; each missing one
	// is reported as NOT ENFORCED at startup. Only Standard has any.
	BestEffort Set
}

// Get returns the named profile.
func Get(n Name) (Profile, error) {
	switch n {
	case Strict:
		return Profile{Name: Strict, Required: NewSet(append(append([]Capability{}, base...), resource...)...), BestEffort: Set{}}, nil
	case Standard:
		return Profile{Name: Standard, Required: NewSet(base...), BestEffort: NewSet(resource...)}, nil
	}
	return Profile{}, fmt.Errorf("unknown security profile %q", n)
}

// Verdict is the result of checking a profile against available capabilities.
type Verdict struct {
	Profile    Name
	Missing    []Capability // required but unavailable: session must not start
	Unenforced []Capability // best-effort and unavailable: must be announced
}

// OK reports whether a session may start.
func (v Verdict) OK() bool { return len(v.Missing) == 0 }

// String summarises the verdict.
func (v Verdict) String() string {
	if !v.OK() {
		return fmt.Sprintf("profile %s: NOT SATISFIED, missing %s", v.Profile, join(v.Missing))
	}
	if len(v.Unenforced) > 0 {
		return fmt.Sprintf("profile %s: satisfied; NOT ENFORCED: %s", v.Profile, join(v.Unenforced))
	}
	return fmt.Sprintf("profile %s: satisfied", v.Profile)
}

func join(cs []Capability) string {
	s := make([]string, len(cs))
	for i, c := range cs {
		s[i] = string(c)
	}
	return strings.Join(s, ", ")
}

// Evaluate checks have against p.
func (p Profile) Evaluate(have Set) Verdict {
	v := Verdict{Profile: p.Name}
	for _, c := range p.Required.Sorted() {
		if !have.Has(c) {
			v.Missing = append(v.Missing, c)
		}
	}
	for _, c := range p.BestEffort.Sorted() {
		if !have.Has(c) {
			v.Unenforced = append(v.Unenforced, c)
		}
	}
	return v
}
