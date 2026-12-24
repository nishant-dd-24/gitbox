package recovery

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/nishant-dd-24/gitbox/internal/fdguard"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// The file list of a snapshot is made inside a sandbox that sees the
// workspace read-only (D-022, D-046): running git on a repository the
// sandbox could have written is running code the sandbox controls, so it
// never happens on the host. `gitbox __snaplist` writes the list to its
// standard output in this format, every field ended by a NUL byte:
//
//	gitbox-snaplist-1  mode ("git" or "walk")  commit  branch  path...
//
// The host reads it with ParseList and trusts none of it: Capture checks
// every path again, and only the commit and branch are kept as data.

const listMagic = "gitbox-snaplist-1"

// List modes.
const (
	// ListGit: tracked and untracked files that are not ignored, from
	// `git ls-files`.
	ListGit = "git"
	// ListWalk: every file under the workspace except .git directories;
	// used when the workspace is not a Git repository.
	ListWalk = "walk"
)

// MaxListBytes bounds the list the host reads.
const MaxListBytes = 64 << 20

// Listing is a parsed file list.
type Listing struct {
	Mode   string
	Commit string // HEAD, or "" (no repository, or no commit yet)
	Branch string // checked-out branch, or "" (detached, or no repository)
	Files  []string
}

// ListMain is `gitbox __snaplist`, run inside a sandbox at /workspace.
// It takes no arguments.
func ListMain(args []string) int {
	dir := "/workspace"
	list := listWorkspace
	switch {
	case len(args) == 3 && args[0] == "--managed":
		// Managed Mode (D-086): the metadata is Gitbox's, elsewhere.
		for _, p := range args[1:] {
			if !filepath.IsAbs(p) || filepath.Clean(p) != p {
				fmt.Fprintln(os.Stderr, "gitbox __snaplist: --managed takes two clean absolute paths")
				return 125
			}
		}
		gitDir := args[1]
		dir = args[2]
		list = func(dir string) (*Listing, error) {
			return listGit(dir, gitop.ManagedArgs(), gitop.ManagedEnv(gitDir, dir)...)
		}
	case len(args) == 2 && args[0] == "--native":
		// Trusted Mode (D-075): the list of the native repository, made
		// by the user's own Git like any local step (D-072), with no
		// inherited descriptor passed on to it.
		if !filepath.IsAbs(args[1]) || filepath.Clean(args[1]) != args[1] {
			fmt.Fprintln(os.Stderr, "gitbox __snaplist: --native takes a clean absolute path")
			return 125
		}
		if err := fdguard.CloseOnExecAbove(2); err != nil {
			fmt.Fprintln(os.Stderr, "gitbox __snaplist:", err)
			return 125
		}
		dir = args[1]
	case len(args) != 0:
		fmt.Fprintln(os.Stderr, "gitbox __snaplist: the only arguments are --native and a path, or --managed and two paths")
		return 125
	}
	l, err := list(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gitbox __snaplist:", err)
		return 125
	}
	w := bufio.NewWriter(os.Stdout)
	if err := WriteList(w, l); err != nil {
		return 125
	}
	if err := w.Flush(); err != nil {
		return 125
	}
	return 0
}

// WriteList writes l in the list format.
func WriteList(w io.Writer, l *Listing) error {
	for _, f := range append([]string{listMagic, l.Mode, l.Commit, l.Branch}, l.Files...) {
		if strings.IndexByte(f, 0) >= 0 {
			return errors.New("a field contains a NUL byte")
		}
		if _, err := io.WriteString(w, f+"\x00"); err != nil {
			return err
		}
	}
	return nil
}

func listWorkspace(dir string) (*Listing, error) {
	fi, err := os.Lstat(filepath.Join(dir, ".git"))
	switch {
	case err == nil && fi.IsDir():
		return listGit(dir, nil)
	case err == nil || errors.Is(err, fs.ErrNotExist):
		// No repository, or a .git file naming one elsewhere, which
		// is not in the workspace and not trusted: list the files.
		return listWalk(dir)
	default:
		return nil, err
	}
}

// gitArgs keep git from running anything the repository configures while
// it lists files (fsmonitor is a command; the untracked cache writes).
var gitArgs = []string{"-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-c", "safe.directory=*"}

// listGit lists with more arguments and environment for git than usual.
func listGit(dir string, more []string, env ...string) (*Listing, error) {
	git, err := exec.LookPath("git")
	if err != nil {
		return nil, errors.New("git is not installed in the sandbox")
	}
	run := func(args ...string) ([]byte, error) {
		c := exec.Command(git, append(append(append(append([]string(nil), gitArgs...), more...), "-C", dir), args...)...)
		c.Env = append(append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0"), env...)
		var out, errb bytes.Buffer
		c.Stdout, c.Stderr = &limited{&out, MaxListBytes}, &limited{&errb, 4096}
		if err := c.Run(); err != nil {
			return out.Bytes(), fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(errb.String()))
		}
		return out.Bytes(), nil
	}
	out, err := run("ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	l := &Listing{Mode: ListGit}
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) == 0 {
			continue
		}
		if len(l.Files) >= maxListEntries {
			return nil, fmt.Errorf("the workspace has more than %d files", maxListEntries)
		}
		l.Files = append(l.Files, string(p))
	}
	// No commit yet, or a detached HEAD, leaves these empty.
	if c, err := run("rev-parse", "--verify", "-q", "HEAD^{commit}"); err == nil {
		l.Commit = strings.TrimSpace(string(c))
	}
	if b, err := run("symbolic-ref", "-q", "--short", "HEAD"); err == nil {
		l.Branch = strings.TrimSpace(string(b))
	}
	return l, nil
}

func listWalk(dir string) (*Listing, error) {
	l := &Listing{Mode: ListWalk}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == ".git" {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if len(l.Files) >= maxListEntries {
			return fmt.Errorf("the workspace has more than %d files", maxListEntries)
		}
		l.Files = append(l.Files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return l, nil
}

// limited is a writer that fails once n bytes have been written.
type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if len(p) > l.n {
		return 0, errors.New("output larger than the limit")
	}
	l.n -= len(p)
	return l.w.Write(p)
}

// ParseList reads a list made inside a sandbox. Anything not exactly in
// the format, a list that was cut short included, is refused.
func ParseList(b []byte) (*Listing, error) {
	if len(b) > MaxListBytes {
		return nil, fmt.Errorf("file list larger than %d bytes", MaxListBytes)
	}
	if len(b) == 0 || b[len(b)-1] != 0 {
		return nil, errors.New("file list is incomplete")
	}
	fields := strings.Split(string(b[:len(b)-1]), "\x00")
	if len(fields) < 4 || fields[0] != listMagic {
		return nil, errors.New("not a file list")
	}
	l := &Listing{Mode: fields[1], Commit: fields[2], Branch: fields[3], Files: fields[4:]}
	if l.Mode != ListGit && l.Mode != ListWalk {
		return nil, fmt.Errorf("unknown list mode %q", printable(l.Mode))
	}
	if l.Commit != "" && !commitRe.MatchString(l.Commit) {
		return nil, fmt.Errorf("not a commit id: %q", printable(l.Commit))
	}
	if !validBranch(l.Branch) {
		l.Branch = ""
	}
	if l.Mode == ListWalk && (l.Commit != "" || l.Branch != "") {
		return nil, errors.New("a walked list names a commit")
	}
	if len(l.Files) > maxListEntries {
		return nil, fmt.Errorf("the file list has more than %d entries", maxListEntries)
	}
	return l, nil
}

// validBranch accepts what is safe to keep and show: printable UTF-8
// without spaces, at most 255 bytes. Git allows more; such a branch is
// simply not recorded.
func validBranch(s string) bool {
	if len(s) > 255 || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == '\\' {
			return false
		}
	}
	return true
}
