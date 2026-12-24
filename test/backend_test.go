//go:build !windows && integration

package test

import (
	"maps"
	"os"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/backend/container"
)

// The conformance suite runs every session test against the backend
// named by GITBOX_TEST_BACKEND: bwrap (the default), podman or docker
// (D-037). A container backend also needs GITBOX_TEST_IMAGE.
func backendKind() string {
	if k := os.Getenv("GITBOX_TEST_BACKEND"); k != "" {
		return k
	}
	return "bwrap"
}

func isContainer() bool {
	k := backendKind()
	return k == container.Podman || k == container.Docker
}

// onlyBwrap skips a test that does not apply to the backend under test.
func onlyBwrap(t *testing.T, why string) {
	t.Helper()
	if k := backendKind(); k != "bwrap" {
		t.Skipf("not run for %s: %s", k, why)
	}
}

// testBackend returns the backend under test, detected and ready.
func testBackend(t *testing.T, e env) backend.SessionBackend {
	t.Helper()
	switch {
	case backendKind() == "bwrap":
		return bwrap.Detected(setupBwrap(t), e.self)
	case isContainer():
		return containerBackend(t)
	}
	t.Fatalf("GITBOX_TEST_BACKEND=%s: not a backend", backendKind())
	return nil
}

// probeExceptions are the escape probes whose outcome is expected to
// differ for the backend under test, with the reason.
func probeExceptions() map[string]string {
	switch backendKind() {
	case container.Podman:
		return containerProbeExceptions
	case container.Docker:
		all := maps.Clone(containerProbeExceptions)
		maps.Copy(all, dockerProbeExceptions)
		return all
	}
	return nil
}
