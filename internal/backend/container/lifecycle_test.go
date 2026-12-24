//go:build !windows

package container

import (
	"os"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/backend"
)

func TestIdentity(t *testing.T) {
	p := New(Podman, "img@sha256:x", nil, nil).Identity()
	if p.UID != os.Getuid() || p.GID != os.Getgid() || p.Shell != Shell || p.InsideBinary != InsideBinary || p.LimitsBy != backend.LimitsByBackend {
		t.Fatalf("podman: %+v", p)
	}
	// Rootless Docker: uid 0 of the engine's namespace is the user (D-034 g).
	if d := New(Docker, "img@sha256:x", nil, nil).Identity(); d.UID != 0 || d.GID != 0 {
		t.Fatalf("docker: %+v", d)
	}
}
