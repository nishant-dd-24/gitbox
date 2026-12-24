//go:build !windows

package verify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/sysfilter"
)

func goodReport() *Report {
	return &Report{
		UID: 1000,
		Status: map[string]string{
			"CapInh": "0000000000000000", "CapPrm": "0000000000000000", "CapEff": "0000000000000000",
			"CapBnd": "0000000000000000", "CapAmb": "0000000000000000", "NoNewPrivs": "1", "Seccomp": "2",
		},
		Namespaces: map[string]string{"user": "user:[2]", "mnt": "mnt:[2]", "pid": "pid:[2]", "net": "net:[2]", "ipc": "ipc:[2]", "uts": "uts:[2]", "cgroup": "cgroup:[2]"},
		Interfaces: []string{"lo"},
		DirectDial: map[string]string{"1.1.1.1:443": "failed: connect: network is unreachable"},
		Pids:       []int{1, 2},
		NestedUser: "blocked: no space left on device",
		Syscalls:   filtered(),
		FilterHash: defaultHash(),
		TmpfsSizes: map[string]uint64{"/tmp": 1 << 20},
	}
}

func hostNS() map[string]string {
	return map[string]string{"user": "user:[1]", "mnt": "mnt:[1]", "pid": "pid:[1]", "net": "net:[1]", "ipc": "ipc:[1]", "uts": "uts:[1]", "cgroup": "cgroup:[1]"}
}

func TestGoodReportPasses(t *testing.T) {
	r := goodReport()
	var fs Findings
	fs = append(fs, CheckNamespaces(r, hostNS(), NamespaceKinds)...)
	fs = append(fs, CheckPrivileges(r)...)
	fs = append(fs, CheckUID(r, -1))
	fs = append(fs, CheckNestedUserNS(r), CheckSyscallFilter(r, sysfilter.Options{}), CheckCoreLimit(r), CheckNetwork(r), CheckRoutes(r), CheckDirectEgress(r), CheckPids(r, 4), CheckCollectErrors(r))
	fs = append(fs, CheckTmpfsSize(r, map[string]uint64{"/tmp": 1 << 20})...)
	if err := fs.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestEachViolationIsCaught(t *testing.T) {
	cases := map[string]func(*Report) Findings{
		"shared net ns": func(r *Report) Findings {
			r.Namespaces["net"] = "net:[1]"
			return CheckNamespaces(r, hostNS(), NamespaceKinds)
		},
		"missing ns": func(r *Report) Findings {
			delete(r.Namespaces, "pid")
			return CheckNamespaces(r, hostNS(), NamespaceKinds)
		},
		"effective caps": func(r *Report) Findings { r.Status["CapEff"] = "0000000000000400"; return CheckPrivileges(r) },
		"bounding caps":  func(r *Report) Findings { r.Status["CapBnd"] = "000001ffffffffff"; return CheckPrivileges(r) },
		"no nnp":         func(r *Report) Findings { r.Status["NoNewPrivs"] = "0"; return CheckPrivileges(r) },
		"root uid":       func(r *Report) Findings { r.UID = 0; return Findings{CheckUID(r, -1)} },
		"nested userns":  func(r *Report) Findings { r.NestedUser = "allowed"; return Findings{CheckNestedUserNS(r)} },
		"no seccomp": func(r *Report) Findings {
			r.Status["Seccomp"] = "0"
			return Findings{CheckSyscallFilter(r, sysfilter.Options{})}
		},
		"core dumps": func(r *Report) Findings { r.Core = [2]uint64{0, 1 << 30}; return Findings{CheckCoreLimit(r)} },
		"keyctl allowed": func(r *Report) Findings {
			r.Syscalls["keyctl"] = "allowed"
			return Findings{CheckSyscallFilter(r, sysfilter.Options{})}
		},
		"probe missing": func(r *Report) Findings {
			delete(r.Syscalls, "setns")
			return Findings{CheckSyscallFilter(r, sysfilter.Options{})}
		},
		"other filter": func(r *Report) Findings {
			r.FilterHash = "0123"
			return Findings{CheckSyscallFilter(r, sysfilter.Options{})}
		},
		"no filter hash": func(r *Report) Findings {
			r.FilterHash = ""
			return Findings{CheckSyscallFilter(r, sysfilter.Options{})}
		},
		"debugging filter": func(r *Report) Findings {
			r.FilterHash, _ = sysfilter.Hash(sysfilter.Options{Debugging: true})
			return Findings{CheckSyscallFilter(r, sysfilter.Options{})}
		},
		"eth0": func(r *Report) Findings { r.Interfaces = []string{"eth0", "lo"}; return Findings{CheckNetwork(r)} },
		"route": func(r *Report) Findings {
			r.Routes = []string{"ipv4 eth0 dest 00000000"}
			return Findings{CheckRoutes(r)}
		},
		"direct reach": func(r *Report) Findings {
			r.DirectDial["8.8.8.8:53"] = "connected"
			return Findings{CheckDirectEgress(r)}
		},
		"untested":  func(r *Report) Findings { r.DirectDial = nil; return Findings{CheckDirectEgress(r)} },
		"host pids": func(r *Report) Findings { r.Pids = make([]int, 300); return Findings{CheckPids(r, 4)} },
		"no proc":   func(r *Report) Findings { r.Pids = nil; return Findings{CheckPids(r, 4)} },
		"big tmpfs": func(r *Report) Findings {
			r.TmpfsSizes["/tmp"] = 8 << 30
			return CheckTmpfsSize(r, map[string]uint64{"/tmp": 1 << 20})
		},
		"unmeasured tmpfs": func(r *Report) Findings { return CheckTmpfsSize(r, map[string]uint64{"/home": 1}) },
		"collect error":    func(r *Report) Findings { r.Errors = []string{"x"}; return Findings{CheckCollectErrors(r)} },
	}
	for name, f := range cases {
		if f(goodReport()).Err() == nil {
			t.Errorf("%s: violation not detected", name)
		}
	}
}

func TestReadMountInfo(t *testing.T) {
	p := filepath.Join(t.TempDir(), "mi")
	os.WriteFile(p, []byte(`90 59 0:44 /newroot / rw,nosuid,nodev,relatime - tmpfs tmpfs rw,uid=1000
91 90 254:0 /usr /usr ro,nosuid,nodev,relatime - ext4 /dev/vda rw
102 90 0:49 / /home/gitbox rw,nosuid - tmpfs tmpfs rw,size=1024k
103 90 254:0 /home/me/gitbox/workspaces/my\040repo /workspace rw,nosuid shared:1 - ext4 /dev/vda rw
`), 0o644)
	ms, err := ReadMountInfo(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 4 || ms[1].Point != "/usr" || !ms[1].ReadOnly() || ms[0].ReadOnly() {
		t.Fatalf("%+v", ms)
	}
	if ms[3].Root != "/home/me/gitbox/workspaces/my repo" || ms[3].FSType != "ext4" {
		t.Fatalf("%+v", ms[3])
	}
	os.WriteFile(p, []byte("garbage\n"), 0o644)
	if _, err := ReadMountInfo(p); err == nil {
		t.Fatal("malformed mountinfo accepted")
	}
}

func TestReadInterfaces(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dev")
	os.WriteFile(p, []byte("Inter-|   Receive\n face |bytes\n    lo: 0 0\n  eth0: 1 2\n"), 0o644)
	ifs, err := ReadInterfaces(p)
	if err != nil || strings.Join(ifs, ",") != "eth0,lo" {
		t.Fatalf("%v %v", ifs, err)
	}
}

func TestCollectOnHost(t *testing.T) {
	r := Collect([]string{os.TempDir()}, "")
	if len(r.Namespaces) != len(NamespaceKinds) || r.Status["CapBnd"] == "" || len(r.Mounts) == 0 {
		t.Fatalf("collect incomplete: %+v", r)
	}
	if r.NestedUser != "untested" {
		t.Fatal("no helper given, must be untested")
	}
	// On the host itself the namespace check must fail.
	host, err := HostNamespaces()
	if err != nil {
		t.Fatal(err)
	}
	if CheckNamespaces(r, host, NamespaceKinds).Err() == nil {
		t.Fatal("host process passed the namespace check")
	}
}

func TestForeignRoutes(t *testing.T) {
	dir := t.TempDir()
	v4 := filepath.Join(dir, "route")
	v6 := filepath.Join(dir, "ipv6_route")
	os.WriteFile(v4, []byte("Iface\tDestination\tGateway\n"), 0o600)
	os.WriteFile(v6, []byte("00000000000000000000000000000001 80 00000000000000000000000000000000 00 00000000000000000000000000000000 00000000 00000001 00000000 80200001 lo\n"), 0o600)
	if rt, err := ForeignRoutes(v4, v6); err != nil || len(rt) != 0 {
		t.Fatalf("loopback-only tables: %v, %v", rt, err)
	}
	os.WriteFile(v4, []byte("Iface\tDestination\tGateway\neth0\t00000000\t0102A8C0\n"), 0o600)
	os.WriteFile(v6, []byte("00000000000000000000000000000000 00 00000000000000000000000000000000 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003 eth0\n"), 0o600)
	rt, err := ForeignRoutes(v4, filepath.Join(dir, "missing"))
	if err != nil || len(rt) != 1 || !strings.Contains(rt[0], "eth0") {
		t.Fatalf("ipv4 default route: %v, %v", rt, err)
	}
	if rt, _ := ForeignRoutes(v4, v6); len(rt) != 2 {
		t.Fatalf("both families: %v", rt)
	}
}

func TestCheckUIDRootless(t *testing.T) {
	r := goodReport()
	r.UID = 0
	cases := map[string]bool{
		"0 1000 1\n1 100000 65536\n": true,
		"0 1000 1":                   true,
		"0 0 4294967295":             false, // the host's own root
		"0 1001 1\n1 100000 65536":   false, // someone else
		"0 1000 2":                   false, // more than the user
		"0 100000 65536":             false,
		"1 1000 1\n0 100000 1":       false, // user is not uid 0
		"0 1000 1\n1 999 2":          false, // user mapped twice
		"":                           false,
		"garbage":                    false,
	}
	for m, want := range cases {
		r.UIDMap = m
		if got := CheckUID(r, 1000); got.OK != want {
			t.Errorf("uid_map %q: ok=%v (%s), want %v", m, got.OK, got.Detail, want)
		}
	}
	r.UIDMap = "0 1000 1"
	if CheckUID(r, -1).OK {
		t.Error("uid 0 accepted without rootAs")
	}
	r.UID = 1000
	if !CheckUID(r, -1).OK {
		t.Error("ordinary uid refused")
	}
}

// defaultHash is the hash of Gitbox's default filter on this machine.
func defaultHash() string {
	h, _ := sysfilter.Hash(sysfilter.Options{})
	return h
}

// filtered is the probe answers of a sandbox under Gitbox's filter.
func filtered() map[string]string {
	m := map[string]string{}
	for k, v := range sysfilter.Expected {
		m[k] = v
	}
	return m
}
