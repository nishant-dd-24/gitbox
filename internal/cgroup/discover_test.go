//go:build !windows

package cgroup

import (
	"os"
	"path/filepath"
	"testing"
)

type fake struct {
	t    *testing.T
	root string
}

func newFake(t *testing.T, mountinfo, selfCgroup string) *fake {
	t.Helper()
	r := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(r, "proc/self"), 0o755))
	must(t, os.WriteFile(filepath.Join(r, "proc/self/mountinfo"), []byte(mountinfo), 0o644))
	must(t, os.WriteFile(filepath.Join(r, "proc/self/cgroup"), []byte(selfCgroup), 0o644))
	return &fake{t, r}
}

func (f *fake) cgdir(rel string, controllers, procs string, kill bool) {
	d := filepath.Join(f.root, rel)
	must(f.t, os.MkdirAll(d, 0o755))
	must(f.t, os.WriteFile(filepath.Join(d, "cgroup.controllers"), []byte(controllers), 0o644))
	must(f.t, os.WriteFile(filepath.Join(d, "cgroup.procs"), []byte(procs), 0o644))
	if kill {
		must(f.t, os.WriteFile(filepath.Join(d, "cgroup.kill"), nil, 0o200))
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

const unifiedMI = `25 1 0:22 / /sys/fs/cgroup rw,nosuid,nodev,noexec,relatime shared:9 - cgroup2 cgroup2 rw,nsdelegate
`

func TestDiscoverUnifiedDelegated(t *testing.T) {
	f := newFake(t, unifiedMI, "0::/user.slice/user-1000.slice/user@1000.service/app.slice/gitbox.scope\n")
	f.cgdir("sys/fs/cgroup/user.slice/user-1000.slice/user@1000.service/app.slice/gitbox.scope", "cpu memory pids\n", "4242\n", true)
	info, err := discover(fsRoot(f.root), 4242)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mount != "/sys/fs/cgroup" || info.Hybrid {
		t.Fatalf("mount %q hybrid %v", info.Mount, info.Hybrid)
	}
	for _, c := range []string{"cpu", "memory", "pids"} {
		if !info.Has(c) {
			t.Errorf("missing controller %s", c)
		}
	}
	if !info.HasKill || info.OtherProcs {
		t.Fatalf("kill %v other %v", info.HasKill, info.OtherProcs)
	}
	if !info.Writable || !info.Usable() {
		t.Fatal("caller-owned cgroup dir should be writable and usable")
	}
}

func TestDiscoverSharedSessionScope(t *testing.T) {
	f := newFake(t, unifiedMI, "0::/user.slice/user-1000.slice/session-3.scope\n")
	f.cgdir("sys/fs/cgroup/user.slice/user-1000.slice/session-3.scope", "cpu memory pids\n", "100\n4242\n", true)
	info, err := discover(fsRoot(f.root), 4242)
	if err != nil {
		t.Fatal(err)
	}
	if !info.OtherProcs || info.Usable() {
		t.Fatal("a cgroup holding other processes must not be used directly")
	}
}

func TestDiscoverHybrid(t *testing.T) {
	mi := `30 25 0:26 / /sys/fs/cgroup/memory rw - cgroup cgroup rw,memory
31 25 0:27 / /sys/fs/cgroup/unified rw - cgroup2 cgroup2 rw
`
	f := newFake(t, mi, "4:memory:/x\n0::/\n")
	f.cgdir("sys/fs/cgroup/unified", "hugetlb\n", "1\n", false)
	info, err := discover(fsRoot(f.root), 4242)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Hybrid || info.Mount != "/sys/fs/cgroup/unified" || info.Has("memory") {
		t.Fatalf("unexpected %+v", info)
	}
}

func TestDiscoverNoCgroup2(t *testing.T) {
	f := newFake(t, "22 1 0:5 / / rw - ext4 /dev/sda rw\n", "")
	info, err := discover(fsRoot(f.root), 1)
	if err != nil || info.Mount != "" || info.Usable() {
		t.Fatalf("got %+v, %v", info, err)
	}
}

func TestDiscoverNamespacedRoot(t *testing.T) {
	// Inside a cgroup namespace the mount root can be a sub-path.
	mi := "25 1 0:22 /lxc/c1 /sys/fs/cgroup rw - cgroup2 cgroup2 rw\n"
	f := newFake(t, mi, "0::/lxc/c1/app\n")
	f.cgdir("sys/fs/cgroup/app", "memory\n", "", false)
	info, err := discover(fsRoot(f.root), 1)
	if err != nil {
		t.Fatal(err)
	}
	if info.Dir != filepath.Join(f.root, "sys/fs/cgroup/app") {
		t.Fatalf("Dir = %s", info.Dir)
	}
}

func TestUnescape(t *testing.T) {
	if got := unescape(`/a\040b`); got != "/a b" {
		t.Fatalf("got %q", got)
	}
}
