package cli

import (
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/cgroup"
	"github.com/nishant-dd-24/gitbox/internal/profile"
)

func TestPlanCgroups(t *testing.T) {
	all := profile.NewSet(profile.MemoryLimit, profile.PidsLimit, profile.CPULimit, profile.CgroupKill)
	delegated := &cgroup.Info{Dir: "/sys/fs/cgroup/x", Writable: true}
	shared := &cgroup.Info{Dir: "/sys/fs/cgroup/x", Writable: true, OtherProcs: true, SystemdRun: true}
	noSystemd := &cgroup.Info{Dir: "/sys/fs/cgroup/x"}
	cases := []struct {
		name    string
		caps    profile.Set
		info    *cgroup.Info
		inScope bool
		want    cgroupPlan
		err     bool
	}{
		{"no limits available", profile.NewSet(profile.MemoryLimit), shared, false, cgroupNone, false},
		{"delegated", all, delegated, false, cgroupUse, false},
		{"needs scope", all, shared, false, cgroupReexec, false},
		{"scope did not help", all, shared, true, cgroupNone, true},
		{"nothing works", all, noSystemd, false, cgroupNone, true},
	}
	for _, c := range cases {
		got, err := planCgroups(c.caps, c.info, c.inScope)
		if got != c.want || (err != nil) != c.err {
			t.Errorf("%s: plan %d err %v", c.name, got, err)
		}
	}
}
