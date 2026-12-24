//go:build !windows

package cgroup

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Controllers a session needs in its cgroup (DESIGN §9).
var Controllers = []string{"memory", "pids", "cpu"}

// SupervisorLeaf is the child of the delegated cgroup that holds the
// supervisor. cgroup v2 only lets a cgroup hand controllers to its
// children when it has no processes of its own.
const SupervisorLeaf = "gitbox-supervisor"

// cpuPeriod is the cpu.max period in microseconds.
const cpuPeriod = 100000

// Limits are the per-session cgroup limits.
type Limits struct {
	MemoryBytes int64
	Pids        int
	CPUs        float64
}

func (l Limits) validate() error {
	if l.MemoryBytes < 1<<20 || l.Pids < 1 || l.CPUs <= 0 {
		return fmt.Errorf("invalid limits %+v", l)
	}
	return nil
}

// mkcg creates a cgroup directory; tests replace it to fake the kernel's
// control files.
var mkcg = func(path string) error { return os.Mkdir(path, 0o755) }

// rmcg removes a cgroup directory; tests replace it.
var rmcg = os.Remove

// swapsFile tells whether the host has swap; tests replace it.
var swapsFile = "/proc/swaps"

// write writes one value to a control file the kernel created.
func write(path, value string) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString(value)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("write %q to %s: %w", value, path, err)
	}
	return nil
}

func read(path string) (string, error) {
	b, err := os.ReadFile(path)
	return strings.TrimSpace(string(b)), err
}

// Prepare makes the delegated cgroup base able to create limited child
// cgroups: it moves the calling process (which must be the only process
// in base) into base/gitbox-supervisor and enables the session
// controllers for base's children.
func Prepare(base string) error {
	ctrls, err := read(filepath.Join(base, "cgroup.controllers"))
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, c := range strings.Fields(ctrls) {
		have[c] = true
	}
	var missing []string
	for _, c := range Controllers {
		if !have[c] {
			missing = append(missing, c)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("controllers not delegated to %s: %s", base, strings.Join(missing, " "))
	}
	procs, err := read(filepath.Join(base, "cgroup.procs"))
	if err != nil {
		return err
	}
	self := strconv.Itoa(os.Getpid())
	for _, p := range strings.Fields(procs) {
		if p != self {
			return fmt.Errorf("cgroup %s holds other processes (%s); refusing to move them", base, p)
		}
	}
	if procs != "" {
		leaf := filepath.Join(base, SupervisorLeaf)
		if err := mkcg(leaf); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if err := write(filepath.Join(leaf, "cgroup.procs"), self); err != nil {
			return err
		}
	}
	enable := "+" + strings.Join(Controllers, " +")
	return write(filepath.Join(base, "cgroup.subtree_control"), enable)
}

// Session is one session's cgroup, <base>/gitbox-<id>.
type Session struct {
	Path string // directory in the cgroup filesystem
	// Hier is the cgroup's path in the hierarchy as /proc/<pid>/cgroup
	// shows it from the supervisor ("0::<Hier>"); set by the caller.
	Hier string
	dir  *os.File
}

// Create makes the session cgroup, applies and reads back its limits, and
// opens it for CLONE_INTO_CGROUP. Nothing runs in it yet.
func Create(base, id string, l Limits) (s *Session, err error) {
	if err := l.validate(); err != nil {
		return nil, err
	}
	path := filepath.Join(base, "gitbox-"+id)
	if err := mkcg(path); err != nil {
		return nil, err
	}
	sess := &Session{Path: path}
	defer func() {
		if err != nil {
			sess.Remove()
			s = nil
		}
	}()
	s = sess
	quota := int64(l.CPUs * cpuPeriod)
	if quota < 1000 {
		quota = 1000 // the kernel's minimum quota
	}
	want := map[string]string{
		"memory.max": strconv.FormatInt(l.MemoryBytes, 10),
		"pids.max":   strconv.Itoa(l.Pids),
		"cpu.max":    fmt.Sprintf("%d %d", quota, cpuPeriod),
	}
	// Without swap accounting memory.max does not bound swap use; that is
	// only acceptable when the host has no swap.
	if _, err := os.Stat(filepath.Join(path, "memory.swap.max")); err == nil {
		want["memory.swap.max"] = "0"
	} else if hostHasSwap() {
		return nil, errors.New("the host has swap but cgroup swap accounting is off (no memory.swap.max)")
	}
	for _, f := range []string{"memory.max", "memory.swap.max", "pids.max", "cpu.max"} {
		v, ok := want[f]
		if !ok {
			continue
		}
		if err := write(filepath.Join(path, f), v); err != nil {
			return nil, err
		}
	}
	// Kill the whole sandbox, not one process, when it runs out of memory.
	if _, err := os.Stat(filepath.Join(path, "memory.oom.group")); err == nil {
		if err := write(filepath.Join(path, "memory.oom.group"), "1"); err != nil {
			return nil, err
		}
	}
	if err := s.CheckLimits(l); err != nil {
		return nil, err
	}
	d, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	s.dir = d
	return s, nil
}

// CheckLimits reads the limits back from the kernel.
func (s *Session) CheckLimits(l Limits) error {
	got := func(f string) string { v, _ := read(filepath.Join(s.Path, f)); return v }
	if v := got("memory.max"); v != strconv.FormatInt(l.MemoryBytes, 10) {
		// The kernel rounds down to a page.
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n > l.MemoryBytes || n < l.MemoryBytes-int64(os.Getpagesize()) {
			return fmt.Errorf("memory.max is %q, want %d", v, l.MemoryBytes)
		}
	}
	if v := got("pids.max"); v != strconv.Itoa(l.Pids) {
		return fmt.Errorf("pids.max is %q, want %d", v, l.Pids)
	}
	if f := strings.Fields(got("cpu.max")); len(f) != 2 || f[0] == "max" || f[1] != strconv.Itoa(cpuPeriod) {
		return fmt.Errorf("cpu.max is %q", strings.Join(f, " "))
	}
	if _, err := os.Stat(filepath.Join(s.Path, "memory.swap.max")); err == nil {
		if v := got("memory.swap.max"); v != "0" {
			return fmt.Errorf("memory.swap.max is %q, want 0", v)
		}
	}
	return nil
}

// Dir is the open cgroup directory for SysProcAttr.CgroupFD.
func (s *Session) Dir() *os.File { return s.dir }

// FD is the cgroup directory descriptor.
func (s *Session) FD() int { return int(s.dir.Fd()) }

// Contains reports whether pid is in this cgroup according to
// /proc/<pid>/cgroup.
func (s *Session) Contains(pid int) (bool, error) {
	if s.Hier == "" {
		return false, errors.New("cgroup hierarchy path unknown")
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if p, ok := strings.CutPrefix(line, "0::"); ok {
			return p == s.Hier, nil
		}
	}
	return false, errors.New("no cgroup v2 entry")
}

// Kill kills every process in the session cgroup: cgroup.kill where the
// kernel has it, otherwise SIGKILL to each listed process until none is
// left.
func (s *Session) Kill() error {
	if _, err := os.Stat(filepath.Join(s.Path, "cgroup.kill")); err == nil {
		return write(filepath.Join(s.Path, "cgroup.kill"), "1")
	}
	for i := 0; i < 50; i++ {
		procs, err := read(filepath.Join(s.Path, "cgroup.procs"))
		if err != nil {
			return err
		}
		if procs == "" {
			return nil
		}
		for _, p := range strings.Fields(procs) {
			if pid, err := strconv.Atoi(p); err == nil && pid > 0 {
				syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	return errors.New("processes keep appearing in the session cgroup")
}

// WaitEmpty waits until the cgroup reports no processes.
func (s *Session) WaitEmpty(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		populated, err := s.populated()
		if err != nil {
			return err
		}
		if !populated {
			return nil
		}
		if time.Now().After(deadline) {
			procs, _ := read(filepath.Join(s.Path, "cgroup.procs"))
			return fmt.Errorf("session cgroup still holds processes: %s", procs)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *Session) populated() (bool, error) {
	v, err := s.event("cgroup.events", "populated")
	return v != "0", err
}

// OutOfMemory reports whether the kernel killed anything in the session
// for reaching its memory limit.
func (s *Session) OutOfMemory() (bool, error) {
	v, err := s.event("memory.events", "oom_kill")
	return err == nil && v != "0", err
}

// event returns one field of an events file of the cgroup.
func (s *Session) event(file, field string) (string, error) {
	f, err := os.Open(filepath.Join(s.Path, file))
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), field+" "); ok {
			return v, nil
		}
	}
	return "", fmt.Errorf("%s has no %s field", file, field)
}

// Remove closes the descriptor and removes the (empty) cgroup. A cgroup
// that is already gone is not an error.
func (s *Session) Remove() error {
	if s.dir != nil {
		s.dir.Close()
		s.dir = nil
	}
	if err := rmcg(s.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func hostHasSwap() bool {
	b, err := os.ReadFile(swapsFile)
	if err != nil {
		return true // unknown: assume swap
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return len(lines) > 1
}

// cgroup2Magic is CGROUP2_SUPER_MAGIC.
const cgroup2Magic = 0x63677270

// RemoveStale removes the cgroup a dead session recorded, killing anything
// still in it. The path must be a gitbox-<id> directory on a cgroup2
// filesystem, so a damaged session.json cannot point it elsewhere.
func RemoveStale(path, id string) error {
	if filepath.Base(path) != "gitbox-"+id || filepath.Clean(path) != path || !filepath.IsAbs(path) {
		return fmt.Errorf("recorded cgroup %q does not belong to session %s", path, id)
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		if errors.Is(err, syscall.ENOENT) {
			return nil
		}
		return err
	}
	if st.Type != cgroup2Magic {
		return fmt.Errorf("recorded cgroup %q is not on a cgroup2 filesystem", path)
	}
	s := &Session{Path: path}
	if err := s.Kill(); err != nil {
		return err
	}
	if err := s.WaitEmpty(5 * time.Second); err != nil {
		return err
	}
	return s.Remove()
}
