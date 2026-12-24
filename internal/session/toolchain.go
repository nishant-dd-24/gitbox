//go:build !windows

package session

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
)

// checkToolchain refuses a toolchain path that is missing or leads
// somewhere else through a symbolic link. The sandbox's check would stop
// such a session too, but only by naming a mount that does not match.
func checkToolchain(paths []string) error {
	for _, p := range paths {
		real, err := filepath.EvalSymlinks(p)
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("toolchain.extra_ro_paths: %q does not exist, or is a link to something that does not; correct or remove it in the configuration", p)
		}
		if err != nil {
			return fmt.Errorf("toolchain.extra_ro_paths: %w", err)
		}
		if real != p {
			return fmt.Errorf("toolchain.extra_ro_paths: %q leads through a symbolic link to %q; if the sandbox should see that folder, name it itself in the configuration", p, real)
		}
	}
	return nil
}
