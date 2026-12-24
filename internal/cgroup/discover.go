//go:build !windows

// Package cgroup handles cgroup v2 discovery, delegation and limits for
// Gitbox sessions (SRS §6.7, §8.3; DESIGN §9).
package cgroup

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Info describes the caller's cgroup v2 situation.
type Info struct {
	Mount       string   // cgroup2 mount point ("" if none)
	Hybrid      bool     // cgroup2 mounted next to v1 hierarchies
	Path        string   // cgroup path from /proc/self/cgroup ("0::<path>")
	Dir         string   // Mount + Path
	Controllers []string // contents of Dir/cgroup.controllers
	Writable    bool     // caller may create child cgroups in Dir
	OtherProcs  bool     // Dir holds processes that are not ours
	HasKill     bool     // cgroup.kill is supported
	SystemdRun  bool     // systemd-run --user appears usable for delegation
}

// Has reports whether a controller is available in Dir.
func (i *Info) Has(ctrl string) bool {
	for _, c := range i.Controllers {
		if c == ctrl {
			return true
		}
	}
	return false
}

// Usable reports whether Dir can be used directly as the session's
// delegated cgroup: writable and holding only our own processes.
func (i *Info) Usable() bool { return i.Dir != "" && i.Writable && !i.OtherProcs }

// fsRoot lets tests point discovery at a fake /proc and /sys tree.
type fsRoot string

func (r fsRoot) p(path string) string { return filepath.Join(string(r), path) }

// Discover inspects the current process's cgroup v2 state.
func Discover() (*Info, error) { return discover(fsRoot("/"), os.Getpid()) }

func discover(root fsRoot, selfPID int) (*Info, error) {
	info := &Info{}
	mnt, mntRoot, hybrid, err := findCgroup2Mount(root.p("/proc/self/mountinfo"))
	if err != nil {
		return nil, err
	}
	if mnt == "" {
		return info, nil
	}
	info.Mount, info.Hybrid = mnt, hybrid
	path, err := selfCgroupPath(root.p("/proc/self/cgroup"))
	if err != nil {
		return info, err
	}
	info.Path = path
	rel := path
	if mntRoot != "/" {
		rel = strings.TrimPrefix(path, mntRoot)
		if rel == path && path != mntRoot {
			return info, fmt.Errorf("cgroup path %s is outside the cgroup2 mount root %s", path, mntRoot)
		}
	}
	info.Dir = filepath.Join(root.p(mnt), rel)
	if b, err := os.ReadFile(filepath.Join(info.Dir, "cgroup.controllers")); err == nil {
		info.Controllers = strings.Fields(string(b))
	}
	info.Writable = syscall.Access(info.Dir, 2 /* W_OK */) == nil &&
		syscall.Access(filepath.Join(info.Dir, "cgroup.procs"), 2) == nil
	info.OtherProcs = hasOtherProcs(filepath.Join(info.Dir, "cgroup.procs"), selfPID)
	// The root cgroup has no cgroup.kill even on kernels that support it;
	// in that case support is unknown and reported as absent.
	if _, err := os.Stat(filepath.Join(info.Dir, "cgroup.kill")); err == nil {
		info.HasKill = true
	}
	info.SystemdRun = systemdRunUsable()
	return info, nil
}

// findCgroup2Mount returns the cgroup2 mount point, the mount's root within
// the hierarchy, and whether v1 hierarchies are mounted as well.
func findCgroup2Mount(mountinfo string) (mnt, root string, hybrid bool, err error) {
	f, err := os.Open(mountinfo)
	if err != nil {
		return "", "", false, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		sep := -1
		for i, f := range fields {
			if f == "-" {
				sep = i
				break
			}
		}
		if sep < 0 || sep+1 >= len(fields) || len(fields) < 5 {
			continue
		}
		switch fields[sep+1] {
		case "cgroup2":
			if mnt == "" {
				mnt, root = unescape(fields[4]), unescape(fields[3])
			}
		case "cgroup":
			hybrid = true
		}
	}
	return mnt, root, hybrid, sc.Err()
}

// unescape decodes mountinfo octal escapes (\040 etc).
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

func selfCgroupPath(file string) (string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "0::") {
			return strings.TrimPrefix(line, "0::"), nil
		}
	}
	return "", errors.New("no cgroup v2 entry in /proc/self/cgroup")
}

func hasOtherProcs(procs string, self int) bool {
	b, err := os.ReadFile(procs)
	if err != nil {
		return true // unknown: treat as shared
	}
	for _, f := range strings.Fields(string(b)) {
		if pid, err := strconv.Atoi(f); err == nil && pid != self {
			return true
		}
	}
	return false
}

func systemdRunUsable() bool {
	if _, err := exec.LookPath("systemd-run"); err != nil {
		return false
	}
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		return true
	}
	if x := os.Getenv("XDG_RUNTIME_DIR"); x != "" {
		if _, err := os.Stat(filepath.Join(x, "systemd", "private")); err == nil {
			return true
		}
		if _, err := os.Stat(filepath.Join(x, "bus")); err == nil {
			return true
		}
	}
	return false
}
