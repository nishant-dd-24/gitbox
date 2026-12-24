//go:build !windows

package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/cgroup"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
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

// PLAN 8.2: when the systemd user manager will not start a scope, strict
// refuses and standard runs without limits and says so. Neither tries
// the re-exec that would fail.
func TestCgroupPlanScopeProbeFails(t *testing.T) {
	old := probeScope
	t.Cleanup(func() { probeScope = old })
	all := profile.NewSet(profile.MemoryLimit, profile.PidsLimit, profile.CPULimit, profile.CgroupKill)
	f := &hostcheck.Facts{Cgroup: &cgroup.Info{Dir: "/sys/fs/cgroup/x", OtherProcs: true, SystemdRun: true}}
	t.Setenv(scopeEnv, "")
	for _, c := range []struct {
		name    profile.Name
		wantErr bool
		probe   error
		want    cgroupPlan
		say     string
	}{
		{profile.Strict, true, errors.New("no user manager"), cgroupNone, "cannot apply resource limits: no user manager"},
		{profile.Standard, false, errors.New("no user manager"), cgroupNone, "NOT ENFORCED in this session: memory, process and CPU limits (no user manager)"},
		{profile.Strict, false, nil, cgroupReexec, ""},
	} {
		probeScope = func() error { return c.probe }
		p, err := profile.Get(c.name)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		plan, err := cgroupPlanFor(all, f, p, Env{Stderr: &out})
		if plan != c.want || (err != nil) != c.wantErr || !strings.Contains(out.String(), c.say) {
			t.Errorf("%s probe %v: plan %d err %v said %q", c.name, c.probe, plan, err, out.String())
		}
	}
}
