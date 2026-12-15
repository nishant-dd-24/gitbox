package bwrap

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/sandboxfs"
)

// Spec describes one sandbox for the argument builder. Every path is a
// host path except the map keys of Sockets and the Command, which are
// sandbox paths.
type Spec struct {
	Self       string              // the gitbox executable, bound at InsideBinary
	Workspace  string              // validated workspace dir, bound rw at /workspace
	Etc        []sandboxfs.EtcFile // generated files (bound ro)
	HostRoot   string              // "/" normally; tests point it at a fake tree
	ExtraRO    []string            // toolchain paths, bound ro at the same path
	Sockets    map[string]string   // sandbox path -> host socket path
	TmpfsBytes int64               // size of each writable tmpfs
	Env        map[string]string   // complete environment of the sandbox
	InfoFD     int                 // bwrap --info-fd, or -1
	Command    []string            // argv inside the sandbox
}

// Sandbox paths.
const (
	WorkspaceDir = "/workspace"
	sandboxRun   = "/run/gitbox"
)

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
	for _, p := range s.ExtraRO {
		args = append(args, "--ro-bind", p, p)
	}
	// bwrap's /dev is an unbounded tmpfs; make it read-only. The device
	// nodes and /dev/pts are separate mounts and stay usable.
	args = append(args, "--proc", "/proc", "--dev", "/dev", "--remount-ro", "/dev")
	size := strconv.FormatInt(s.TmpfsBytes, 10)
	for _, t := range writableTmpfs {
		args = append(args, "--size", size, "--perms", "0700", "--tmpfs", t)
	}
	args = append(args, "--ro-bind", s.Self, InsideBinary)
	sockets := make([]string, 0, len(s.Sockets))
	for in := range s.Sockets {
		sockets = append(sockets, in)
	}
	sort.Strings(sockets)
	for _, in := range sockets {
		args = append(args, "--bind", s.Sockets[in], in)
	}
	args = append(args, "--bind", s.Workspace, WorkspaceDir)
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

var termRe = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,64}$`)

// SandboxEnv builds the sandbox environment from scratch (DESIGN §5). Only
// TERM is taken from the caller, and only if it is a plain terminal name.
func SandboxEnv(sessionID, shell, term string, extra map[string]string) map[string]string {
	env := map[string]string{
		"PATH":                "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME":                sandboxfs.HomeDir,
		"USER":                sandboxfs.UserName,
		"LOGNAME":             sandboxfs.UserName,
		"SHELL":               shell,
		"LANG":                "C.UTF-8",
		"GIT_CONFIG_NOSYSTEM": "1",
		"PWD":                 WorkspaceDir, // bwrap --chdir sets it too
		"GITBOX_SESSION":      sessionID,
	}
	if termRe.MatchString(term) {
		env["TERM"] = term
	} else {
		env["TERM"] = "xterm-256color"
	}
	for k, v := range extra {
		env[k] = v
	}
	return env
}
