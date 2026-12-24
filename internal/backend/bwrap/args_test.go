//go:build !windows

package bwrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/sandboxfs"
)

func fakeRoot(t *testing.T) string {
	t.Helper()
	r := t.TempDir()
	for _, d := range []string{"usr/bin", "usr/lib", "etc/ssl"} {
		os.MkdirAll(filepath.Join(r, d), 0o755)
	}
	os.Symlink("usr/bin", filepath.Join(r, "bin"))
	os.Symlink("usr/lib", filepath.Join(r, "lib"))
	os.WriteFile(filepath.Join(r, "etc/ld.so.cache"), nil, 0o644)
	os.Mkdir(filepath.Join(r, "proc"), 0o755)
	os.WriteFile(filepath.Join(r, "proc/keys"), nil, 0o444)
	return r
}

func baseSpec(t *testing.T) Spec {
	root := fakeRoot(t)
	return Spec{
		Self:       "/opt/gitbox/bin/gitbox",
		Workspace:  "/home/u/gitbox/workspaces/hello",
		Etc:        []sandboxfs.EtcFile{{Source: "/dev/shm/gitbox-1/abc/etc/passwd", Target: "/etc/passwd"}},
		HostRoot:   root,
		Sockets:    map[string]string{"/run/gitbox/egress.sock": "/dev/shm/gitbox-1/abc/egress.sock"},
		TmpfsBytes: 512 << 20,
		Env:        map[string]string{"HOME": "/home/gitbox", "PATH": "/usr/bin"},
		InfoFD:     3,
		Command:    []string{InsideBinary, "__init"},
	}
}

func indexOf(args []string, seq ...string) int {
	for i := 0; i+len(seq) <= len(args); i++ {
		match := true
		for j := range seq {
			if args[i+j] != seq[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func TestArgsLayout(t *testing.T) {
	s := baseSpec(t)
	args, err := Args(s)
	if err != nil {
		t.Fatal(err)
	}
	root := s.HostRoot
	must := [][]string{
		{"--unshare-user", "--unshare-all", "--disable-userns"},
		{"--die-with-parent"}, {"--new-session"}, {"--cap-drop", "ALL"}, {"--clearenv"},
		{"--info-fd", "3"},
		{"--ro-bind", root + "/usr", "/usr"},
		{"--symlink", "usr/bin", "/bin"},
		{"--symlink", "usr/lib", "/lib"},
		{"--ro-bind", "/dev/shm/gitbox-1/abc/etc/passwd", "/etc/passwd"},
		{"--ro-bind", root + "/etc/ssl", "/etc/ssl"},
		{"--ro-bind", root + "/etc/ld.so.cache", "/etc/ld.so.cache"},
		{"--dev", "/dev", "--remount-ro", "/dev"},
		{"--size", "536870912", "--perms", "0700", "--tmpfs", "/tmp"},
		{"--size", "536870912", "--perms", "0700", "--tmpfs", "/run"},
		{"--size", "536870912", "--perms", "0700", "--tmpfs", "/home/gitbox"},
		{"--ro-bind", "/opt/gitbox/bin/gitbox", InsideBinary},
		{"--size", "1048576", "--perms", "0755", "--tmpfs", "/run/gitbox", "--ro-bind", "/opt/gitbox/bin/gitbox", InsideBinary},
		{"--ro-bind", "/dev/shm/gitbox-1/abc/egress.sock", "/run/gitbox/egress.sock", "--remount-ro", "/run/gitbox"},
		{"--ro-bind", "/dev/null", "/proc/keys"},
		{"--bind", "/home/u/gitbox/workspaces/hello", "/workspace"},
		{"--setenv", "HOME", "/home/gitbox"},
		{"--remount-ro", "/", "--chdir", "/workspace", "--", InsideBinary, "__init"},
	}
	for _, seq := range must {
		if indexOf(args, seq...) < 0 {
			t.Errorf("missing %q in\n%s", seq, strings.Join(args, " "))
		}
	}
	// Absent host trees are not bound; host /etc as a whole never is.
	for _, bad := range [][]string{{"--ro-bind", root + "/etc", "/etc"}, {"--ro-bind", root + "/etc/localtime", "/etc/localtime"}, {"--share-net"},
		{"--ro-bind", "/dev/null", "/proc/key-users"}} { // not in the fake root
		if indexOf(args, bad...) >= 0 {
			t.Errorf("unexpected %q", bad)
		}
	}
	// Ordering: binds under /run come after the /run tmpfs; the root is
	// made read-only after every mount; the command is last.
	if indexOf(args, "--tmpfs", "/run") > indexOf(args, "--ro-bind", "/opt/gitbox/bin/gitbox", InsideBinary) {
		t.Error("/run tmpfs mounted after binds into /run")
	}
	if indexOf(args, "--remount-ro", "/") < indexOf(args, "--bind", "/home/u/gitbox/workspaces/hello", "/workspace") {
		t.Error("root remounted read-only before the last mount")
	}
	// Only the expected writable mounts exist.
	for i, a := range args {
		if a == "--bind" && args[i+2] != "/workspace" {
			t.Errorf("unexpected writable bind %q", args[i+2])
		}
		if a == "--dev-bind" || a == "--bind-try" || a == "--dev-bind-try" {
			t.Errorf("unexpected %s", a)
		}
	}
}

// F-05: the command line, which everyone can read, names no host path;
// the options bwrap reads instead are the ones Args gives.
func TestCommandLineNamesNoHostPath(t *testing.T) {
	s := baseSpec(t)
	s.ArgsFD = 8
	argv, options, err := CommandLine(s)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(argv, " "); got != "--args 8 -- "+InsideBinary+" __init" {
		t.Errorf("command line %q", got)
	}
	all, _ := Args(s)
	if want := strings.Join(all[:len(all)-len(s.Command)-1], "\x00") + "\x00"; string(options) != want {
		t.Errorf("options %q\nwant %q", options, want)
	}
	s.Workspace = "/home/u/a\x00--bind\x00/\x00/workspace"
	if _, _, err := CommandLine(s); err == nil {
		t.Error("a NUL in a path accepted")
	}
}

func TestArgsRejects(t *testing.T) {
	cases := map[string]func(*Spec){
		"relative workspace":  func(s *Spec) { s.Workspace = "ws" },
		"unclean workspace":   func(s *Spec) { s.Workspace = "/a/../etc" },
		"zero tmpfs":          func(s *Spec) { s.TmpfsBytes = 0 },
		"no command":          func(s *Spec) { s.Command = nil },
		"relative command":    func(s *Spec) { s.Command = []string{"sh"} },
		"etc outside etc":     func(s *Spec) { s.Etc = []sandboxfs.EtcFile{{Source: "/x", Target: "/usr/bin/sh"}} },
		"etc nested":          func(s *Spec) { s.Etc = []sandboxfs.EtcFile{{Source: "/x", Target: "/etc/ssl/certs"}} },
		"socket outside run":  func(s *Spec) { s.Sockets = map[string]string{"/workspace/s": "/x"} },
		"socket over binary":  func(s *Spec) { s.Sockets = map[string]string{InsideBinary: "/x"} },
		"bad env key":         func(s *Spec) { s.Env = map[string]string{"A=B": "c"} },
		"nul in env":          func(s *Spec) { s.Env = map[string]string{"A": "b\x00c"} },
		"newline in extra ro": func(s *Spec) { s.ExtraRO = []string{"/opt/x\n"} },
		"relative extra ro":   func(s *Spec) { s.ExtraRO = []string{"opt"} },
	}
	for name, mut := range cases {
		s := baseSpec(t)
		mut(&s)
		if _, err := Args(s); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSandboxEnv(t *testing.T) {
	env := SandboxEnv("0123456789abcdef", "/bin/bash", "xterm-kitty", map[string]string{"HTTPS_PROXY": "http://127.0.0.1:3128"})
	if env["HOME"] != "/home/gitbox" || env["TERM"] != "xterm-kitty" || env["GITBOX_SESSION"] != "0123456789abcdef" ||
		env["GIT_CONFIG_NOSYSTEM"] != "1" || env["HTTPS_PROXY"] == "" {
		t.Fatalf("%v", env)
	}
	if env := SandboxEnv("x", "/bin/sh", "$(evil)", nil); env["TERM"] != "xterm-256color" {
		t.Fatalf("hostile TERM kept: %q", env["TERM"])
	}
	for _, k := range []string{"SSH_AUTH_SOCK", "DISPLAY", "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR", "GH_TOKEN", "GITHUB_TOKEN"} {
		if _, ok := SandboxEnv("x", "/bin/sh", "", nil)[k]; ok {
			t.Errorf("%s present", k)
		}
	}
}

func TestIdentity(t *testing.T) {
	id := Detected("/usr/bin/bwrap", "/opt/gitbox").Identity()
	if id.Self != "/opt/gitbox" || id.InsideBinary != InsideBinary || id.UID != os.Getuid() || id.LimitsBy != backend.LimitsBySupervisor {
		t.Fatalf("%+v", id)
	}
}

func TestArgsWorkspaceReadOnly(t *testing.T) {
	s := baseSpec(t)
	s.WorkspaceRO = true
	args, err := Args(s)
	if err != nil {
		t.Fatal(err)
	}
	if indexOf(args, "--ro-bind", s.Workspace, WorkspaceDir) < 0 {
		t.Fatalf("workspace not bound read-only:\n%s", strings.Join(args, " "))
	}
	if indexOf(args, "--bind", s.Workspace, WorkspaceDir) >= 0 {
		t.Fatal("workspace also bound read-write")
	}
}
