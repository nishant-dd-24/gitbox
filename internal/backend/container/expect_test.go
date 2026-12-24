//go:build !windows

package container

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/sandboxfs"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

func touch(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// testSpec is a spec whose host paths exist, so binds can be identified.
func testSpec(t *testing.T, kind string) Spec {
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	ctl := filepath.Join(dir, "ctl")
	for _, d := range []string{ws, ctl} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return Spec{
		Kind: kind, Image: testImage, Name: "gitbox-abc", Label: "abc",
		Self: touch(t, filepath.Join(dir, "gitbox")), Workspace: ws, Control: ctl,
		EnvFile:    touch(t, filepath.Join(dir, "env")),
		Etc:        []sandboxfs.EtcFile{{Source: touch(t, filepath.Join(dir, "etc/passwd")), Target: "/etc/passwd"}},
		TmpfsBytes: 64 << 20, UID: 1000, GID: 1000, MemoryMiB: 512, Pids: 128, CPUs: 1.5,
		Command: []string{"sh"},
	}
}

// containerMounts is the mount table a rootless Docker container with
// the hardened arguments shows (runc defaults: masked and read-only /proc
// paths, /dev tmpfs, read-only /sys).
func containerMounts(t *testing.T, s Spec) []verify.Mount {
	dev := func(p string) string {
		d, err := devOf(p)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	ms := []verify.Mount{
		{Point: "/", FSType: "overlay", Options: "ro,relatime"},
		{Point: "/proc", FSType: "proc", Options: "rw,nosuid,nodev,noexec"},
		{Point: "/dev", FSType: "tmpfs", Options: "rw,nosuid"},
		{Point: "/dev/pts", FSType: "devpts", Options: "rw,nosuid,noexec"},
		{Point: "/dev/mqueue", FSType: "mqueue", Options: "rw,nosuid,nodev,noexec"},
		{Point: "/sys", FSType: "sysfs", Options: "ro,nosuid,nodev,noexec"},
		{Point: "/sys/fs/cgroup", FSType: "cgroup2", Options: "ro,nosuid,nodev,noexec"},
		{Point: "/sys/firmware", FSType: "tmpfs", Options: "ro"},
		{Point: "/proc/bus", FSType: "proc", Options: "ro,nosuid,nodev,noexec"},
		{Point: "/proc/sys", FSType: "proc", Options: "ro,nosuid,nodev,noexec"},
		{Point: "/proc/acpi", FSType: "tmpfs", Options: "ro"},
		{Point: "/proc/kcore", FSType: "devtmpfs", Options: "rw,nosuid"},
		{Point: "/proc/keys", FSType: "devtmpfs", Options: "rw,nosuid"},
		{Point: "/dev/null", FSType: "devtmpfs", Options: "rw,nosuid"},
		{Point: DockerInit, FSType: "ext4", Options: "ro,relatime"},
		{Point: runDir, FSType: "tmpfs", Options: "ro,nosuid,nodev"},
		{Point: InsideBinary, Root: s.Self, Dev: dev(s.Self), FSType: "ext4", Options: "ro"},
		{Point: EnvFile, Root: s.EnvFile, Dev: dev(s.EnvFile), FSType: "ext4", Options: "ro"},
		{Point: ControlDir, Root: s.Control, Dev: dev(s.Control), FSType: "ext4", Options: "ro"},
		{Point: WorkspaceDir, Root: s.Workspace, Dev: dev(s.Workspace), FSType: "ext4", Options: "rw"},
		{Point: "/etc/passwd", Root: s.Etc[0].Source, Dev: dev(s.Etc[0].Source), FSType: "ext4", Options: "ro"},
	}
	for _, p := range WritableTmpfs {
		ms = append(ms, verify.Mount{Point: p, FSType: "tmpfs", Options: "rw,nosuid,nodev"})
	}
	return ms
}

func TestExpectAcceptsRuntimeMounts(t *testing.T) {
	s := testSpec(t, Docker)
	e, err := Expect(s, 1024, []string{"HOME"}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	r := &verify.Report{Mounts: containerMounts(t, s)}
	if f := verify.CheckMounts(r, e.Policy); f.Err() != nil {
		t.Fatalf("%v", f)
	}
}

func TestExpectRefusesUnexpectedMounts(t *testing.T) {
	s := testSpec(t, Docker)
	e, err := Expect(s, 1024, nil, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, extra := range []verify.Mount{
		{Point: "/usr", FSType: "ext4", Options: "rw"},                       // writable host path
		{Point: "/run/docker.sock", FSType: "tmpfs", Options: "rw"},          // engine socket
		{Point: "/home/u", FSType: "ext4", Options: "ro"},                    // unlisted bind
		{Point: "/sys/kernel/security", FSType: "securityfs", Options: "rw"}, // writable /sys
		{Point: "/proc/sysrq-trigger", FSType: "proc", Options: "rw"},        // writable /proc entry
	} {
		r := &verify.Report{Mounts: append(containerMounts(t, s), extra)}
		if verify.CheckMounts(r, e.Policy).Err() == nil {
			t.Errorf("%s accepted", extra.Point)
		}
	}
	// A bind whose host file is not the expected one.
	ms := containerMounts(t, s)
	for i := range ms {
		if ms[i].Point == WorkspaceDir {
			ms[i].Root = "/home/u/other"
		}
	}
	if verify.CheckMounts(&verify.Report{Mounts: ms}, e.Policy).Err() == nil {
		t.Error("foreign workspace accepted")
	}
	// What holds Gitbox's own files must be read-only (F-06).
	for _, p := range []string{runDir, ControlDir} {
		ms := containerMounts(t, s)
		for i := range ms {
			if ms[i].Point == p {
				ms[i].Options = "rw"
			}
		}
		if verify.CheckMounts(&verify.Report{Mounts: ms}, e.Policy).Err() == nil {
			t.Errorf("writable %s accepted", p)
		}
	}
	// The control directory must be present.
	var noCtl []verify.Mount
	for _, m := range containerMounts(t, s) {
		if m.Point != ControlDir {
			noCtl = append(noCtl, m)
		}
	}
	if verify.CheckMounts(&verify.Report{Mounts: noCtl}, e.Policy).Err() == nil {
		t.Error("missing control directory accepted")
	}
}

func TestExpectPodmanInit(t *testing.T) {
	s := testSpec(t, Podman)
	e, err := Expect(s, 1024, nil, -1)
	if err != nil {
		t.Fatal(err)
	}
	ms := containerMounts(t, s)
	for i := range ms {
		if ms[i].Point == DockerInit {
			ms[i].Point = PodmanInit
		}
	}
	if f := verify.CheckMounts(&verify.Report{Mounts: ms}, e.Policy); f.Err() != nil {
		t.Fatalf("%v", f)
	}
}

// Docker mounts its init at /sbin/docker-init. Where the image's /sbin is
// a link, as in the image contrib/container builds, the mount is seen
// behind it (F-19). It is accepted there read-only, and only for Docker.
func TestExpectDockerInitBehindALink(t *testing.T) {
	check := func(kind, point, options string) error {
		s := testSpec(t, kind)
		e, err := Expect(s, 1024, nil, 1000)
		if err != nil {
			t.Fatal(err)
		}
		ms := containerMounts(t, s)
		for i := range ms {
			if ms[i].Point == DockerInit {
				ms[i].Point, ms[i].Options = point, options
			}
		}
		return verify.CheckMounts(&verify.Report{Mounts: ms}, e.Policy).Err()
	}
	for _, p := range []string{"/sbin/docker-init", "/usr/sbin/docker-init", "/usr/bin/docker-init"} {
		if err := check(Docker, p, "ro,relatime"); err != nil {
			t.Errorf("%s refused: %v", p, err)
		}
		if check(Docker, p, "rw,relatime") == nil {
			t.Errorf("writable %s accepted", p)
		}
		if check(Podman, p, "ro,relatime") == nil {
			t.Errorf("%s accepted under Podman", p)
		}
	}
	for _, p := range []string{"/usr/sbin", "/usr/sbin/docker-init2", "/usr/local/sbin/docker-init"} {
		if check(Docker, p, "ro,relatime") == nil {
			t.Errorf("%s accepted", p)
		}
	}
}

// The engine-added paths seen on the first run against real rootless
// Podman: accepted read-only, refused writable, and .containerenv only
// under Podman.
func TestExpectEngineReadOnlyPaths(t *testing.T) {
	env := verify.Mount{Point: "/run/.containerenv", Root: "/containers/overlay-containers/x/userdata/.containerenv", FSType: "tmpfs", Options: "ro,nosuid,nodev,noexec"}
	blk := verify.Mount{Point: "/sys/dev/block", Root: "/", FSType: "tmpfs", Options: "ro"}
	check := func(kind string, extra verify.Mount) error {
		s := testSpec(t, kind)
		e, err := Expect(s, 1024, nil, -1)
		if err != nil {
			t.Fatal(err)
		}
		ms := containerMounts(t, s)
		if kind == Podman {
			for i := range ms {
				if ms[i].Point == DockerInit {
					ms[i].Point = PodmanInit
				}
			}
		}
		return verify.CheckMounts(&verify.Report{Mounts: append(ms, extra)}, e.Policy).Err()
	}
	for _, m := range []verify.Mount{env, blk} {
		if err := check(Podman, m); err != nil {
			t.Errorf("podman %s refused: %v", m.Point, err)
		}
		rw := m
		rw.Options = "rw"
		if check(Podman, rw) == nil {
			t.Errorf("podman writable %s accepted", m.Point)
		}
	}
	if check(Docker, blk) != nil {
		t.Error("docker read-only /sys/dev/block refused")
	}
	if check(Docker, env) == nil {
		t.Error("docker /run/.containerenv accepted")
	}
}

// fakeProc builds /proc/<pid>/{ns/*,status,cgroup} and a cgroup tree.
func fakeProc(t *testing.T, peer, init, ppid int, ns string, cg map[string]string) (string, string) {
	proc, root := t.TempDir(), t.TempDir()
	for _, pid := range []int{peer, init} {
		d := filepath.Join(proc, itoa(pid))
		if err := os.MkdirAll(filepath.Join(d, "ns"), 0o700); err != nil {
			t.Fatal(err)
		}
		for _, k := range verify.NamespaceKinds {
			if err := os.Symlink(k+":["+ns+"]", filepath.Join(d, "ns", k)); err != nil {
				t.Fatal(err)
			}
		}
	}
	d := filepath.Join(proc, itoa(peer))
	if err := os.WriteFile(filepath.Join(d, "status"), []byte("Name:\tgitbox\nPPid:\t"+itoa(ppid)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "cgroup"), []byte("0::/user.slice/docker-x.scope\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cgDir := filepath.Join(root, "user.slice/docker-x.scope")
	if err := os.MkdirAll(cgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for f, v := range cg {
		if err := os.WriteFile(filepath.Join(cgDir, f), []byte(v+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return proc, root
}

var goodCgroup = map[string]string{"memory.max": "536870912", "memory.swap.max": "0", "pids.max": "128", "cpu.max": "150000 100000"}

func nsReport(ns string) *verify.Report {
	r := &verify.Report{Namespaces: map[string]string{}}
	for _, k := range verify.NamespaceKinds {
		r.Namespaces[k] = k + ":[" + ns + "]"
	}
	return r
}

func TestReadHostViewAndTie(t *testing.T) {
	proc, root := fakeProc(t, 4242, 4241, 4241, "77", goodCgroup)
	h := ReadHostView(proc, root, 4242, 1000, 4241)
	if len(h.Errors) > 0 || h.PeerPPID != 4241 || h.Cgroup["cpu.max"] != "150000 100000" {
		t.Fatalf("%+v", h)
	}
	if f := CheckTie(nsReport("77"), h, 1000); !f.OK {
		t.Fatal(f)
	}
	for name, c := range map[string]struct {
		r   *verify.Report
		uid int
		h   func(HostView) HostView
	}{
		"other uid":         {nsReport("77"), 1001, func(h HostView) HostView { return h }},
		"not init's child":  {nsReport("77"), 1000, func(h HostView) HostView { h.PeerPPID = 1; return h }},
		"other namespaces":  {nsReport("78"), 1000, func(h HostView) HostView { return h }},
		"unreadable":        {nsReport("77"), 1000, func(h HostView) HostView { h.Errors = []string{"x"}; return h }},
		"no peer":           {nsReport("77"), 1000, func(h HostView) HostView { h.PeerPID = 0; return h }},
		"init elsewhere ns": {nsReport("77"), 1000, func(h HostView) HostView { h.InitNS = map[string]string{"user": "user:[1]"}; return h }},
	} {
		hv := c.h(*h)
		if f := CheckTie(c.r, &hv, c.uid); f.OK {
			t.Errorf("%s: accepted", name)
		}
	}
	// A missing peer process is an error, never a pass.
	if h := ReadHostView(proc, root, 9999, 1000, 4241); len(h.Errors) == 0 {
		t.Error("missing process read without error")
	}
}

func TestCheckLimits(t *testing.T) {
	want := Limits{MemoryBytes: 512 << 20, Pids: 128, CPUs: 1.5}
	if f := CheckLimits(&HostView{Cgroup: goodCgroup}, want); f.Err() != nil {
		t.Fatal(f)
	}
	for f, v := range map[string]string{
		"memory.max": "max", "memory.swap.max": "max", "pids.max": "max", "cpu.max": "max 100000",
	} {
		cg := map[string]string{}
		for k, x := range goodCgroup {
			cg[k] = x
		}
		cg[f] = v
		if CheckLimits(&HostView{Cgroup: cg}, want).Err() == nil {
			t.Errorf("%s=%s accepted", f, v)
		}
		delete(cg, f)
		if f != "memory.swap.max" && CheckLimits(&HostView{Cgroup: cg}, want).Err() == nil {
			t.Errorf("missing %s accepted", f)
		}
	}
	if CheckLimits(&HostView{Cgroup: goodCgroup, CgroupErrors: []string{"hybrid"}}, want).Err() == nil {
		t.Error("unreadable cgroup accepted")
	}
	got := CheckLimits(nil, Limits{})
	if got.Err() != nil || len(got) != 3 || !strings.Contains(got[0].Detail, "no limit") {
		t.Fatal(got)
	}
}

// A read-only workspace launch must refuse a writable /workspace and
// accept a read-only one.
func TestExpectWorkspaceReadOnly(t *testing.T) {
	s := testSpec(t, Docker)
	s.WorkspaceRO = true
	e, err := Expect(s, 1024, nil, 1000)
	if err != nil {
		t.Fatal(err)
	}
	ms := containerMounts(t, s)
	if f := verify.CheckMounts(&verify.Report{Mounts: ms}, e.Policy); f.Err() == nil {
		t.Fatal("writable workspace accepted for a read-only launch")
	}
	for i := range ms {
		if ms[i].Point == WorkspaceDir {
			ms[i].Options = "ro"
		}
	}
	if f := verify.CheckMounts(&verify.Report{Mounts: ms}, e.Policy); f.Err() != nil {
		t.Fatalf("%v", f)
	}
}
