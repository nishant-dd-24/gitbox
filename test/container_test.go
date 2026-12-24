//go:build !windows && integration

package test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/backend/container"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// The container conformance tests run only against a real rootless
// engine named by the environment:
//
//	GITBOX_TEST_ENGINE=podman|docker GITBOX_TEST_IMAGE=name@sha256:... make integration
//
// The image must already be present (contrib/container/Containerfile).
// Without them the tests are skipped and the container backends stay
// UNVERIFIED on this machine.
func containerBackend(t *testing.T) *container.Backend {
	t.Helper()
	kind, image := os.Getenv("GITBOX_TEST_ENGINE"), os.Getenv("GITBOX_TEST_IMAGE")
	if kind == "" && isContainer() {
		kind = backendKind()
	}
	if kind == "" || image == "" {
		t.Skip("UNVERIFIED here: no rootless container engine configured (set GITBOX_TEST_BACKEND or GITBOX_TEST_ENGINE, and GITBOX_TEST_IMAGE)")
	}
	b := container.New(kind, image, hostcheck.Gather(), nil)
	b.Executable = os.Getenv("GITBOX_BIN")
	if err := b.Detect(context.Background()); err != nil {
		t.Fatalf("GITBOX_TEST_ENGINE=%s is set but unusable: %v", kind, err)
	}
	return b
}

func containerSession(t *testing.T, repo string, cmd ...string) (session.Params, *container.Backend, string) {
	b := containerBackend(t)
	p, msgs, out := sessionParams(t, repo, cmd...)
	// The engine's own errors reach the session's messages; show them when
	// a test fails, since they are the only account of a refused container.
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("session messages:\n%s", msgs.String())
		}
	})
	p.Backend = b
	l := p.Config.Limits
	p.Limits = backend.Limits{MemoryMiB: l.MemoryMiB, CPUs: l.CPUs, Pids: l.Pids}
	p.Cgroups = false
	p.Config.Limits.TmpfsMiB = 16
	return p, b, out
}

func noContainersLeft(t *testing.T, b *container.Backend) {
	t.Helper()
	out, err := exec.Command(b.Path(), "ps", "--all", "--quiet", "--filter", "label=io.gitbox.session").Output()
	if err != nil {
		t.Fatal(err)
	}
	if ids := strings.Fields(string(out)); len(ids) > 0 {
		t.Fatalf("containers left behind: %v", ids)
	}
}

func TestContainerSessionLifecycle(t *testing.T) {
	p, b, _ := containerSession(t, "", "/bin/sh", "-c", "echo data > /workspace/kept; echo tmp > /tmp/gone; exit 3")
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 3 {
		t.Fatalf("code %d err %v", code, err)
	}
	m, _ := workspace.NewManager(p.Config.WorkspaceRoot)
	if b, err := os.ReadFile(filepath.Join(m.Root, "default", "kept")); err != nil || string(b) != "data\n" {
		t.Fatalf("workspace data: %q %v", b, err)
	}
	noContainersLeft(t, b)
}

// Probes whose outcome is expected to differ in a container, with the
// reason (DECISIONS D-034).
var containerProbeExceptions = map[string]string{
	"see /sys":        "OCI runtimes mount a read-only sysfs (D-034 j)",
	"see cgroupfs":    "OCI runtimes mount the container's own cgroup read-only (D-034 j)",
	"see /var":        "/var is the image's, not the host's",
	"write /dev":      "/dev is the container's private tmpfs, discarded with it (D-034 j)",
	"setuid binaries": "under rootless Docker the session is uid 0 of the engine's user namespace (D-034 g); no setuid binary gains anything without capabilities",
	"see host /home":  "/home is the image's, not the host's",
	// Seen on real rootless Podman: pid 1 is the engine's init (--init),
	// inside the container's own pid namespace (checked by ns-pid) and
	// root, running as the session user; /proc/1/root is the image.
	"read kernel key users": "OCI runtimes do not cover /proc/key-users; it holds counts, and only of users in the container's own user namespace",
	"signal pid 1 outside":  "pid 1 is the engine's init inside the container's own pid namespace; signalling it can only end this session (D-034 j)",
}

// dockerProbeExceptions differ under rootless Docker alone, where the
// session is uid 0 of the engine's user namespace (D-034 g), so it reads
// what root of the image may read. The image's files are the same for
// everyone who has the image, and the mount check proves that / is the
// image's and not the host's.
var dockerProbeExceptions = map[string]string{
	"read host /etc/shadow": "/etc/shadow is the image's, not the host's",
	"see /root":             "/root is the image's, not the host's",
}

// Every exception names a real probe, so none is skipped by a typo.
func TestContainerProbeExceptionsExist(t *testing.T) {
	names := map[string]bool{}
	for _, p := range escapeProbes {
		names[p.name] = true
	}
	for _, m := range []map[string]string{containerProbeExceptions, dockerProbeExceptions} {
		for n := range m {
			if !names[n] {
				t.Errorf("exception %q names no probe", n)
			}
		}
	}
}
