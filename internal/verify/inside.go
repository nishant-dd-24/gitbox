//go:build !windows

// Package verify inspects the actual state of a sandbox (SRS §4.2 G, §6.2).
// Collect runs inside the sandbox before any untrusted code and reports what
// the kernel says; the Check* functions compare reports with the security
// contract. Requested configuration is never trusted as evidence.
package verify

import (
	"bufio"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/sysfilter"
)

// Report is what Collect observed inside the sandbox.
type Report struct {
	PID        int               `json:"pid"`
	UID        int               `json:"uid"`
	GID        int               `json:"gid"`
	UIDMap     string            `json:"uid_map"`     // /proc/self/uid_map
	Status     map[string]string `json:"status"`      // selected /proc/self/status fields
	Namespaces map[string]string `json:"namespaces"`  // name -> "net:[4026...]"
	Interfaces []string          `json:"interfaces"`  // from /proc/net/dev
	Routes     []string          `json:"routes"`      // routes through a device other than lo
	DirectDial map[string]string `json:"direct_dial"` // public address -> result of a direct TCP connect
	Pids       []int             `json:"pids"`        // visible processes
	NestedUser string            `json:"nested_user"`
	Syscalls   map[string]string `json:"syscalls"`    // sysfilter.Probe answers
	FilterHash string            `json:"filter_hash"` // sysfilter.Installed: SHA-256 of the filter this process installed
	Mounts     []Mount           `json:"mounts"`
	FDs        []FD              `json:"fds"`
	Env        []string          `json:"env"` // variable names only
	TmpfsSizes map[string]uint64 `json:"tmpfs_sizes"`
	NoFile     [2]uint64         `json:"nofile"` // RLIMIT_NOFILE soft, hard
	Core       [2]uint64         `json:"core"`   // RLIMIT_CORE soft, hard
	Errors     []string          `json:"errors,omitempty"`
}

// NamespaceKinds are compared between host and sandbox.
var NamespaceKinds = []string{"user", "mnt", "pid", "net", "ipc", "uts", "cgroup"}

var statusFields = []string{"CapInh", "CapPrm", "CapEff", "CapBnd", "CapAmb", "NoNewPrivs", "Seccomp"}

// Collect gathers a Report. tmpfsPaths are statfs'd for their size.
// helper is an executable used to test nested user namespace creation.
func Collect(tmpfsPaths []string, helper string) *Report {
	r := &Report{
		PID: os.Getpid(), UID: os.Getuid(), GID: os.Getgid(),
		Status: map[string]string{}, Namespaces: map[string]string{},
		TmpfsSizes: map[string]uint64{},
	}
	fail := func(what string, err error) { r.Errors = append(r.Errors, what+": "+err.Error()) }

	if b, err := os.ReadFile("/proc/self/uid_map"); err == nil {
		r.UIDMap = string(b)
	} else {
		fail("uid_map", err)
	}
	if st, err := ReadStatus("/proc/self/status"); err == nil {
		for _, k := range statusFields {
			if v, ok := st[k]; ok {
				r.Status[k] = v
			}
		}
	} else {
		fail("status", err)
	}
	for _, ns := range NamespaceKinds {
		if l, err := os.Readlink("/proc/self/ns/" + ns); err == nil {
			r.Namespaces[ns] = l
		} else {
			fail("ns "+ns, err)
		}
	}
	if ifs, err := ReadInterfaces("/proc/net/dev"); err == nil {
		r.Interfaces = ifs
	} else {
		fail("interfaces", err)
	}
	if rt, err := ForeignRoutes("/proc/net/route", "/proc/net/ipv6_route"); err == nil {
		r.Routes = rt
	} else {
		fail("routes", err)
	}
	r.DirectDial = directDial(ProbeAddrs, 2*time.Second)
	r.Pids = visiblePids("/proc")
	r.NestedUser = tryNestedUserNS(helper)
	r.Syscalls = sysfilter.Probe()
	r.FilterHash = sysfilter.Installed()
	if m, err := ReadMountInfo("/proc/self/mountinfo"); err == nil {
		r.Mounts = m
	} else {
		fail("mountinfo", err)
	}
	r.FDs = openFDs()
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err == nil {
		r.NoFile = [2]uint64{rl.Cur, rl.Max}
	} else {
		fail("rlimit nofile", err)
	}
	if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &rl); err == nil {
		r.Core = [2]uint64{rl.Cur, rl.Max}
	} else {
		fail("rlimit core", err)
	}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		r.Env = append(r.Env, k)
	}
	sort.Strings(r.Env)
	for _, p := range tmpfsPaths {
		var st syscall.Statfs_t
		if err := syscall.Statfs(p, &st); err == nil {
			r.TmpfsSizes[p] = st.Blocks * uint64(st.Bsize)
		} else {
			fail("statfs "+p, err)
		}
	}
	return r
}

// ReadStatus parses a /proc/<pid>/status file.
func ReadStatus(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if ok {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out, sc.Err()
}

// ProbeAddrs are public addresses the sandbox must not reach directly.
var ProbeAddrs = []string{"1.1.1.1:443", "8.8.8.8:53", "140.82.112.3:443", "[2606:4700:4700::1111]:443"}

// directDial tries a TCP connection to each address and records "connected"
// or the error. Inside the sandbox there is no route, so each attempt
// fails at once.
func directDial(addrs []string, timeout time.Duration) map[string]string {
	out := make(map[string]string, len(addrs))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, a := range addrs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := "connected"
			c, err := net.DialTimeout("tcp", a, timeout)
			if err != nil {
				res = "failed: " + err.Error()
			} else {
				c.Close()
			}
			mu.Lock()
			out[a] = res
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// ForeignRoutes lists routes (IPv4 main table, all IPv6 tables) whose
// device is not lo. A missing file contributes nothing (IPv6 disabled).
func ForeignRoutes(v4, v6 string) ([]string, error) {
	var out []string
	if b, err := os.ReadFile(v4); err == nil {
		for i, l := range strings.Split(string(b), "\n") {
			f := strings.Fields(l)
			if i == 0 || len(f) < 2 {
				continue
			}
			if f[0] != "lo" {
				out = append(out, "ipv4 "+f[0]+" dest "+f[1])
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if b, err := os.ReadFile(v6); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			f := strings.Fields(l)
			if len(f) < 10 {
				continue
			}
			if f[9] != "lo" {
				out = append(out, "ipv6 "+f[9]+" dest "+f[0])
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// ReadInterfaces lists interface names from /proc/net/dev.
func ReadInterfaces(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []string
	lines := strings.Split(string(b), "\n")
	for i, l := range lines {
		if i < 2 {
			continue
		}
		name, _, ok := strings.Cut(l, ":")
		if ok {
			out = append(out, strings.TrimSpace(name))
		}
	}
	sort.Strings(out)
	return out, nil
}

func visiblePids(proc string) []int {
	ents, _ := os.ReadDir(proc)
	var out []int
	for _, e := range ents {
		if n, err := strconv.Atoi(e.Name()); err == nil {
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out
}

// FD is an open descriptor and what it refers to.
type FD struct {
	Num    int    `json:"num"`
	Target string `json:"target"`
}

// openFDs lists open descriptors, excluding the one used to read the list.
func openFDs() []FD {
	d, err := os.Open("/proc/self/fd")
	if err != nil {
		return nil
	}
	defer d.Close()
	self := int(d.Fd())
	names, _ := d.Readdirnames(-1)
	var out []FD
	for _, n := range names {
		num, err := strconv.Atoi(n)
		if err != nil || num == self {
			continue
		}
		t, _ := os.Readlink("/proc/self/fd/" + n)
		out = append(out, FD{num, t})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Num < out[j].Num })
	return out
}

// tryNestedUserNS starts helper in a new user namespace. It returns
// "blocked: <errno>" or "allowed". A multithreaded Go process cannot
// unshare(CLONE_NEWUSER) itself, so a child is used.
func tryNestedUserNS(helper string) string {
	if helper == "" {
		return "untested"
	}
	cmd := exec.Command(helper, "__noop")
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER}
	err := cmd.Run()
	if err == nil {
		return "allowed"
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return "blocked: " + errno.Error()
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		return "blocked: " + pe.Err.Error()
	}
	return "blocked: " + err.Error()
}

// Mount is one /proc/self/mountinfo entry.
type Mount struct {
	Point   string `json:"point"`
	Root    string `json:"root"`
	Dev     string `json:"dev"` // major:minor of the mounted filesystem
	FSType  string `json:"fstype"`
	Source  string `json:"source"`
	Options string `json:"options"` // per-mount options (ro/rw, nosuid, ...)
}

// ReadOnly reports whether the mount is read-only.
func (m Mount) ReadOnly() bool {
	for _, o := range strings.Split(m.Options, ",") {
		if o == "ro" {
			return true
		}
	}
	return false
}

// ReadMountInfo parses a mountinfo file.
func ReadMountInfo(path string) ([]Mount, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Mount
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		sep := -1
		for i, x := range fields {
			if x == "-" {
				sep = i
				break
			}
		}
		if sep < 6 || sep+2 >= len(fields) {
			return nil, errors.New("malformed mountinfo line: " + sc.Text())
		}
		out = append(out, Mount{
			Dev:     fields[2],
			Root:    unescape(fields[3]),
			Point:   filepath.Clean(unescape(fields[4])),
			Options: fields[5],
			FSType:  fields[sep+1],
			Source:  unescape(fields[sep+2]),
		})
	}
	return out, sc.Err()
}

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
