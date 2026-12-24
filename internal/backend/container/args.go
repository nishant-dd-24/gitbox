//go:build !windows

// Package container implements the rootless Docker and Podman backends
// (SRS §5.3, §5.4, DECISIONS D-034).
package container

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/sandboxfs"
)

// Engine kinds.
const (
	Docker = "docker"
	Podman = "podman"
)

// Paths inside the container; they match the bwrap backend so the code
// that runs inside does not depend on the backend.
const (
	InsideBinary = "/run/gitbox/gitbox"
	runDir       = "/run/gitbox"
	WorkspaceDir = "/workspace"
	ControlDir   = "/run/gitbox/ctl"
	EnvFile      = "/run/gitbox/env"
	// Init processes the engines bind in for --init.
	DockerInit = "/sbin/docker-init"
	PodmanInit = "/run/podman-init"
)

// dockerInits are the places where the mount at DockerInit is seen: in
// most of today's images /sbin is a link, to usr/sbin (Debian, Ubuntu)
// or usr/bin (Arch, Fedora from 42), and the kernel reports the path
// behind it.
var dockerInits = []string{DockerInit, "/usr/sbin/docker-init", "/usr/bin/docker-init"}

// WritableTmpfs are the only writable locations besides /workspace.
var WritableTmpfs = []string{"/tmp", "/run", sandboxfs.HomeDir}

// Spec describes one container. Paths are host paths except the keys of
// Sockets and Control and the Command, which are container paths.
type Spec struct {
	Kind        string
	Image       string // name@sha256:<64 hex>
	Name        string // container name, unique per session
	Label       string // session id, set as io.gitbox.session
	Self        string // gitbox executable, bound ro at InsideBinary
	Workspace   string // bound rw at WorkspaceDir ("" for the probe)
	WorkspaceRO bool   // bind it read-only instead
	Etc         []sandboxfs.EtcFile
	ExtraRO     []string          // toolchain paths, bound ro at the same path
	Sockets     map[string]string // container path -> host socket
	EnvFile     string            // host file bound ro at EnvFile ("" for none)
	Control     string            // host directory bound ro at ControlDir ("" for none)
	TmpfsBytes  int64
	UID, GID    int // the invoking user
	MemoryMiB   int // 0: no limit (only when the profile allows it)
	CPUs        float64
	Pids        int
	Command     []string
}

var (
	imageRe = regexp.MustCompile(`^[a-z0-9]+(?:[._/:-][a-z0-9]+)*@sha256:[0-9a-f]{64}$`)
	nameRe  = regexp.MustCompile(`^gitbox-[A-Za-z0-9_-]{1,64}$`)
)

// ValidImage reports whether ref is pinned by digest (SRS §5.3, D-034).
func ValidImage(ref string) error {
	if ref == "" {
		return errors.New("container.image is not set; it must name an image pinned by digest (name@sha256:...)")
	}
	if !imageRe.MatchString(ref) {
		return fmt.Errorf("container.image %q is not pinned by digest (name@sha256:<64 hex digits>)", ref)
	}
	return nil
}

func cleanAbs(what, p string) error {
	if p == "" || !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return fmt.Errorf("%s %q must be a clean absolute path", what, p)
	}
	// The engines split --volume and --tmpfs values on ':' and ','.
	if strings.ContainsAny(p, ":,\n") {
		return fmt.Errorf("%s %q contains ':', ',' or a newline", what, p)
	}
	return nil
}

func (s *Spec) validate() error {
	if s.Kind != Docker && s.Kind != Podman {
		return fmt.Errorf("unknown engine %q", s.Kind)
	}
	if err := ValidImage(s.Image); err != nil {
		return err
	}
	if !nameRe.MatchString(s.Name) {
		return fmt.Errorf("container name %q", s.Name)
	}
	if err := cleanAbs("gitbox binary", s.Self); err != nil {
		return err
	}
	if s.Workspace != "" {
		if err := cleanAbs("workspace", s.Workspace); err != nil {
			return err
		}
	}
	for _, e := range s.Etc {
		if err := cleanAbs("etc source", e.Source); err != nil {
			return err
		}
		if err := cleanAbs("etc target", e.Target); err != nil {
			return err
		}
	}
	for _, p := range s.ExtraRO {
		if err := cleanAbs("toolchain path", p); err != nil {
			return err
		}
		for _, bad := range []string{"/", "/proc", "/sys", "/dev", "/run", "/tmp", "/etc", WorkspaceDir} {
			if p == bad || strings.HasPrefix(bad, p+"/") {
				return fmt.Errorf("toolchain path %q would cover %s", p, bad)
			}
		}
	}
	for in, host := range s.Sockets {
		if err := cleanAbs("socket", in); err != nil {
			return err
		}
		if err := cleanAbs("socket", host); err != nil {
			return err
		}
	}
	if s.EnvFile != "" {
		if err := cleanAbs("environment file", s.EnvFile); err != nil {
			return err
		}
	}
	if s.Control != "" {
		if err := cleanAbs("control directory", s.Control); err != nil {
			return err
		}
	}
	if s.TmpfsBytes <= 0 {
		return errors.New("tmpfs size must be positive")
	}
	if s.UID <= 0 || s.GID < 0 {
		return fmt.Errorf("invalid uid/gid %d/%d", s.UID, s.GID)
	}
	if s.MemoryMiB < 0 || s.CPUs < 0 || s.Pids < 0 {
		return errors.New("negative limit")
	}
	if len(s.Command) == 0 {
		return errors.New("no command")
	}
	return nil
}

// Args returns the arguments after the engine binary: `run ...`.
func Args(s Spec) ([]string, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	args := []string{
		"run", "--rm",
		"--name", s.Name, "--label", "io.gitbox.session=" + s.Label,
		"--pull=never",
		// Isolation (D-034 f).
		"--read-only", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--network", "none", "--ipc", "none",
		"--hostname", sandboxfs.Hostname,
		"--init",
		"--log-driver", "none",
		// Without a terminal the command reads the host's stdin (a pipe:
		// Gitbox never passes the host terminal, and never asks for -t).
		"--interactive",
	}
	// User mapping (D-034 g). Podman maps the invoking user onto itself;
	// rootless Docker's uid 0 is the invoking user.
	// Podman refuses uid=/gid= tmpfs options, and its tmpfs mounts are
	// owned by the container's root, so the session user (keep-id) gets a
	// sticky, world-writable tmpfs; it is the only user in the container.
	// Under rootless Docker the session is uid 0, which owns the tmpfs.
	tmpfsMode := "0700"
	if s.Kind == Podman {
		// --read-only-tmpfs=false: with --read-only Podman otherwise adds
		// its own tmpfs at /tmp, /var/tmp, /run and /dev/shm; Gitbox
		// mounts exactly the ones it needs.
		args = append(args, "--read-only-tmpfs=false", "--userns", "keep-id",
			"--user", strconv.Itoa(s.UID)+":"+strconv.Itoa(s.GID))
		tmpfsMode = "1777"
	} else {
		args = append(args, "--user", "0:0")
	}
	if s.Pids > 0 {
		args = append(args, "--pids-limit", strconv.Itoa(s.Pids))
	}
	if s.MemoryMiB > 0 {
		m := strconv.Itoa(s.MemoryMiB) + "m"
		args = append(args, "--memory", m, "--memory-swap", m)
	}
	if s.CPUs > 0 {
		args = append(args, "--cpus", strconv.FormatFloat(s.CPUs, 'f', -1, 64))
	}
	size := strconv.FormatInt(s.TmpfsBytes, 10)
	for _, t := range WritableTmpfs {
		args = append(args, "--tmpfs", t+":rw,nosuid,nodev,size="+size+",mode="+tmpfsMode)
	}
	ro := func(host, in string) { args = append(args, "--volume", host+":"+in+":ro") }
	// Gitbox's own files lie on a mount of their own, read-only, so the
	// session cannot rename the directory or replace them. The sockets
	// are bound read-only too: connecting needs no writable mount, and a
	// writable one would let the session change the host's files' modes
	// and fill the host's runtime directory.
	args = append(args, "--tmpfs", runDir+":ro,nosuid,nodev,size=1048576,mode=0755")
	ro(s.Self, InsideBinary)
	for _, e := range s.Etc {
		ro(e.Source, e.Target)
	}
	for _, p := range s.ExtraRO {
		ro(p, p)
	}
	if s.EnvFile != "" {
		ro(s.EnvFile, EnvFile)
	}
	if s.Control != "" {
		ro(s.Control, ControlDir)
	}
	ins := make([]string, 0, len(s.Sockets))
	for in := range s.Sockets {
		ins = append(ins, in)
	}
	sort.Strings(ins)
	for _, in := range ins {
		ro(s.Sockets[in], in)
	}
	if s.Workspace != "" {
		vol := s.Workspace + ":" + WorkspaceDir
		if s.WorkspaceRO {
			vol += ":ro"
		}
		args = append(args, "--volume", vol, "--workdir", WorkspaceDir)
	} else {
		args = append(args, "--workdir", "/tmp")
	}
	// The image is validated (it cannot start with '-'); everything after
	// it is the command, which the engines do not parse as options.
	args = append(args, s.Image)
	return append(args, s.Command...), nil
}
