// Package gitprep runs inside the sandbox, after verification, before the
// user's command (`__gitprep`): it clones the session's repository into an
// empty workspace through the broker, or points an existing clone's
// origin at the broker, then executes the command (DESIGN §10, D-022).
// Repository content is untrusted, so this never runs on the host.
package gitprep

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

var urlRE = regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]{1,5}/[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}\.git$`)

// Args returns the argument vector that runs cmd after preparation.
func Args(helper, remote string, cmd []string) []string {
	return append([]string{helper, "__gitprep", remote, "--"}, cmd...)
}

// Plan is what Prepare will do in a workspace.
type Plan int

const (
	Clone     Plan = iota // empty workspace: clone into it
	SetOrigin             // existing repository: point origin at the broker
	Leave                 // files but no repository: touch nothing
)

// Decide inspects dir.
func Decide(dir string) (Plan, error) {
	if fi, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		if fi.IsDir() {
			return SetOrigin, nil
		}
		return Leave, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Leave, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return Leave, err
	}
	if len(entries) == 0 {
		return Clone, nil
	}
	return Leave, nil
}

// Prepare carries out the plan for dir with git found on PATH.
func Prepare(dir, remote string, stderr io.Writer) error {
	if !urlRE.MatchString(remote) {
		return fmt.Errorf("unexpected remote %q", remote)
	}
	plan, err := Decide(dir)
	if err != nil {
		return err
	}
	git, err := exec.LookPath("git")
	if err != nil {
		return errors.New("git is not installed in the sandbox")
	}
	runTo := func(out io.Writer, args ...string) error {
		c := exec.Command(git, args...)
		c.Dir, c.Stdin, c.Stdout, c.Stderr = dir, nil, out, out
		return c.Run()
	}
	run := func(args ...string) error { return runTo(stderr, args...) }
	var ver strings.Builder
	if err := runTo(&ver, "--version"); err != nil {
		return fmt.Errorf("git --version: %w", err)
	}
	if w := VersionWarning(ver.String()); w != "" {
		fmt.Fprintln(stderr, "gitbox: "+w)
	}
	u, _ := url.Parse(remote)
	switch plan {
	case Clone:
		fmt.Fprintf(stderr, "gitbox: cloning %s into /workspace through the session's broker\n", u.Path[1:len(u.Path)-4])
		// Submodules are never fetched on clone: they name other
		// repositories, and the git flaws of D-043 are reached through
		// them. Fetching them is the user's explicit act.
		if err := run("clone", "--no-recurse-submodules", "--origin", "origin", "--", remote, "."); err != nil {
			return fmt.Errorf("clone failed: %w", err)
		}
	case SetOrigin:
		if runTo(io.Discard, "remote", "get-url", "origin") == nil {
			err = run("remote", "set-url", "origin", remote)
		} else {
			err = run("remote", "add", "origin", remote)
		}
		if err != nil {
			if why := writeProblem(filepath.Join(dir, ".git")); why != nil {
				return fmt.Errorf("pointing origin at the broker: Gitbox cannot write in the workspace's .git directory: %w", why)
			}
			return fmt.Errorf("pointing origin at the broker: %w", err)
		}
	case Leave:
		fmt.Fprintln(stderr, "gitbox: /workspace has files but no Git repository; not cloning into it")
	}
	return nil
}

// writeProblem says why a file cannot be written in dir, or nil when one
// can: git's own message does not always name a full disk.
func writeProblem(dir string) error {
	f, err := os.CreateTemp(dir, "gitbox-check-*")
	if err == nil {
		// More than a file system keeps inside an inode.
		_, err = f.Write(make([]byte, 8192))
		if serr := f.Sync(); err == nil {
			err = serr
		}
		f.Close()
		os.Remove(f.Name())
	}
	if err == nil {
		return nil
	}
	return spaceProblem(err)
}

// spaceProblem is err in words that say what to do about it.
func spaceProblem(err error) error {
	switch {
	case fsafe.DiskFull(err):
		return errors.New("the disk is full; free some space and start again")
	case fsafe.OverQuota(err):
		return errors.New("your disk quota is used up; free some space and start again")
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		err = pe.Err // without the name of the test file
	}
	return err
}

// Main is `__gitprep REMOTE -- COMMAND...`. A failed preparation ends the
// session with Gitbox's own status, 125, before the command runs (D-050).
// exitGitbox is cli.ExitGitbox; this package cannot import cli.
const exitGitbox = 125

func Main(args []string) int {
	if len(args) < 3 || args[1] != "--" {
		fmt.Fprintln(os.Stderr, "gitbox: __gitprep: bad arguments")
		return exitGitbox
	}
	if err := Prepare(".", args[0], os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "gitbox: %v\n", err)
		return exitGitbox
	}
	cmd := args[2:]
	path, err := exec.LookPath(cmd[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "gitbox: %v\n", err)
		return 127
	}
	err = syscall.Exec(path, cmd, os.Environ())
	fmt.Fprintf(os.Stderr, "gitbox: exec %s: %v\n", cmd[0], err)
	return 126
}

// Floor is the oldest upstream git release with fixes for the
// known-exploited CVE-2025-48384 and for CVE-2024-32002 (D-043). This is
// where it is raised when new advisories appear.
var Floor = [3]int{2, 50, 1}

var gitVersionRE = regexp.MustCompile(`^git version ([0-9]+)\.([0-9]+)(?:\.([0-9]+))?`)

// ParseVersion reads `git --version` output.
func ParseVersion(s string) ([3]int, error) {
	m := gitVersionRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return [3]int{}, fmt.Errorf("unrecognised git version %q", strings.TrimSpace(s))
	}
	var v [3]int
	for i := 0; i < 3; i++ {
		if m[i+1] != "" {
			v[i], _ = strconv.Atoi(m[i+1])
		}
	}
	return v, nil
}

// VersionWarning returns what to tell the user about the sandbox's git,
// or "" when its upstream version is at the floor or newer. A version
// below the floor is not proof of a flaw: distributions fix these in
// older releases (Ubuntu 24.04's git 2.43.0 carries both fixes), so this
// is a warning, and whether it should refuse is Nishant's call (D-043).
func VersionWarning(out string) string {
	v, err := ParseVersion(out)
	if err != nil {
		return "cannot tell which git runs in the sandbox (" + err.Error() + ")"
	}
	for i := 0; i < 3; i++ {
		if v[i] != Floor[i] {
			if v[i] > Floor[i] {
				return ""
			}
			return fmt.Sprintf("git %d.%d.%d in the sandbox is older than %d.%d.%d, the first release that fixes CVE-2025-48384 and CVE-2024-32002; your distribution may have fixed them without changing the number. Gitbox does not fetch submodules when it clones; take care with git submodule commands on untrusted repositories.",
				v[0], v[1], v[2], Floor[0], Floor[1], Floor[2])
		}
	}
	return ""
}
