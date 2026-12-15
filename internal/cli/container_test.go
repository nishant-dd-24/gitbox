package cli

import (
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/backend/container"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/profile"
)

// Only limits the engine enforces are requested from it.
func TestContainerParamsLimits(t *testing.T) {
	b := container.New(container.Podman, "img@sha256:x", nil, nil)
	lim := config.Limits{MemoryMiB: 2048, Pids: 512, CPUs: 2}
	c := containerParams(b, lim, profile.Set{profile.MemoryLimit: true, profile.PidsLimit: true, profile.CPULimit: true})
	if c.Limits.MemoryMiB != 2048 || c.Limits.Pids != 512 || c.Limits.CPUs != 2 || c.Kind != container.Podman || c.RootAs != -1 {
		t.Fatalf("%+v", c)
	}
	c = containerParams(b, lim, profile.Set{profile.PidsLimit: true})
	if c.Limits.MemoryMiB != 0 || c.Limits.CPUs != 0 || c.Limits.Pids != 512 {
		t.Fatalf("unenforceable limits requested: %+v", c.Limits)
	}
}
