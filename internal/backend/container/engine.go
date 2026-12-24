//go:build !windows

package container

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
	"github.com/nishant-dd-24/gitbox/internal/profile"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

// Info is what Gitbox needs to know about an engine, read from its
// `info` output.
type Info struct {
	Version  string
	Rootless bool
	Remote   bool
	Memory   bool // memory limits enforced
	Pids     bool
	CPU      bool
	Errors   []string
}

// ParseDockerInfo reads `docker info --format '{{json .}}'`.
func ParseDockerInfo(b []byte) (*Info, error) {
	var d struct {
		ServerVersion   string
		SecurityOptions []string
		MemoryLimit     bool
		SwapLimit       bool
		PidsLimit       bool
		CPUCfsQuota     bool `json:"CpuCfsQuota"`
		ServerErrors    []string
	}
	if err := json.Unmarshal(bytes.TrimSpace(b), &d); err != nil {
		return nil, fmt.Errorf("unreadable docker info: %w", err)
	}
	i := &Info{Version: d.ServerVersion, Memory: d.MemoryLimit && d.SwapLimit, Pids: d.PidsLimit, CPU: d.CPUCfsQuota, Errors: d.ServerErrors}
	for _, o := range d.SecurityOptions {
		for _, kv := range strings.Split(o, ",") {
			if kv == "name=rootless" {
				i.Rootless = true
			}
		}
	}
	return i, nil
}

// ParsePodmanInfo reads `podman info --format json`.
func ParsePodmanInfo(b []byte) (*Info, error) {
	var p struct {
		Host struct {
			CgroupVersion     string   `json:"cgroupVersion"`
			CgroupControllers []string `json:"cgroupControllers"`
			ServiceIsRemote   bool     `json:"serviceIsRemote"`
			Security          struct {
				Rootless bool `json:"rootless"`
			} `json:"security"`
		} `json:"host"`
		Version struct {
			Version string `json:"Version"`
		} `json:"version"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(b), &p); err != nil {
		return nil, fmt.Errorf("unreadable podman info: %w", err)
	}
	i := &Info{Version: p.Version.Version, Rootless: p.Host.Security.Rootless, Remote: p.Host.ServiceIsRemote}
	if p.Host.CgroupVersion == "v2" {
		for _, c := range p.Host.CgroupControllers {
			switch c {
			case "memory":
				i.Memory = true
			case "pids":
				i.Pids = true
			case "cpu":
				i.CPU = true
			}
		}
	}
	return i, nil
}

// Runner runs an engine command and returns its standard output.
type Runner func(ctx context.Context, bin string, args ...string) ([]byte, error)

// Exec is the default Runner.
func Exec(ctx context.Context, bin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if len(msg) > 400 {
			msg = msg[:400] + "..."
		}
		if msg == "" {
			msg = err.Error()
		}
		return out.Bytes(), errors.New(msg)
	}
	return out.Bytes(), nil
}

// Backend is a rootless Docker or Podman backend.
type Backend struct {
	Kind  string
	Image string
	Facts *hostcheck.Facts
	// Supervisor lists capabilities Gitbox itself provides; only the ones
	// that do not depend on Gitbox's own cgroup are used (limits come
	// from the engine).
	Supervisor func(*hostcheck.Facts) []backend.Finding
	Getenv     func(string) string
	Run        Runner
	// Executable is the gitbox binary bound into containers; empty means
	// this process's own executable. Tests run from a test binary and
	// set it.
	Executable string

	path   string
	self   string
	info   *Info
	cached *backend.Capabilities
}

// New returns a container backend of the given kind.
func New(kind, image string, f *hostcheck.Facts, supervisor func(*hostcheck.Facts) []backend.Finding) *Backend {
	return &Backend{Kind: kind, Image: image, Facts: f, Supervisor: supervisor, Getenv: os.Getenv, Run: Exec}
}

// Name implements backend.Backend.
func (b *Backend) Name() string { return b.Kind }

// Path is the engine executable.
func (b *Backend) Path() string { return b.path }

// Self is the gitbox executable bound into containers.
func (b *Backend) Self() string { return b.self }

// Info is the engine information read by Detect.
func (b *Backend) Info() *Info { return b.info }

// Detect implements backend.Backend: the engine must be local, answer,
// and be rootless (D-034 b); the image must be pinned and present (c).
func (b *Backend) Detect(ctx context.Context) error {
	p, err := exec.LookPath(b.Kind)
	if err != nil {
		return fmt.Errorf("%s is not installed", b.Kind)
	}
	if err := b.checkLocal(ctx, p); err != nil {
		return err
	}
	var out []byte
	var info *Info
	if b.Kind == Docker {
		out, err = b.Run(ctx, p, "info", "--format", "{{json .}}")
		if err == nil {
			info, err = ParseDockerInfo(out)
		}
	} else {
		out, err = b.Run(ctx, p, "info", "--format", "json")
		if err == nil {
			info, err = ParsePodmanInfo(out)
		}
	}
	if err != nil {
		return fmt.Errorf("%s does not answer: %v", b.Kind, err)
	}
	if len(info.Errors) > 0 {
		return fmt.Errorf("%s does not answer: %s", b.Kind, strings.Join(info.Errors, "; "))
	}
	if info.Remote {
		return fmt.Errorf("%s talks to a remote service; only a local rootless engine can be used", b.Kind)
	}
	if !info.Rootless {
		return fmt.Errorf("%s is not running rootless; a rootful engine is equivalent to root on this computer and is never used", b.Kind)
	}
	if err := ValidImage(b.Image); err != nil {
		return err
	}
	if _, err := b.Run(ctx, p, "image", "inspect", "--format", "{{.Id}}", b.Image); err != nil {
		return fmt.Errorf("image %s is not present; Gitbox never pulls by itself. Run: %s pull %s", b.Image, b.Kind, b.Image)
	}
	self, err := b.Executable, error(nil)
	if self == "" {
		self, err = os.Executable()
	}
	if err == nil {
		self, err = filepath.EvalSymlinks(self)
	}
	if err != nil {
		return fmt.Errorf("cannot locate the gitbox executable: %w", err)
	}
	b.path, b.self, b.info = p, self, info
	return nil
}

// checkLocal refuses engines configured to talk to another machine: the
// workspace bind would name paths there (D-034 b).
func (b *Backend) checkLocal(ctx context.Context, path string) error {
	local := func(what, v string) error {
		if v != "" && !strings.HasPrefix(v, "unix://") {
			return fmt.Errorf("%s is %q; only a local unix:// engine socket can be used", what, v)
		}
		return nil
	}
	if b.Kind == Podman {
		if b.Getenv("CONTAINER_HOST") != "" || b.Getenv("CONTAINER_CONNECTION") != "" {
			return errors.New("CONTAINER_HOST/CONTAINER_CONNECTION select a remote podman; only local rootless podman can be used")
		}
		return nil
	}
	if h := b.Getenv("DOCKER_HOST"); h != "" {
		return local("DOCKER_HOST", h)
	}
	out, err := b.Run(ctx, path, "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
	if err != nil {
		return fmt.Errorf("cannot read the docker context: %v", err)
	}
	return local("the docker context endpoint", strings.TrimSpace(string(out)))
}

const probeTmpfsBytes = 1 << 20

// probeSpec is the container used by the capability probe: the session's
// flags without workspace, sockets or limits.
func (b *Backend) probeSpec() (Spec, error) {
	var r [6]byte
	if _, err := rand.Read(r[:]); err != nil {
		return Spec{}, err
	}
	id := "probe-" + hex.EncodeToString(r[:])
	return Spec{
		Kind: b.Kind, Image: b.Image, Name: "gitbox-" + id, Label: id, Self: b.self,
		TmpfsBytes: probeTmpfsBytes, UID: os.Getuid(), GID: os.Getgid(),
		Command: []string{InsideBinary, "__probe", "--filter", "/tmp"},
	}, nil
}

// RootAs is the host uid that uid 0 inside may map to (-1: none).
func (b *Backend) RootAs() int {
	if b.Kind == Docker {
		return os.Getuid()
	}
	return -1
}

// Capabilities implements backend.Backend by running a probe container.
func (b *Backend) Capabilities(ctx context.Context) (backend.Capabilities, error) {
	if b.cached != nil {
		return *b.cached, nil
	}
	caps := backend.Capabilities{Set: profile.Set{}}
	if b.path == "" {
		if err := b.Detect(ctx); err != nil {
			return caps, err
		}
	}
	caps.AddAll([]backend.Finding{{Capability: profile.Unprivileged, OK: true,
		Detail: fmt.Sprintf("rootless %s %s at %s", b.Kind, b.info.Version, b.path)}})
	spec, err := b.probeSpec()
	if err != nil {
		return caps, err
	}
	args, err := Args(spec)
	if err != nil {
		return caps, err
	}
	out, err := b.Run(ctx, b.path, args...)
	if err != nil {
		return caps, fmt.Errorf("%s probe container failed: %v", b.Kind, err)
	}
	var rep verify.Report
	if err := json.Unmarshal(out, &rep); err != nil {
		return caps, fmt.Errorf("%s probe output: %w", b.Kind, err)
	}
	host, err := verify.HostNamespaces()
	if err != nil {
		return caps, err
	}
	// The engine's init is pid 1 and the probe pid 2.
	caps.AddAll(backend.ProbeFindings(&rep, host, map[string]uint64{"/tmp": probeTmpfsBytes}, 2, b.RootAs()))
	if b.Facts != nil {
		if b.Facts.RuntimeErr == nil {
			caps.AddAll([]backend.Finding{{Capability: profile.RuntimeDir, OK: true, Detail: b.Facts.RuntimeBase}})
		} else {
			caps.AddAll([]backend.Finding{{Capability: profile.RuntimeDir, Detail: b.Facts.RuntimeErr.Error()}})
		}
		if b.Supervisor != nil {
			for _, f := range b.Supervisor(b.Facts) {
				switch f.Capability {
				case profile.Egress, profile.FreshPTY, profile.FileLimit:
					caps.AddAll([]backend.Finding{f})
				}
			}
		}
	}
	limit := func(c profile.Capability, ok bool, what string) {
		d := fmt.Sprintf("enforced by %s (%s)", b.Kind, what)
		if !ok {
			d = fmt.Sprintf("%s reports no %s support (needs cgroup v2 with the controller delegated to you)", b.Kind, what)
		}
		caps.AddAll([]backend.Finding{{Capability: c, OK: ok, Detail: d}})
	}
	limit(profile.MemoryLimit, b.info.Memory, "memory and swap limits")
	limit(profile.PidsLimit, b.info.Pids, "process limit")
	limit(profile.CPULimit, b.info.CPU, "CPU quota")
	caps.AddAll([]backend.Finding{{Capability: profile.CgroupKill, OK: true,
		Detail: "own PID namespace: killing the container's init kills every process in it; Gitbox checks none remains"}})
	b.cached = &caps
	return caps, nil
}
