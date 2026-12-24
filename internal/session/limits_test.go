//go:build !windows

package session

import (
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/profile"
)

// Only limits the backend enforces are requested from it.
func TestBackendLimits(t *testing.T) {
	lim := config.Limits{MemoryMiB: 2048, Pids: 512, CPUs: 2}
	l := BackendLimits(lim, profile.Set{profile.MemoryLimit: true, profile.PidsLimit: true, profile.CPULimit: true})
	if l.MemoryMiB != 2048 || l.Pids != 512 || l.CPUs != 2 {
		t.Fatalf("%+v", l)
	}
	l = BackendLimits(lim, profile.Set{profile.PidsLimit: true})
	if l.MemoryMiB != 0 || l.CPUs != 0 || l.Pids != 512 {
		t.Fatalf("unenforceable limits requested: %+v", l)
	}
}
