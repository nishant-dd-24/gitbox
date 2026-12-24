//go:build !windows

package verify

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/sysfilter"
)

// Finding is one check result.
type Finding struct {
	Check  string
	OK     bool
	Detail string
}

// Findings is a list of results.
type Findings []Finding

// Failed returns the failing findings.
func (fs Findings) Failed() Findings {
	var out Findings
	for _, f := range fs {
		if !f.OK {
			out = append(out, f)
		}
	}
	return out
}

// Err returns an error listing every failure, or nil.
func (fs Findings) Err() error {
	bad := fs.Failed()
	if len(bad) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("security verification failed:")
	for _, f := range bad {
		fmt.Fprintf(&b, "\n  %s: %s", f.Check, f.Detail)
	}
	return fmt.Errorf("%s", b.String())
}

func ok(check, detail string) Finding  { return Finding{check, true, detail} }
func bad(check, detail string) Finding { return Finding{check, false, detail} }

// HostNamespaces reads the caller's namespace links.
func HostNamespaces() (map[string]string, error) {
	out := map[string]string{}
	for _, ns := range NamespaceKinds {
		l, err := os.Readlink("/proc/self/ns/" + ns)
		if err != nil {
			return nil, err
		}
		out[ns] = l
	}
	return out, nil
}

// CheckNamespaces requires every namespace in want to differ from the host.
func CheckNamespaces(r *Report, host map[string]string, want []string) Findings {
	var out Findings
	for _, ns := range want {
		in, h := r.Namespaces[ns], host[ns]
		switch {
		case in == "" || h == "":
			out = append(out, bad("ns-"+ns, "namespace could not be read"))
		case in == h:
			out = append(out, bad("ns-"+ns, "sandbox shares the host "+ns+" namespace "+h))
		default:
			out = append(out, ok("ns-"+ns, in+" != host "+h))
		}
	}
	return out
}

// CheckPrivileges requires empty capability sets and no_new_privs.
func CheckPrivileges(r *Report) Findings {
	var out Findings
	for _, k := range []string{"CapInh", "CapPrm", "CapEff", "CapBnd", "CapAmb"} {
		v, present := r.Status[k]
		if !present {
			out = append(out, bad("caps-"+k, "not reported"))
		} else if strings.Trim(v, "0") != "" {
			out = append(out, bad("caps-"+k, "capability set not empty: "+v))
		} else {
			out = append(out, ok("caps-"+k, "empty"))
		}
	}
	if r.Status["NoNewPrivs"] == "1" {
		out = append(out, ok("no-new-privs", "set"))
	} else {
		out = append(out, bad("no-new-privs", "NoNewPrivs="+r.Status["NoNewPrivs"]))
	}
	return out
}

// CheckUID refuses uid 0 inside the sandbox, unless rootAs >= 0 and the
// sandbox's user namespace maps its uid 0 to exactly that host uid and
// nothing else to it (rootless Docker, DECISIONS D-034 g). Such a uid 0
// is the invoking user and holds no capabilities (CheckPrivileges).
func CheckUID(r *Report, rootAs int) Finding {
	if r.UID != 0 {
		return ok("uid", fmt.Sprintf("uid %d", r.UID))
	}
	if rootAs < 0 {
		return bad("uid", "sandbox runs as uid 0")
	}
	var zero, total int
	for _, line := range strings.Split(strings.TrimSpace(r.UIDMap), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			return bad("uid", fmt.Sprintf("unreadable uid_map line %q", line))
		}
		in, err1 := strconv.Atoi(f[0])
		out, err2 := strconv.Atoi(f[1])
		n, err3 := strconv.Atoi(f[2])
		if err1 != nil || err2 != nil || err3 != nil || n < 1 {
			return bad("uid", fmt.Sprintf("unreadable uid_map line %q", line))
		}
		total++
		if out <= rootAs && rootAs < out+n {
			if in != 0 || out != rootAs || n != 1 {
				return bad("uid", fmt.Sprintf("host uid %d is mapped by %q, not as uid 0 alone", rootAs, line))
			}
			zero++
		} else if in == 0 {
			return bad("uid", fmt.Sprintf("uid 0 maps to host uid %d, not to %d", out, rootAs))
		}
	}
	if zero != 1 || total == 0 {
		return bad("uid", fmt.Sprintf("uid 0 is not mapped to host uid %d (uid_map %q)", rootAs, r.UIDMap))
	}
	return ok("uid", fmt.Sprintf("uid 0 of a user namespace, mapped to host uid %d only", rootAs))
}

// CheckSyscallFilter requires a seccomp filter (Seccomp: 2) that gives
// Gitbox's filter's answer, as installed with o, to every probe call, and
// whose program hashes to that filter's (D-035, D-038). The answers show
// the calls are refused; the hash shows the filter is Gitbox's and was
// built with o, which the answers cannot tell apart when the kernel would
// refuse a call anyway.
func CheckSyscallFilter(r *Report, o sysfilter.Options) Finding {
	if r.Status["Seccomp"] != "2" {
		return bad("syscall-filter", "no seccomp filter (Seccomp="+r.Status["Seccomp"]+")")
	}
	want := sysfilter.ExpectedFor(o)
	var wrong []string
	for _, name := range sortedNames(want) {
		if got := r.Syscalls[name]; got != want[name] {
			if got == "" {
				got = "not reported"
			}
			wrong = append(wrong, name+": "+got)
		}
	}
	if len(wrong) > 0 {
		return bad("syscall-filter", "not filtered: "+strings.Join(wrong, ", "))
	}
	hash, err := sysfilter.Hash(o)
	if err != nil {
		return bad("syscall-filter", err.Error())
	}
	if r.FilterHash != hash {
		got := r.FilterHash
		if got == "" {
			got = "none reported"
		}
		return bad("syscall-filter", "filter is not Gitbox's: hash "+got+", want "+hash)
	}
	return ok("syscall-filter", fmt.Sprintf("seccomp filter %s in force (%d probes blocked)", hash[:12], len(want)))
}

func sortedNames(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// CheckNestedUserNS requires nested user namespaces to be blocked.
func CheckNestedUserNS(r *Report) Finding {
	if strings.HasPrefix(r.NestedUser, "blocked") {
		return ok("nested-userns", r.NestedUser)
	}
	return bad("nested-userns", "nested user namespace creation "+r.NestedUser)
}

// CheckNetwork requires loopback to be the only interface.
func CheckNetwork(r *Report) Finding {
	if len(r.Interfaces) == 1 && r.Interfaces[0] == "lo" {
		return ok("net-interfaces", "only lo")
	}
	return bad("net-interfaces", "interfaces present: "+strings.Join(r.Interfaces, ","))
}

// CheckRoutes requires that no route leads through a non-loopback device.
func CheckRoutes(r *Report) Finding {
	if len(r.Routes) == 0 {
		return ok("net-routes", "no routes outside lo")
	}
	return bad("net-routes", "routes present: "+strings.Join(r.Routes, "; "))
}

// CheckDirectEgress requires every direct connection attempt to a public
// address to have failed.
func CheckDirectEgress(r *Report) Finding {
	if len(r.DirectDial) == 0 {
		return bad("net-direct", "direct connections not tested")
	}
	var reached []string
	for a, res := range r.DirectDial {
		if !strings.HasPrefix(res, "failed: ") {
			reached = append(reached, a)
		}
	}
	if len(reached) > 0 {
		sort.Strings(reached)
		return bad("net-direct", "reached directly: "+strings.Join(reached, ", "))
	}
	return ok("net-direct", fmt.Sprintf("%d public addresses unreachable", len(r.DirectDial)))
}

// CheckPids requires the sandbox to see at most max processes.
func CheckPids(r *Report, max int) Finding {
	if len(r.Pids) == 0 {
		return bad("pid-visibility", "no processes visible: /proc not mounted?")
	}
	if len(r.Pids) > max {
		return bad("pid-visibility", fmt.Sprintf("%d processes visible (max %d): host PID namespace?", len(r.Pids), max))
	}
	return ok("pid-visibility", fmt.Sprintf("%d processes visible", len(r.Pids)))
}

// CheckTmpfsSize requires each path's size to be at most limit bytes.
func CheckTmpfsSize(r *Report, limits map[string]uint64) Findings {
	var out Findings
	for p, lim := range limits {
		got, present := r.TmpfsSizes[p]
		switch {
		case !present:
			out = append(out, bad("tmpfs-size "+p, "not measured"))
		case got == 0 || got > lim:
			out = append(out, bad("tmpfs-size "+p, fmt.Sprintf("size %d exceeds limit %d", got, lim)))
		default:
			out = append(out, ok("tmpfs-size "+p, fmt.Sprintf("%d bytes", got)))
		}
	}
	return out
}

// CheckCollectErrors fails if Collect could not read something.
func CheckCollectErrors(r *Report) Finding {
	if len(r.Errors) > 0 {
		return bad("collect", strings.Join(r.Errors, "; "))
	}
	return ok("collect", "all state readable")
}

// CheckCoreLimit requires RLIMIT_CORE to be 0, soft and hard: nothing in
// the sandbox writes a core dump, to the workspace or to a host-side core
// handler (D-036).
func CheckCoreLimit(r *Report) Finding {
	if r.Core != [2]uint64{0, 0} {
		return bad("rlimit-core", fmt.Sprintf("soft %d hard %d, want 0", r.Core[0], r.Core[1]))
	}
	return ok("rlimit-core", "0")
}

// CheckFileLimit requires both RLIMIT_NOFILE values to be at most max, so
// the sandbox cannot raise its own limit.
func CheckFileLimit(r *Report, max uint64) Finding {
	if r.NoFile[0] == 0 || r.NoFile[0] > max || r.NoFile[1] > max {
		return bad("rlimit-nofile", fmt.Sprintf("soft %d hard %d, want both <= %d", r.NoFile[0], r.NoFile[1], max))
	}
	return ok("rlimit-nofile", fmt.Sprintf("soft %d hard %d", r.NoFile[0], r.NoFile[1]))
}

// BindExpect identifies a host path that must appear at a sandbox mount
// point: the filesystem's major:minor and a suffix of the host path that
// mountinfo reports as the mount's root.
type BindExpect struct {
	Dev      string
	HostPath string
	Writable bool
}

// MountPolicy describes the only acceptable mount table.
type MountPolicy struct {
	// Writable mount points and their required filesystem type ("" = any).
	Writable map[string]string
	// ReadOnly mount points that may exist; prefixes ending in "/" allow
	// any point directly below them (e.g. "/etc/").
	ReadOnly []string
	// Binds are host directories/files whose identity is checked.
	Binds map[string]BindExpect
	// Required points that must be present.
	Required []string
}

func (p MountPolicy) allowedRO(point string) bool {
	for _, a := range p.ReadOnly {
		if strings.HasSuffix(a, "/") {
			if strings.HasPrefix(point, a) && !strings.Contains(point[len(a):], "/") {
				return true
			}
		} else if point == a {
			return true
		}
	}
	return false
}

// CheckMounts compares the sandbox mount table with policy: every mount is
// expected, everything not explicitly writable is read-only, and bound
// host paths are the ones intended.
func CheckMounts(r *Report, p MountPolicy) Findings {
	var out Findings
	seen := map[string]bool{}
	for _, m := range r.Mounts {
		seen[m.Point] = true
		if fs, ok := p.Writable[m.Point]; ok {
			if fs != "" && m.FSType != fs {
				out = append(out, bad("mount "+m.Point, fmt.Sprintf("filesystem %s, want %s", m.FSType, fs)))
				continue
			}
		} else if !p.allowedRO(m.Point) {
			out = append(out, bad("mount "+m.Point, "unexpected mount of "+m.Root+" ("+m.FSType+")"))
			continue
		} else if !m.ReadOnly() {
			out = append(out, bad("mount "+m.Point, "writable, must be read-only"))
			continue
		}
		if b, ok := p.Binds[m.Point]; ok {
			if m.Dev != b.Dev || m.Root == "" || !strings.HasSuffix(b.HostPath, m.Root) {
				out = append(out, bad("mount "+m.Point, fmt.Sprintf("bound %s on %s, want %s on %s", m.Root, m.Dev, b.HostPath, b.Dev)))
				continue
			}
			if b.Writable == m.ReadOnly() {
				out = append(out, bad("mount "+m.Point, "unexpected read/write mode"))
				continue
			}
		}
	}
	for _, req := range p.Required {
		if !seen[req] {
			out = append(out, bad("mount "+req, "missing"))
		}
	}
	if len(out) == 0 {
		out = append(out, ok("mounts", fmt.Sprintf("%d mounts match the policy", len(r.Mounts))))
	}
	return out
}

// runtimeFD reports descriptors the Go runtime opens for itself.
func runtimeFD(target string) bool {
	return target == "anon_inode:[eventpoll]" || target == "anon_inode:[eventfd]" ||
		strings.HasPrefix(target, "anon_inode:[pidfd]")
}

// CheckFDs requires the open descriptors to be exactly want, apart from
// the Go runtime's own epoll/eventfd/pidfd handles.
func CheckFDs(r *Report, want []int) Finding {
	var got []int
	for _, fd := range r.FDs {
		if !runtimeFD(fd.Target) {
			got = append(got, fd.Num)
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		return bad("fds", fmt.Sprintf("open descriptors %v, want %v", r.FDs, want))
	}
	return ok("fds", fmt.Sprint(got))
}

// CheckEnv requires the environment to contain only the given names.
func CheckEnv(r *Report, allowed map[string]bool) Finding {
	var extra []string
	for _, k := range r.Env {
		if !allowed[k] {
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		return bad("env", "unexpected variables: "+strings.Join(extra, ","))
	}
	return ok("env", fmt.Sprintf("%d variables, all expected", len(r.Env)))
}
