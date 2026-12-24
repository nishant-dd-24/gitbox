//go:build !windows

package verify

import (
	"strings"
	"testing"
)

func policy() MountPolicy {
	return MountPolicy{
		Writable: map[string]string{"/tmp": "tmpfs", "/workspace": "", "/proc": "proc"},
		ReadOnly: []string{"/", "/usr", "/etc/"},
		Binds: map[string]BindExpect{
			"/workspace": {Dev: "254:0", HostPath: "/home/u/gitbox/workspaces/hello", Writable: true},
			"/usr":       {Dev: "254:0", HostPath: "/usr"},
		},
		Required: []string{"/", "/workspace"},
	}
}

func goodMounts() []Mount {
	return []Mount{
		{Point: "/", Root: "/newroot", Dev: "0:44", FSType: "tmpfs", Options: "ro,nosuid"},
		{Point: "/usr", Root: "/usr", Dev: "254:0", FSType: "ext4", Options: "ro,nosuid,nodev"},
		{Point: "/etc/passwd", Root: "/dev/shm/x/etc/passwd", Dev: "0:30", FSType: "tmpfs", Options: "ro"},
		{Point: "/proc", Root: "/", Dev: "0:45", FSType: "proc", Options: "rw,nosuid"},
		{Point: "/tmp", Root: "/", Dev: "0:48", FSType: "tmpfs", Options: "rw"},
		{Point: "/workspace", Root: "/home/u/gitbox/workspaces/hello", Dev: "254:0", FSType: "ext4", Options: "rw,nosuid"},
	}
}

func TestCheckMounts(t *testing.T) {
	r := &Report{Mounts: goodMounts()}
	if f := CheckMounts(r, policy()); f.Err() != nil {
		t.Fatal(f.Err())
	}
	cases := map[string]func([]Mount) []Mount{
		"writable root":        func(m []Mount) []Mount { m[0].Options = "rw"; return m },
		"writable usr":         func(m []Mount) []Mount { m[1].Options = "rw,nosuid"; return m },
		"host home bound":      func(m []Mount) []Mount { return append(m, Mount{Point: "/home/u", Root: "/home/u", Options: "ro"}) },
		"nested etc":           func(m []Mount) []Mount { return append(m, Mount{Point: "/etc/ssl/private", Options: "ro"}) },
		"wrong workspace":      func(m []Mount) []Mount { m[5].Root = "/home/u"; return m },
		"workspace other disk": func(m []Mount) []Mount { m[5].Dev = "8:1"; return m },
		"workspace read-only":  func(m []Mount) []Mount { m[5].Options = "ro"; return m },
		"tmp not tmpfs":        func(m []Mount) []Mount { m[4].FSType = "ext4"; return m },
		"no workspace":         func(m []Mount) []Mount { return m[:5] },
		"docker socket":        func(m []Mount) []Mount { return append(m, Mount{Point: "/run/docker.sock", Options: "rw"}) },
	}
	for name, mut := range cases {
		r := &Report{Mounts: mut(goodMounts())}
		if CheckMounts(r, policy()).Err() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCheckFileLimit(t *testing.T) {
	if f := CheckFileLimit(&Report{NoFile: [2]uint64{1024, 1024}}, 1024); !f.OK {
		t.Fatal(f)
	}
	for _, v := range [][2]uint64{{1024, 4096}, {2048, 2048}, {0, 0}} {
		if f := CheckFileLimit(&Report{NoFile: v}, 1024); f.OK {
			t.Errorf("%v accepted", v)
		}
	}
}

func TestCheckFDs(t *testing.T) {
	r := &Report{FDs: []FD{{0, "/dev/null"}, {1, "pipe:[1]"}, {2, "pipe:[1]"}, {5, "anon_inode:[eventpoll]"}, {6, "anon_inode:[eventfd]"}}}
	if f := CheckFDs(r, []int{0, 1, 2}); !f.OK {
		t.Fatal(f)
	}
	r.FDs = append(r.FDs, FD{7, "/home/u/.ssh/id_ed25519"})
	if f := CheckFDs(r, []int{0, 1, 2}); f.OK || !strings.Contains(f.Detail, "id_ed25519") {
		t.Fatal("leaked descriptor accepted")
	}
}

func TestCheckEnv(t *testing.T) {
	allowed := map[string]bool{"HOME": true, "PATH": true}
	if f := CheckEnv(&Report{Env: []string{"HOME", "PATH"}}, allowed); !f.OK {
		t.Fatal(f)
	}
	if f := CheckEnv(&Report{Env: []string{"HOME", "SSH_AUTH_SOCK"}}, allowed); f.OK {
		t.Fatal("SSH_AUTH_SOCK accepted")
	}
}

func TestReadMountInfoDev(t *testing.T) {
	ms, err := ReadMountInfo("/proc/self/mountinfo")
	if err != nil || len(ms) == 0 || !strings.Contains(ms[0].Dev, ":") {
		t.Fatalf("%v %v", ms, err)
	}
}
