//go:build !windows

package bwrap

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/sandboxfs"
)

// Spec describes one sandbox for the argument builder. Every path is a
// host path except the map keys of Sockets and the Command, which are
// sandbox paths.
type Spec struct {
	Self        string              // the gitbox executable, bound at InsideBinary
	Workspace   string              // validated workspace dir, bound rw at /workspace
	WorkspaceRO bool                // bind it read-only instead
	Etc         []sandboxfs.EtcFile // generated files (bound ro)
	HostRoot    string              // "/" normally; tests point it at a fake tree
	ExtraRO     []string            // toolchain paths, bound ro at the same path
	Sockets     map[string]string   // sandbox path -> host socket path
	TmpfsBytes  int64               // size of each writable tmpfs
	Env         map[string]string   // complete environment of the sandbox
	InfoFD      int                 // bwrap --info-fd, or -1
	ArgsFD      int                 // descriptor CommandLine has bwrap read its options from
	Command     []string            // argv inside the sandbox
	// Broker is set when descriptor 7 carries a service's control socket
	// (sandboxinit.BrokerFD, D-078 b); the verification then expects it.
	Broker bool
}

// Sandbox paths.
const (
	WorkspaceDir = "/workspace"
	sandboxRun   = "/run/gitbox"
)

// runSize bounds the small tmpfs at sandboxRun, which holds nothing but
// mount points and is read-only.
const runSize = 1 << 20

// maskedProc are files of /proc that name things of the host's: the keys
// of the user's kernel keyrings, and how many each user has. They are
// covered by /dev/null on a mount without devices, so they cannot be
// opened at all.
var maskedProc = []string{"/proc/key-users", "/proc/keys"}

// masked returns the files of maskedProc this kernel has.
func masked(hostRoot string) []string {
	var out []string
	for _, p := range maskedProc {
		if _, err := os.Lstat(filepath.Join(hostRoot, p)); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// writableTmpfs are the only writable locations besides /workspace.
var writableTmpfs = []string{"/tmp", "/run", sandboxfs.HomeDir}

var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func cleanAbs(p string) error {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return fmt.Errorf("path %q is not absolute and clean", p)
	}
	if strings.ContainsAny(p, "\x00\n") {
		return fmt.Errorf("path %q contains a control character", p)
	}
	return nil
}

func (s *Spec) validate() error {
	for _, p := range []string{s.Self, s.Workspace} {
		if err := cleanAbs(p); err != nil {
			return err
		}
	}
	if s.HostRoot == "" {
		s.HostRoot = "/"
	}
	if s.TmpfsBytes <= 0 {
		return fmt.Errorf("tmpfs size must be positive")
	}
	if len(s.Command) == 0 || !strings.HasPrefix(s.Command[0], "/") {
		return fmt.Errorf("command must start with an absolute sandbox path")
	}
	for _, e := range s.Etc {
		if err := cleanAbs(e.Source); err != nil {
			return err
		}
		if !strings.HasPrefix(e.Target, "/etc/") || strings.Count(e.Target, "/") != 2 {
			return fmt.Errorf("generated file target %q is not directly in /etc", e.Target)
		}
	}
	for _, p := range s.ExtraRO {
		if err := cleanAbs(p); err != nil {
			return err
		}
	}
	for in, host := range s.Sockets {
		if err := cleanAbs(host); err != nil {
			return err
		}
		if filepath.Dir(in) != sandboxRun || in == InsideBinary {
			return fmt.Errorf("socket target %q must be a file in %s", in, sandboxRun)
		}
	}
	for k, v := range s.Env {
		if !envKeyRe.MatchString(k) || strings.ContainsRune(v, 0) {
			return fmt.Errorf("invalid environment entry %q", k)
		}
	}
	return nil
}

// CommandLine returns what bwrap is started with and the options it reads
// from descriptor s.ArgsFD, each ended by a NUL. Everyone on the computer
// may read a command line, and bwrap's stays visible as pid 1 inside the
// sandbox too, so host paths do not go there (F-05).
func CommandLine(s Spec) (argv []string, options []byte, err error) {
	all, err := Args(s)
	if err != nil {
		return nil, nil, err
	}
	n := len(all) - len(s.Command) - 1 // "--" and the command stay
	for _, a := range all[:n] {
		if strings.ContainsRune(a, 0) {
			return nil, nil, fmt.Errorf("bwrap option %q contains a NUL", a)
		}
		options = append(append(options, a...), 0)
	}
	return append([]string{"--args", strconv.Itoa(s.ArgsFD)}, all[n:]...), options, nil
}

// Args returns the complete bwrap argument list for the sandbox described
// by s (DESIGN §5). The root is bwrap's private tmpfs, remounted read-only
// once every mount is in place; the only writable places are the
// size-limited tmpfs mounts and /workspace.
func Args(s Spec) ([]string, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	args := []string{
		// Isolation: every namespace, no capabilities, no nested user
		// namespaces, killed with the supervisor, no access to its tty.
		"--unshare-user", "--unshare-all", "--disable-userns",
		"--die-with-parent", "--new-session", "--cap-drop", "ALL",
		"--hostname", sandboxfs.Hostname,
		"--clearenv",
	}
	if s.InfoFD >= 0 {
		args = append(args, "--info-fd", strconv.Itoa(s.InfoFD))
	}
	args = append(args, "--ro-bind", filepath.Join(s.HostRoot, "usr"), "/usr")
	args = append(args, rebase(RuntimeLinks(s.HostRoot), s.HostRoot)...)
	for _, e := range s.Etc {
		args = append(args, "--ro-bind", e.Source, e.Target)
	}
	for _, p := range sandboxfs.HostEtc {
		if _, err := os.Lstat(filepath.Join(s.HostRoot, p)); err == nil {
			args = append(args, "--ro-bind", filepath.Join(s.HostRoot, p), p)
		}
	}
	// bwrap's /dev is an unbounded tmpfs; make it read-only. The device
	// nodes and /dev/pts are separate mounts and stay usable.
	args = append(args, "--proc", "/proc", "--dev", "/dev", "--remount-ro", "/dev")
	for _, p := range masked(s.HostRoot) {
		args = append(args, "--ro-bind", "/dev/null", p)
	}
	size := strconv.FormatInt(s.TmpfsBytes, 10)
	for _, t := range writableTmpfs {
		args = append(args, "--size", size, "--perms", "0700", "--tmpfs", t)
	}
	// After the tmpfs mounts, so a path under /tmp or the home directory
	// (a native repository's objects, D-073) is not hidden by one.
	for _, p := range s.ExtraRO {
		args = append(args, "--ro-bind", p, p)
	}
	// Gitbox's own binary and sockets lie on a mount of their own that is
	// read-only at the end, so the session cannot rename the directory or
	// put something else in place of them.
	args = append(args, "--size", strconv.Itoa(runSize), "--perms", "0755", "--tmpfs", sandboxRun)
	args = append(args, "--ro-bind", s.Self, InsideBinary)
	sockets := make([]string, 0, len(s.Sockets))
	for in := range s.Sockets {
		sockets = append(sockets, in)
	}
	sort.Strings(sockets)
	for _, in := range sockets {
		// Connecting needs no writable mount; changing the mode of the
		// host's socket file would.
		args = append(args, "--ro-bind", s.Sockets[in], in)
	}
	args = append(args, "--remount-ro", sandboxRun)
	if s.WorkspaceRO {
		args = append(args, "--ro-bind", s.Workspace, WorkspaceDir)
	} else {
		args = append(args, "--bind", s.Workspace, WorkspaceDir)
	}
	keys := make([]string, 0, len(s.Env))
	for k := range s.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--setenv", k, s.Env[k])
	}
	args = append(args, "--remount-ro", "/", "--chdir", WorkspaceDir, "--")
	return append(args, s.Command...), nil
}

// rebase rewrites the host source of RuntimeLinks' --ro-bind entries when
// the host root is not "/" (tests). Symlink entries carry no host path.
func rebase(args []string, root string) []string {
	if root == "/" {
		return args
	}
	out := append([]string(nil), args...)
	for i := 0; i+2 < len(out); i++ {
		if out[i] == "--ro-bind" {
			out[i+1] = filepath.Join(root, out[i+1])
			i += 2
		}
	}
	return out
}

// SandboxEnv builds the sandbox environment from scratch (DESIGN §5).
var SandboxEnv = backend.SandboxEnv
