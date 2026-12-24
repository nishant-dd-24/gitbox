//go:build !windows

package container

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/sandboxinit"
	"github.com/nishant-dd-24/gitbox/internal/sysfilter"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

// Expectation is what a container sandbox must look like (DECISIONS
// D-034 j). It is derived from the Spec, like the bwrap expectation, but
// allows the mounts every OCI runtime adds (/dev tmpfs, masked /proc
// entries, read-only /sys); anything else fails verification.
type Expectation struct {
	Policy     verify.MountPolicy
	Tmpfs      map[string]uint64
	Env        map[string]bool
	FDs        []int
	NoFile     uint64
	MaxPids    int
	Namespaces []string
	RootAs     int
	Limits     Limits
	Filter     sysfilter.Options // the filter __init must have installed
}

// Limits are the resource limits the engine must have applied.
type Limits struct {
	MemoryBytes int64
	Pids        int
	CPUs        float64
}

// maskedFiles are /proc files OCI runtimes hide by binding /dev/null over
// them; writes go to /dev/null.
var maskedFiles = []string{
	"/proc/interrupts", "/proc/kcore", "/proc/keys", "/proc/latency_stats",
	"/proc/timer_list", "/proc/timer_stats", "/proc/sched_debug",
}

// Expect derives the expectation for a spec. env holds the names the
// environment file sets; rootAs is Backend.RootAs.
func Expect(spec Spec, nofile uint64, env []string, rootAs int) (*Expectation, error) {
	e := &Expectation{
		Tmpfs: map[string]uint64{},
		Env:   map[string]bool{},
		FDs:   []int{0, 1, 2, sandboxinit.ReportFD, sandboxinit.ProceedFD, sandboxinit.PTYFD},
		// The engine's init (pid 1) and __init (pid 2).
		MaxPids:    2,
		Namespaces: append([]string(nil), verify.NamespaceKinds...),
		NoFile:     nofile,
		RootAs:     rootAs,
		Limits:     Limits{MemoryBytes: int64(spec.MemoryMiB) << 20, Pids: spec.Pids, CPUs: spec.CPUs},
	}
	for _, k := range env {
		e.Env[k] = true
	}
	inits := dockerInits
	// engineRO are read-only paths the engine adds beyond the OCI
	// defaults: /sys/dev/block is masked by the containers/common
	// default mask list, and Podman binds /run/.containerenv (read-only
	// under --read-only) to tell programs they run in a container.
	engineRO := []string{"/sys/dev/block"}
	if spec.Kind == Podman {
		inits = []string{PodmanInit}
		engineRO = append(engineRO, "/run/.containerenv")
	}
	p := verify.MountPolicy{
		Writable: map[string]string{
			"/proc": "proc", "/dev": "tmpfs", "/dev/pts": "devpts", "/dev/mqueue": "mqueue",
		},
		// "/proc/" and "/sys/" allow the read-only masks and read-only
		// paths directly below them.
		ReadOnly: []string{"/", "/etc/", "/proc/", "/sys", "/sys/", "/sys/fs/cgroup",
			"/sys/devices/virtual/powercap", runDir, InsideBinary, EnvFile},
		Binds:    map[string]verify.BindExpect{},
		Required: []string{"/", "/proc", "/dev", runDir, InsideBinary, ControlDir},
	}
	p.ReadOnly = append(append(p.ReadOnly, inits...), engineRO...)
	for _, f := range maskedFiles {
		p.Writable[f] = "devtmpfs"
	}
	for _, d := range []string{"null", "zero", "full", "random", "urandom", "tty"} {
		p.Writable["/dev/"+d] = "devtmpfs"
	}
	for _, t := range WritableTmpfs {
		p.Writable[t] = "tmpfs"
		p.Required = append(p.Required, t)
		e.Tmpfs[t] = uint64(spec.TmpfsBytes)
	}
	bind := func(point, host string, writable bool) error {
		dev, err := devOf(host)
		if err != nil {
			return err
		}
		p.Binds[point] = verify.BindExpect{Dev: dev, HostPath: host, Writable: writable}
		if writable {
			p.Writable[point] = ""
		} else {
			p.ReadOnly = append(p.ReadOnly, point)
		}
		return nil
	}
	if err := bind(InsideBinary, spec.Self, false); err != nil {
		return nil, err
	}
	if spec.Control != "" {
		if err := bind(ControlDir, spec.Control, false); err != nil {
			return nil, err
		}
	}
	if spec.EnvFile != "" {
		if err := bind(EnvFile, spec.EnvFile, false); err != nil {
			return nil, err
		}
		p.Required = append(p.Required, EnvFile)
	}
	if spec.Workspace != "" {
		if err := bind(WorkspaceDir, spec.Workspace, !spec.WorkspaceRO); err != nil {
			return nil, err
		}
		p.Required = append(p.Required, WorkspaceDir)
	}
	for _, f := range spec.Etc {
		if err := bind(f.Target, f.Source, false); err != nil {
			return nil, err
		}
		p.Required = append(p.Required, f.Target)
	}
	for _, x := range spec.ExtraRO {
		if err := bind(x, x, false); err != nil {
			return nil, err
		}
	}
	for in, host := range spec.Sockets {
		if err := bind(in, host, false); err != nil {
			return nil, err
		}
		p.Required = append(p.Required, in)
	}
	e.Policy = p
	return e, nil
}

// devOf returns "major:minor" of the filesystem holding path.
func devOf(path string) (string, error) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return "", err
	}
	d := uint64(st.Dev)
	major := (d>>8)&0xfff | (d>>32)&^uint64(0xfff)
	minor := d&0xff | (d>>12)&^uint64(0xff)
	return fmt.Sprintf("%d:%d", major, minor), nil
}

// HostView is what the supervisor sees of the container from the host:
// the process that connected to the control sockets (its credentials come
// from the kernel), the engine's init for the container, and the
// container's cgroup files.
type HostView struct {
	PeerPID      int
	PeerUID      int
	PeerPPID     int
	InitPID      int
	PeerNS       map[string]string
	InitNS       map[string]string
	Cgroup       map[string]string // memory.max, memory.swap.max, pids.max, cpu.max
	Errors       []string          // reading the processes
	CgroupErrors []string          // reading the cgroup (only limits depend on it)
}

// ReadHostView collects the host's view under proc (normally /proc) and
// cgroupRoot (normally /sys/fs/cgroup).
func ReadHostView(proc, cgroupRoot string, peerPID, peerUID, initPID int) *HostView {
	h := &HostView{PeerPID: peerPID, PeerUID: peerUID, InitPID: initPID,
		PeerNS: map[string]string{}, InitNS: map[string]string{}, Cgroup: map[string]string{}}
	errf := func(format string, a ...any) { h.Errors = append(h.Errors, fmt.Sprintf(format, a...)) }
	for _, ns := range verify.NamespaceKinds {
		for _, x := range []struct {
			pid int
			m   map[string]string
		}{{peerPID, h.PeerNS}, {initPID, h.InitNS}} {
			l, err := os.Readlink(filepath.Join(proc, strconv.Itoa(x.pid), "ns", ns))
			if err != nil {
				errf("namespace %s of %d: %v", ns, x.pid, err)
				continue
			}
			x.m[ns] = l
		}
	}
	status, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(peerPID), "status"))
	if err != nil {
		errf("status of %d: %v", peerPID, err)
	}
	for _, line := range strings.Split(string(status), "\n") {
		if v, ok := strings.CutPrefix(line, "PPid:"); ok {
			h.PeerPPID, _ = strconv.Atoi(strings.TrimSpace(v))
		}
	}
	cgErr := func(format string, a ...any) { h.CgroupErrors = append(h.CgroupErrors, fmt.Sprintf(format, a...)) }
	cg, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(peerPID), "cgroup"))
	if err != nil {
		cgErr("cgroup of %d: %v", peerPID, err)
		return h
	}
	path, ok := strings.CutPrefix(strings.TrimSpace(string(cg)), "0::")
	if !ok || strings.Contains(path, "\n") || strings.Contains(path, "..") {
		cgErr("cgroup of %d is not a single cgroup v2 path: %q", peerPID, cg)
		return h
	}
	for _, f := range []string{"memory.max", "memory.swap.max", "pids.max", "cpu.max"} {
		b, err := os.ReadFile(filepath.Join(cgroupRoot, path, f))
		if err != nil {
			if f != "memory.swap.max" || !os.IsNotExist(err) {
				cgErr("%s: %v", f, err)
			}
			continue
		}
		h.Cgroup[f] = strings.TrimSpace(string(b))
	}
	return h
}

// Evaluate checks a report and the host's view against the expectation.
func Evaluate(r *verify.Report, h *HostView, host map[string]string, e *Expectation) verify.Findings {
	var f verify.Findings
	f = append(f, verify.CheckCollectErrors(r))
	f = append(f, verify.CheckNamespaces(r, host, e.Namespaces)...)
	f = append(f, CheckTie(r, h, os.Getuid()))
	f = append(f, verify.CheckPrivileges(r)...)
	f = append(f, verify.CheckUID(r, e.RootAs))
	f = append(f, verify.CheckNestedUserNS(r))
	f = append(f, verify.CheckSyscallFilter(r, e.Filter))
	f = append(f, verify.CheckNetwork(r), verify.CheckRoutes(r), verify.CheckDirectEgress(r))
	f = append(f, verify.CheckPids(r, e.MaxPids))
	f = append(f, verify.CheckTmpfsSize(r, e.Tmpfs)...)
	f = append(f, verify.CheckFileLimit(r, e.NoFile), verify.CheckCoreLimit(r))
	f = append(f, verify.CheckMounts(r, e.Policy)...)
	f = append(f, verify.CheckFDs(r, e.FDs))
	f = append(f, verify.CheckEnv(r, e.Env))
	f = append(f, CheckLimits(h, e.Limits)...)
	return f
}

// CheckTie requires the report to come from the container: the process
// that connected is the invoking user (as the kernel reports it), is a
// child of the engine's init for this container, and lives in exactly the
// namespaces the report lists.
func CheckTie(r *verify.Report, h *HostView, uid int) verify.Finding {
	const name = "container-tie"
	switch {
	case h == nil || h.PeerPID <= 0 || h.InitPID <= 0:
		return verify.Finding{Check: name, Detail: "no peer or init process"}
	case len(h.Errors) > 0:
		return verify.Finding{Check: name, Detail: strings.Join(h.Errors, "; ")}
	case h.PeerUID != uid:
		return verify.Finding{Check: name, Detail: fmt.Sprintf("control sockets opened by uid %d, want %d", h.PeerUID, uid)}
	case h.PeerPPID != h.InitPID:
		return verify.Finding{Check: name, Detail: fmt.Sprintf("reporting process %d is not a child of the container init %d", h.PeerPID, h.InitPID)}
	}
	for _, ns := range verify.NamespaceKinds {
		if h.PeerNS[ns] == "" || r.Namespaces[ns] != h.PeerNS[ns] {
			return verify.Finding{Check: name, Detail: fmt.Sprintf("report %s namespace %q is not the reporting process's %q", ns, r.Namespaces[ns], h.PeerNS[ns])}
		}
		if h.InitNS[ns] != h.PeerNS[ns] {
			return verify.Finding{Check: name, Detail: fmt.Sprintf("%s namespace differs from the container init's", ns)}
		}
	}
	return verify.Finding{Check: name, OK: true, Detail: fmt.Sprintf("report comes from process %d under container init %d", h.PeerPID, h.InitPID)}
}

// CheckLimits compares the container's cgroup with the requested limits.
func CheckLimits(h *HostView, l Limits) verify.Findings {
	var out verify.Findings
	get := func(f string) (string, bool) {
		if h == nil {
			return "", false
		}
		v, ok := h.Cgroup[f]
		return v, ok
	}
	check := func(name string, want bool, f func() (bool, string)) {
		if !want {
			out = append(out, verify.Finding{Check: name, OK: true, Detail: "no limit requested"})
			return
		}
		if h != nil && len(h.CgroupErrors) > 0 {
			out = append(out, verify.Finding{Check: name, Detail: strings.Join(h.CgroupErrors, "; ")})
			return
		}
		good, detail := f()
		out = append(out, verify.Finding{Check: name, OK: good, Detail: detail})
	}
	check("limit-memory", l.MemoryBytes > 0, func() (bool, string) {
		v, ok := get("memory.max")
		if !ok {
			return false, "memory.max unreadable"
		}
		if v != strconv.FormatInt(l.MemoryBytes, 10) {
			return false, fmt.Sprintf("memory.max %s, want %d", v, l.MemoryBytes)
		}
		if s, ok := get("memory.swap.max"); ok && s != "0" {
			return false, fmt.Sprintf("memory.swap.max %s, want 0", s)
		}
		return true, "memory.max " + v
	})
	check("limit-pids", l.Pids > 0, func() (bool, string) {
		v, ok := get("pids.max")
		if !ok || v != strconv.Itoa(l.Pids) {
			return false, fmt.Sprintf("pids.max %q, want %d", v, l.Pids)
		}
		return true, "pids.max " + v
	})
	check("limit-cpu", l.CPUs > 0, func() (bool, string) {
		v, ok := get("cpu.max")
		q, p, found := strings.Cut(v, " ")
		quota, err1 := strconv.ParseFloat(q, 64)
		period, err2 := strconv.ParseFloat(p, 64)
		if !ok || !found || err1 != nil || err2 != nil || period <= 0 {
			return false, fmt.Sprintf("cpu.max %q unreadable or unlimited", v)
		}
		if math.Abs(quota/period-l.CPUs) > 0.01 {
			return false, fmt.Sprintf("cpu.max %q is %.2f CPUs, want %g", v, quota/period, l.CPUs)
		}
		return true, "cpu.max " + v
	})
	return out
}
