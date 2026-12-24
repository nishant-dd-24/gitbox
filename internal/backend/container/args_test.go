//go:build !windows

package container

import (
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/sandboxfs"
)

const testImage = "ghcr.io/nishant-dd-24/gitbox-runtime@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func goodSpec(kind string) Spec {
	return Spec{
		Kind: kind, Image: testImage, Name: "gitbox-abc123", Label: "abc123",
		Self: "/usr/local/bin/gitbox", Workspace: "/home/u/gitbox/workspaces/o/r",
		Etc:        []sandboxfs.EtcFile{{Source: "/dev/shm/gitbox-1000/s/etc/passwd", Target: "/etc/passwd"}},
		ExtraRO:    []string{"/opt/go"},
		Sockets:    map[string]string{"/run/gitbox/egress.sock": "/dev/shm/gitbox-1000/s/egress.sock"},
		EnvFile:    "/dev/shm/gitbox-1000/s/env",
		Control:    "/dev/shm/gitbox-1000/s/ctl",
		TmpfsBytes: 512 << 20, UID: 1000, GID: 1000,
		MemoryMiB: 2048, CPUs: 1.5, Pids: 256,
		Command: []string{InsideBinary, "__init", "--", "bash"},
	}
}

func has(args []string, seq ...string) bool {
	for i := 0; i+len(seq) <= len(args); i++ {
		match := true
		for j := range seq {
			if args[i+j] != seq[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func TestArgsHardening(t *testing.T) {
	for _, kind := range []string{Docker, Podman} {
		args, err := Args(goodSpec(kind))
		if err != nil {
			t.Fatal(err)
		}
		for _, seq := range [][]string{
			{"run", "--rm"}, {"--pull=never"}, {"--read-only"}, {"--cap-drop", "ALL"},
			{"--security-opt", "no-new-privileges"}, {"--network", "none"}, {"--ipc", "none"},
			{"--init"}, {"--log-driver", "none"}, {"--interactive"},
			{"--volume", "/dev/shm/gitbox-1000/s/ctl:" + ControlDir + ":ro"}, {"--pids-limit", "256"},
			{"--memory", "2048m", "--memory-swap", "2048m"}, {"--cpus", "1.5"},
			{"--volume", "/usr/local/bin/gitbox:" + InsideBinary + ":ro"},
			{"--volume", "/opt/go:/opt/go:ro"},
			{"--volume", "/dev/shm/gitbox-1000/s/egress.sock:/run/gitbox/egress.sock:ro"},
			{"--tmpfs", "/run/gitbox:ro,nosuid,nodev,size=1048576,mode=0755"},
			{"--volume", "/home/u/gitbox/workspaces/o/r:/workspace", "--workdir", "/workspace"},
			{testImage, InsideBinary, "__init", "--", "bash"},
		} {
			if !has(args, seq...) {
				t.Errorf("%s: missing %q in %q", kind, seq, args)
			}
		}
		for _, a := range args {
			switch a {
			case "--privileged", "-v", "--pid", "--uts", "--userns=host", "host", "--publish", "-p", "-P",
				"--cap-add", "--device", "--volumes-from", "--mount", "-e", "--env", "-it", "-t", "--tty", "-i":
				t.Errorf("%s: forbidden argument %q", kind, a)
			}
			for _, bad := range []string{"docker.sock", "podman.sock", "unconfined", "SSH_AUTH_SOCK", ".ssh", ":/home/u"} {
				if strings.Contains(a, bad) {
					t.Errorf("%s: forbidden %q in %q", kind, bad, a)
				}
			}
		}
		// Command follows the image directly; nothing after it is an option.
		if args[len(args)-5] != testImage {
			t.Errorf("%s: image is not right before the command: %q", kind, args)
		}
	}
}

func TestArgsUserMapping(t *testing.T) {
	d, _ := Args(goodSpec(Docker))
	if !has(d, "--user", "0:0") || has(d, "--userns", "keep-id") || has(d, "--read-only-tmpfs=false") {
		t.Errorf("docker: %q", d)
	}
	p, _ := Args(goodSpec(Podman))
	if !has(p, "--read-only-tmpfs=false", "--userns", "keep-id", "--user", "1000:1000") {
		t.Errorf("podman: %q", p)
	}
	if !has(p, "--tmpfs", "/tmp:rw,nosuid,nodev,size=536870912,mode=1777") {
		t.Errorf("podman tmpfs mode: %q", p)
	}
}

func TestArgsProbeWithoutWorkspace(t *testing.T) {
	s := goodSpec(Docker)
	s.Workspace = ""
	args, err := Args(s)
	if err != nil {
		t.Fatal(err)
	}
	if !has(args, "--workdir", "/tmp") || strings.Contains(strings.Join(args, " "), ":/workspace") {
		t.Errorf("%q", args)
	}
}

func TestArgsRejects(t *testing.T) {
	cases := map[string]func(*Spec){
		"engine":         func(s *Spec) { s.Kind = "lxc" },
		"tag image":      func(s *Spec) { s.Image = "debian:bookworm" },
		"short digest":   func(s *Spec) { s.Image = "debian@sha256:abcd" },
		"option image":   func(s *Spec) { s.Image = "--privileged@sha256:" + strings.Repeat("a", 64) },
		"name":           func(s *Spec) { s.Name = "other" },
		"relative self":  func(s *Spec) { s.Self = "gitbox" },
		"colon":          func(s *Spec) { s.Workspace = "/home/u/a:b" },
		"comma":          func(s *Spec) { s.ExtraRO = []string{"/opt/a,b"} },
		"root toolchain": func(s *Spec) { s.ExtraRO = []string{"/"} },
		"covers /run":    func(s *Spec) { s.ExtraRO = []string{"/run"} },
		"covers etc":     func(s *Spec) { s.ExtraRO = []string{"/etc"} },
		"socket path":    func(s *Spec) { s.Sockets = map[string]string{"/run/x.sock": "rel"} },
		"no tmpfs":       func(s *Spec) { s.TmpfsBytes = 0 },
		"root uid":       func(s *Spec) { s.UID = 0 },
		"negative":       func(s *Spec) { s.Pids = -1 },
		"no command":     func(s *Spec) { s.Command = nil },
	}
	for name, mod := range cases {
		s := goodSpec(Podman)
		mod(&s)
		if _, err := Args(s); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestValidImage(t *testing.T) {
	if err := ValidImage(testImage); err != nil {
		t.Error(err)
	}
	if err := ValidImage("docker.io/library/debian@sha256:" + strings.Repeat("0", 64)); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", "debian", "debian:12", "debian@sha256:" + strings.Repeat("0", 63), "Debian@sha256:" + strings.Repeat("0", 64)} {
		if ValidImage(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestArgsWorkspaceReadOnly(t *testing.T) {
	s := goodSpec(Docker)
	s.WorkspaceRO = true
	args, err := Args(s)
	if err != nil {
		t.Fatal(err)
	}
	if !has(args, "--volume", s.Workspace+":"+WorkspaceDir+":ro", "--workdir", WorkspaceDir) {
		t.Fatalf("workspace not mounted read-only: %q", args)
	}
	if has(args, "--volume", s.Workspace+":"+WorkspaceDir) {
		t.Fatal("workspace also mounted read-write")
	}
}
