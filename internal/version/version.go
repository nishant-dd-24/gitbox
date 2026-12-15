// Package version holds build metadata stamped by the linker.
package version

import (
	"fmt"
	"runtime"
)

// Set with -ldflags "-X github.com/nishant-dd-24/gitbox/internal/version.Version=...".
var (
	Version = "0.1.0-dev"
	Commit  = "unknown"
)

// String returns a single-line human-readable version.
func String() string {
	return fmt.Sprintf("gitbox %s (commit %s, %s, %s/%s)", Version, Commit, runtime.Version(), runtime.GOOS, runtime.GOARCH)
}
