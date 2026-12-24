//go:build !windows

// Package apparmor writes the AppArmor profile that lets one bwrap
// binary create user namespaces on hosts that restrict them, such as
// Ubuntu 23.10 and later with kernel.apparmor_restrict_unprivileged_userns
// set to 1 (D-041). Gitbox never loads it: an administrator does, and the
// restriction stays on for every other program.
package apparmor

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// Name is the profile's name and its file under /etc/apparmor.d.
const Name = "gitbox-bwrap"

// File is where an administrator installs the profile.
const File = "/etc/apparmor.d/" + Name

// safePath limits the profile's attachment to characters that need no
// quoting or escaping in AppArmor's syntax.
var safePath = regexp.MustCompile(`^/[A-Za-z0-9._+/-]+$`)

// ResolveBwrap finds bwrap as the bwrap backend does: the first one in
// PATH, with symlinks resolved, because AppArmor attaches a profile to
// the path that is executed.
func ResolveBwrap() (string, error) {
	p, err := exec.LookPath("bwrap")
	if err != nil {
		return "", errors.New("bwrap not found in PATH (install the bubblewrap package)")
	}
	return filepath.EvalSymlinks(p)
}

// stat is replaced in tests.
var stat = os.Stat

// CheckPath refuses a bwrap that someone other than root could replace:
// a profile allowing user namespaces for that path would then allow them
// for any program put there, which is the restriction turned off.
func CheckPath(path string) error {
	if !safePath.MatchString(path) || filepath.Clean(path) != path {
		return fmt.Errorf("%q is not a plain absolute path; no profile is written for it", path)
	}
	for p := path; ; p = filepath.Dir(p) {
		fi, err := stat(p)
		if err != nil {
			return err
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("%s: cannot read its owner", p)
		}
		if st.Uid != 0 {
			return fmt.Errorf("%s is not owned by root, so the profile would let its owner run anything with user namespaces; install bubblewrap from the distribution", p)
		}
		if fi.Mode().Perm()&0o022 != 0 && fi.Mode()&os.ModeSticky == 0 {
			return fmt.Errorf("%s can be changed by users other than root, so the profile would let them run anything with user namespaces; install bubblewrap from the distribution", p)
		}
		if fi.Mode()&os.ModeSticky != 0 {
			return fmt.Errorf("%s is a shared directory (sticky); bwrap must live in a root-owned system directory", p)
		}
		if p == "/" {
			return nil
		}
	}
}

// Profile returns the profile text for the bwrap at path. It grants only
// what bwrap needs beyond an unconfined program: creating user
// namespaces. Gitbox's own seccomp filter stops programs inside the
// sandbox from creating further ones (D-038).
func Profile(path string) (string, error) {
	if err := CheckPath(path); err != nil {
		return "", err
	}
	return `# AppArmor profile written by gitbox --apparmor-profile (DECISIONS D-041).
# It lets this bwrap, and only this path, create unprivileged user
# namespaces while kernel.apparmor_restrict_unprivileged_userns stays on.
abi <abi/4.0>,
include <tunables/global>

profile ` + Name + ` ` + path + ` flags=(unconfined) {
  userns,

  include if exists <local/` + Name + `>
}
`, nil
}

// Fix is the advice --check gives when the restriction stops bwrap: the
// commands an administrator runs, never the machine-wide switch.
func Fix(path string) string {
	if err := CheckPath(path); err != nil {
		return "AppArmor blocks user namespaces for bwrap, and Gitbox will not write a profile for it: " + err.Error()
	}
	return strings.Join([]string{
		"AppArmor blocks user namespaces for " + path + ". An administrator can allow them for bwrap only:",
		"  gitbox --apparmor-profile | sudo tee " + File,
		"  sudo apparmor_parser -r " + File,
		"Read the profile first; it is a few lines. Do not set kernel.apparmor_restrict_unprivileged_userns to 0: that allows it for every program.",
	}, "\n")
}
