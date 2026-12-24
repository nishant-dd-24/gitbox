//go:build !windows

package features

import (
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/cgroup"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
	"github.com/nishant-dd-24/gitbox/internal/profile"
)

func TestUnimplementedNeverReportedOK(t *testing.T) {
	saved := implemented
	implemented = profile.NewSet()
	defer func() { implemented = saved }()
	f := &hostcheck.Facts{Cgroup: &cgroup.Info{Mount: "/sys/fs/cgroup", Dir: "/x", Writable: true, Controllers: []string{"memory", "pids", "cpu"}, HasKill: true}}
	for _, fd := range Supervisor(f) {
		if fd.OK {
			t.Errorf("%s reported OK although not implemented", fd.Capability)
		}
	}
}

func TestCgroupCapsFollowHost(t *testing.T) {
	saved := implemented
	implemented = profile.NewSet(profile.MemoryLimit, profile.PidsLimit, profile.CPULimit, profile.CgroupKill)
	defer func() { implemented = saved }()

	got := func(f *hostcheck.Facts) profile.Set {
		s := profile.Set{}
		for _, fd := range Supervisor(f) {
			if fd.OK {
				s[fd.Capability] = true
			}
		}
		return s
	}
	full := &hostcheck.Facts{Cgroup: &cgroup.Info{Mount: "/sys/fs/cgroup", Dir: "/x", Writable: true, Controllers: []string{"memory", "pids", "cpu"}, HasKill: true}}
	if s := got(full); !s.Has(profile.MemoryLimit) || !s.Has(profile.CgroupKill) {
		t.Fatalf("delegated cgroup should provide limits: %v", s.Sorted())
	}
	hybrid := &hostcheck.Facts{Cgroup: &cgroup.Info{Mount: "/sys/fs/cgroup/unified", Hybrid: true, Dir: "/x", Writable: true, Controllers: []string{"hugetlb"}}}
	if s := got(hybrid); s.Has(profile.MemoryLimit) || s.Has(profile.PidsLimit) {
		t.Fatalf("hybrid without controllers must not provide limits: %v", s.Sorted())
	}
	shared := &hostcheck.Facts{Cgroup: &cgroup.Info{Mount: "/sys/fs/cgroup", Dir: "/x", Writable: true, OtherProcs: true, Controllers: []string{"memory", "pids", "cpu"}}}
	if s := got(shared); s.Has(profile.MemoryLimit) {
		t.Fatal("shared cgroup without systemd-run must not provide limits")
	}
	none := &hostcheck.Facts{}
	if s := got(none); len(s) != 0 {
		t.Fatalf("no cgroup must provide nothing: %v", s.Sorted())
	}
}
