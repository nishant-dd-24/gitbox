//go:build !windows

package workspace

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// CheckAncestors makes sure that no other user can move path aside and
// put a directory of their own in its place: every directory above it
// must belong to the caller or to root, and nobody else may write in it
// unless it is sticky (as /tmp is), where only owners rename entries. A
// path that does not exist yet is checked from the nearest directory
// that does. A link on the way must belong to the caller or to root, and
// the directories above its target are checked as well.
func CheckAncestors(path string) error {
	dir := filepath.Dir(path)
	given := dir
	for {
		real, err := filepath.EvalSymlinks(dir)
		if err == nil {
			given, dir = dir, real
			break
		}
		if !os.IsNotExist(err) || dir == "/" {
			return err
		}
		dir = filepath.Dir(dir)
	}
	// Whoever owns "/" (root, or what root is seen as in a user
	// namespace) can do anything already.
	rootUID := uint32(0)
	if fi, err := os.Stat("/"); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			rootUID = st.Uid
		}
	}
	if err := checkChain(dir, rootUID); err != nil || dir == given {
		return err
	}
	return checkChain(given, rootUID)
}

// checkChain checks dir and everything above it, as written.
func checkChain(dir string, rootUID uint32) error {
	for ; ; dir = filepath.Dir(dir) {
		fi, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("%s: its owner cannot be read", dir)
		}
		if int(st.Uid) != os.Getuid() && st.Uid != 0 && st.Uid != rootUID {
			return fmt.Errorf("%s belongs to another user, who could replace what is in it; choose a workspace_root below a directory of yours", dir)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			continue // its own mode means nothing
		}
		perm := fi.Mode().Perm()
		open := perm&0o002 != 0 || (perm&0o020 != 0 && !ownGroup(int(st.Gid)))
		if open && fi.Mode()&os.ModeSticky == 0 {
			return fmt.Errorf("%s can be written by other users (mode %o), who could replace what is in it; if that is not wanted, run: chmod go-w %s", dir, perm, shellPath(dir))
		}
		if dir == "/" {
			return nil
		}
	}
}

// shellPath quotes p for a shell when it needs it.
func shellPath(p string) string {
	if strings.IndexFunc(p, func(r rune) bool {
		return !strings.ContainsRune("/._-+", r) && (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z')
	}) < 0 {
		return p
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}

// groupFile lists the groups and their members; tests replace it.
var groupFile = "/etc/group"

// ownGroup is whether gid is the caller's private group: their primary
// group, named after them, with no other member. Debian, Ubuntu and
// Fedora give every user one and make new directories writable by it, so
// such a directory is open to nobody else.
func ownGroup(gid int) bool {
	u, err := user.Current()
	if err != nil || u.Gid != strconv.Itoa(gid) {
		return false
	}
	b, err := os.ReadFile(groupFile)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(line, ":") // name:password:gid:members
		if len(f) != 4 || f[2] != u.Gid {
			continue
		}
		return f[0] == u.Username && (f[3] == "" || f[3] == u.Username)
	}
	return false
}
