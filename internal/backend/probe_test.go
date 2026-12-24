//go:build !windows

package backend

import (
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/profile"
	"github.com/nishant-dd-24/gitbox/internal/sysfilter"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

func probeReport() *verify.Report {
	return &verify.Report{
		UID: 1000,
		Status: map[string]string{
			"CapInh": "0000000000000000", "CapPrm": "0000000000000000", "CapEff": "0000000000000000",
			"CapBnd": "0000000000000000", "CapAmb": "0000000000000000", "NoNewPrivs": "1", "Seccomp": "2",
		},
		Namespaces: map[string]string{"user": "user:[2]", "mnt": "mnt:[2]", "pid": "pid:[2]", "net": "net:[2]", "ipc": "ipc:[2]", "uts": "uts:[2]", "cgroup": "cgroup:[2]"},
		Interfaces: []string{"lo"},
		Pids:       []int{1, 2},
		NestedUser: "blocked: operation not permitted",
		Syscalls:   filtered(),
		FilterHash: func() string { h, _ := sysfilter.Hash(sysfilter.Options{}); return h }(),
		TmpfsSizes: map[string]uint64{"/tmp": 1 << 20},
	}
}

var hostNS = map[string]string{"user": "user:[1]", "mnt": "mnt:[1]", "pid": "pid:[1]", "net": "net:[1]", "ipc": "ipc:[1]", "uts": "uts:[1]", "cgroup": "cgroup:[1]"}

func set(fs []Finding) profile.Set {
	var c Capabilities
	c.AddAll(fs)
	return c.Set
}

func TestProbeFindingsGoodReport(t *testing.T) {
	s := set(ProbeFindings(probeReport(), hostNS, map[string]uint64{"/tmp": 1 << 20}, 2, -1))
	for _, c := range []profile.Capability{profile.UserNS, profile.MountNS, profile.PIDNS, profile.NetNS,
		profile.IPCNS, profile.UTSNS, profile.NoNewPrivs, profile.NoCaps, profile.NoNestedUser, profile.SysFilter, profile.TmpfsSize} {
		if !s.Has(c) {
			t.Errorf("%s missing", c)
		}
	}
}

func TestProbeFindingsWeakReport(t *testing.T) {
	r := probeReport()
	r.Pids = []int{1, 2, 3, 4, 5}         // host processes visible
	r.Interfaces = []string{"lo", "eth0"} // real network
	r.Status["CapEff"] = "00000000a80425fb"
	r.Status["NoNewPrivs"] = "0"
	r.NestedUser = "created"
	r.TmpfsSizes["/tmp"] = 64 << 20
	r.Syscalls["keyctl"] = "allowed"
	s := set(ProbeFindings(r, hostNS, map[string]uint64{"/tmp": 1 << 20}, 2, -1))
	for _, c := range []profile.Capability{profile.PIDNS, profile.NetNS, profile.NoNewPrivs, profile.NoCaps, profile.NoNestedUser, profile.SysFilter, profile.TmpfsSize} {
		if s.Has(c) {
			t.Errorf("%s granted for a weak sandbox", c)
		}
	}
	if !s.Has(profile.MountNS) {
		t.Error("mount namespace lost")
	}
}

// filtered is the probe answers of a sandbox under Gitbox's filter.
func filtered() map[string]string {
	m := map[string]string{}
	for k, v := range sysfilter.Expected {
		m[k] = v
	}
	return m
}
