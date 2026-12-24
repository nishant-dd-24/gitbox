package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// CheckAncestors makes sure that no other account can move path aside
// and put a folder of its own in its place: nobody but the user, the
// system and administrators may move, remove or take over a folder above
// it, or what is in one. Making new entries is allowed, as Windows lets
// everybody do at the top of a drive. A path that does not exist yet is
// checked from the nearest folder that does. Folders above the target of
// a symbolic link on the way are checked as well; a junction is refused.
func CheckAncestors(path string) error {
	dir := filepath.Dir(path)
	for {
		_, err := os.Lstat(dir)
		if err == nil {
			break
		}
		if up := filepath.Dir(dir); os.IsNotExist(err) && up != dir {
			dir = up
			continue
		}
		return err
	}
	if err := checkChain(dir); err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	if strings.EqualFold(real, dir) {
		return nil
	}
	return checkChain(real)
}

// checkChain checks dir and everything above it, as written.
func checkChain(dir string) error {
	for {
		who, err := fsafe.Movable(dir)
		if err != nil {
			return err
		}
		if len(who) > 0 {
			return fmt.Errorf("%s can be changed by %s, who could replace what is in it; choose a workspace_root below your own user folder", dir, strings.Join(who, ", "))
		}
		up := filepath.Dir(dir)
		if up == dir {
			return nil
		}
		dir = up
	}
}
