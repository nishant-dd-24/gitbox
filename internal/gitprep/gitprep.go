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
	"syscall"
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
	u, _ := url.Parse(remote)
	switch plan {
	case Clone:
		fmt.Fprintf(stderr, "gitbox: cloning %s into /workspace through the session's broker\n", u.Path[1:len(u.Path)-4])
		if err := run("clone", "--origin", "origin", "--", remote, "."); err != nil {
			return fmt.Errorf("clone failed: %w", err)
		}
	case SetOrigin:
		if runTo(io.Discard, "remote", "get-url", "origin") == nil {
			err = run("remote", "set-url", "origin", remote)
		} else {
			err = run("remote", "add", "origin", remote)
		}
		if err != nil {
			return fmt.Errorf("pointing origin at the broker: %w", err)
		}
	case Leave:
		fmt.Fprintln(stderr, "gitbox: /workspace has files but no Git repository; not cloning into it")
	}
	return nil
}

// Main is `__gitprep REMOTE -- COMMAND...`. A failed preparation ends the
// session with status 1 before the command runs.
func Main(args []string) int {
	if len(args) < 3 || args[1] != "--" {
		fmt.Fprintln(os.Stderr, "gitbox: __gitprep: bad arguments")
		return 2
	}
	if err := Prepare(".", args[0], os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "gitbox: %v\n", err)
		return 1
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
