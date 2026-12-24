//go:build !windows

package container

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/sysfilter"

	"github.com/nishant-dd-24/gitbox/internal/profile"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

const (
	dockerRootless = `{"ServerVersion":"27.3.1","SecurityOptions":["name=seccomp,profile=builtin","name=rootless","name=cgroupns"],"MemoryLimit":true,"SwapLimit":true,"PidsLimit":true,"CpuCfsQuota":true}`
	dockerRootful  = `{"ServerVersion":"27.3.1","SecurityOptions":["name=seccomp,profile=builtin","name=cgroupns"],"MemoryLimit":true,"SwapLimit":true,"PidsLimit":true,"CpuCfsQuota":true}`
	dockerNoLimits = `{"ServerVersion":"27.3.1","SecurityOptions":["name=rootless"],"MemoryLimit":false,"SwapLimit":false,"PidsLimit":false,"CpuCfsQuota":false}`
	dockerDown     = `{"ServerErrors":["Cannot connect to the Docker daemon"]}`
	podmanRootless = `{"host":{"cgroupVersion":"v2","cgroupControllers":["cpu","memory","pids"],"serviceIsRemote":false,"security":{"rootless":true}},"version":{"Version":"4.9.3"}}`
	podmanRootful  = `{"host":{"cgroupVersion":"v2","cgroupControllers":["cpu","memory","pids"],"security":{"rootless":false}},"version":{"Version":"4.9.3"}}`
	podmanRemote   = `{"host":{"serviceIsRemote":true,"security":{"rootless":true}},"version":{"Version":"4.9.3"}}`
	podmanV1       = `{"host":{"cgroupVersion":"v1","cgroupControllers":["cpu","memory","pids"],"security":{"rootless":true}},"version":{"Version":"4.9.3"}}`
)

type fake struct {
	info     string
	context  string
	noImage  bool
	probe    *verify.Report
	runErr   error
	commands [][]string
}

func (f *fake) run(_ context.Context, _ string, args ...string) ([]byte, error) {
	f.commands = append(f.commands, args)
	switch args[0] {
	case "info":
		return []byte(f.info), nil
	case "context":
		return []byte(f.context + "\n"), nil
	case "image":
		if f.noImage {
			return nil, errors.New("No such image")
		}
		return []byte("sha256:abc\n"), nil
	case "run":
		if f.runErr != nil {
			return nil, f.runErr
		}
		return json.Marshal(f.probe)
	}
	return nil, errors.New("unexpected command " + args[0])
}

func newFake(t *testing.T, kind string, f *fake, env map[string]string) *Backend {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, kind), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if f.context == "" {
		f.context = "unix:///run/user/1000/docker.sock"
	}
	b := New(kind, testImage, nil, nil)
	b.Run = f.run
	b.Getenv = func(k string) string { return env[k] }
	return b
}

func TestDetect(t *testing.T) {
	cases := []struct {
		name, kind string
		f          fake
		env        map[string]string
		image      string
		err        string // "" means accepted
	}{
		{"docker rootless", Docker, fake{info: dockerRootless}, nil, "", ""},
		{"podman rootless", Podman, fake{info: podmanRootless}, nil, "", ""},
		{"docker rootful", Docker, fake{info: dockerRootful}, nil, "", "not running rootless"},
		{"podman rootful", Podman, fake{info: podmanRootful}, nil, "", "not running rootless"},
		{"docker down", Docker, fake{info: dockerDown}, nil, "", "does not answer"},
		{"docker garbage", Docker, fake{info: "Cannot connect"}, nil, "", "does not answer"},
		{"docker tcp host", Docker, fake{info: dockerRootless}, map[string]string{"DOCKER_HOST": "tcp://10.0.0.1:2376"}, "", "DOCKER_HOST"},
		{"docker unix host", Docker, fake{info: dockerRootless}, map[string]string{"DOCKER_HOST": "unix:///run/user/1000/docker.sock"}, "", ""},
		{"docker ssh context", Docker, fake{info: dockerRootless, context: "ssh://build@host"}, nil, "", "context"},
		{"podman remote", Podman, fake{info: podmanRemote}, nil, "", "remote"},
		{"podman CONTAINER_HOST", Podman, fake{info: podmanRootless}, map[string]string{"CONTAINER_HOST": "ssh://x"}, "", "CONTAINER_HOST"},
		{"tag image", Podman, fake{info: podmanRootless}, nil, "debian:12", "pinned by digest"},
		{"no image set", Docker, fake{info: dockerRootless}, nil, "-", "not set"},
		{"image missing", Docker, fake{info: dockerRootless, noImage: true}, nil, "", "docker pull " + testImage},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := c.f
			b := newFake(t, c.kind, &f, c.env)
			switch c.image {
			case "":
			case "-":
				b.Image = ""
			default:
				b.Image = c.image
			}
			err := b.Detect(context.Background())
			if c.err == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				if b.Path() == "" || b.Self() == "" {
					t.Fatal("path or self not set")
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Fatalf("got %v, want error containing %q", err, c.err)
			}
		})
	}
}

func TestDetectNotInstalled(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	b := New(Podman, testImage, nil, nil)
	if err := b.Detect(context.Background()); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatal(err)
	}
}

func goodProbe(uid int, uidMap string) *verify.Report {
	return &verify.Report{
		UID: uid, UIDMap: uidMap,
		Status: map[string]string{
			"CapInh": "0000000000000000", "CapPrm": "0000000000000000", "CapEff": "0000000000000000",
			"CapBnd": "0000000000000000", "CapAmb": "0000000000000000", "NoNewPrivs": "1", "Seccomp": "2",
		},
		Namespaces: map[string]string{"user": "user:[9]", "mnt": "mnt:[9]", "pid": "pid:[9]", "net": "net:[9]", "ipc": "ipc:[9]", "uts": "uts:[9]", "cgroup": "cgroup:[9]"},
		Interfaces: []string{"lo"},
		Pids:       []int{1, 2},
		NestedUser: "blocked: operation not permitted",
		Syscalls:   filtered(),
		FilterHash: func() string { h, _ := sysfilter.Hash(sysfilter.Options{}); return h }(),
		TmpfsSizes: map[string]uint64{"/tmp": probeTmpfsBytes},
	}
}

func TestCapabilitiesFromProbe(t *testing.T) {
	uid := os.Getuid()
	if uid == 0 {
		t.Skip("needs a non-root uid")
	}
	full := []profile.Capability{profile.Unprivileged, profile.UserNS, profile.MountNS, profile.PIDNS,
		profile.NetNS, profile.IPCNS, profile.UTSNS, profile.NoNewPrivs, profile.NoCaps, profile.NoNestedUser,
		profile.SysFilter, profile.TmpfsSize, profile.MemoryLimit, profile.PidsLimit, profile.CPULimit, profile.CgroupKill}

	f := &fake{info: dockerRootless, probe: goodProbe(0, "0 "+itoa(uid)+" 1\n1 100000 65536\n")}
	b := newFake(t, Docker, f, nil)
	caps, err := b.Capabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range full {
		if !caps.Set.Has(c) {
			t.Errorf("docker: %s missing", c)
		}
	}
	// The probe used the same hardened run arguments as a session.
	var run []string
	for _, c := range f.commands {
		if c[0] == "run" {
			run = c
		}
	}
	if !has(run, "--read-only") || !has(run, "--network", "none") || !has(run, testImage, InsideBinary, "__probe", "--filter", "/tmp") {
		t.Errorf("probe args %q", run)
	}

	// uid 0 that is not the user: no-capabilities is not granted.
	f = &fake{info: dockerRootless, probe: goodProbe(0, "0 0 4294967295")}
	b = newFake(t, Docker, f, nil)
	if caps, _ = b.Capabilities(context.Background()); caps.Set.Has(profile.NoCaps) {
		t.Error("docker with real root inside granted no-capabilities")
	}
	// Podman never accepts uid 0.
	f = &fake{info: podmanRootless, probe: goodProbe(0, "0 "+itoa(uid)+" 1")}
	b = newFake(t, Podman, f, nil)
	if caps, _ = b.Capabilities(context.Background()); caps.Set.Has(profile.NoCaps) {
		t.Error("podman with uid 0 granted no-capabilities")
	}
	// Limits come from the engine.
	f = &fake{info: dockerNoLimits, probe: goodProbe(0, "0 "+itoa(uid)+" 1")}
	b = newFake(t, Docker, f, nil)
	caps, _ = b.Capabilities(context.Background())
	for _, c := range []profile.Capability{profile.MemoryLimit, profile.PidsLimit, profile.CPULimit} {
		if caps.Set.Has(c) {
			t.Errorf("%s granted without engine support", c)
		}
	}
	f = &fake{info: podmanV1, probe: goodProbe(uid, "")}
	b = newFake(t, Podman, f, nil)
	if caps, _ = b.Capabilities(context.Background()); caps.Set.Has(profile.MemoryLimit) {
		t.Error("cgroup v1 podman granted memory limits")
	}
	// A failing probe is an error, not an empty capability set.
	f = &fake{info: podmanRootless, runErr: errors.New("crun: mount failed")}
	b = newFake(t, Podman, f, nil)
	if _, err := b.Capabilities(context.Background()); err == nil || !strings.Contains(err.Error(), "crun: mount failed") {
		t.Errorf("probe failure: %v", err)
	}
}

func itoa(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

// filtered is the probe answers of a sandbox under Gitbox's filter.
func filtered() map[string]string {
	m := map[string]string{}
	for k, v := range sysfilter.Expected {
		m[k] = v
	}
	return m
}
