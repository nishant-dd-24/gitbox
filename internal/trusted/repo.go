package trusted

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// Native repository access (D-074, TRUSTED-MODE §3). A path is resolved
// with its symlinks once and from then on is held by the open directory,
// whose device and inode are what the registry records.

// Repo is an opened native repository.
type Repo struct {
	Path   string // resolved, absolute
	GitDir string // Path/.git
	Dev    uint64
	Ino    uint64
	dir    *os.File // held open: the same directory for the whole session
}

// ErrRefused marks a path that Trusted Mode will not open.
var ErrRefused = errors.New("not opened")

func refuse(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrRefused, fmt.Sprintf(format, args...))
}

// Places is where Gitbox keeps its own files; no repository inside them
// is opened in Trusted Mode (Isolated workspaces stay Isolated).
type Places struct {
	Home          string
	WorkspaceRoot string
	StateDir      string
}

// Open checks path against D-074 and opens it. The caller closes it.
func Open(path string, pl Places) (*Repo, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, refuse("%s: %v", path, unwrapPath(err))
	}
	f, err := os.OpenFile(resolved, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, refuse("%s is not a directory you can open: %v", path, unwrapPath(err))
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
		}
	}()
	var st syscall.Stat_t
	if err := syscall.Fstat(int(f.Fd()), &st); err != nil {
		return nil, err
	}
	if resolved == "/" {
		return nil, refuse("/ is not a repository Gitbox opens")
	}
	if int(st.Uid) != os.Getuid() {
		return nil, refuse("%s belongs to another user", resolved)
	}
	for _, p := range []struct{ dir, what string }{
		{pl.Home, ""},
		{pl.WorkspaceRoot, "Gitbox's workspaces, which open in Isolated Mode"},
		{pl.StateDir, "Gitbox's own state directory"},
	} {
		d := cleanResolved(p.dir)
		if d == "" {
			continue
		}
		if p.what == "" {
			if resolved == d {
				return nil, refuse("%s is your home directory; open the repository inside it", resolved)
			}
			continue
		}
		if resolved == d || within(resolved, d) {
			return nil, refuse("%s is inside %s", resolved, p.what)
		}
	}
	gitDir := filepath.Join(resolved, ".git")
	gi, err := os.Lstat(gitDir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, refuse("%s has no .git directory: Trusted Mode opens a repository's working folder, not a bare repository or a plain folder", resolved)
	case err != nil:
		return nil, err
	case gi.Mode()&fs.ModeSymlink != 0:
		return nil, refuse("%s/.git is a symbolic link; Gitbox does not follow it", resolved)
	case gi.Mode().IsRegular():
		return nil, refuse("%s/.git is a file, as in a linked worktree or a submodule; this version opens only a repository with its own .git directory", resolved)
	case !gi.IsDir():
		return nil, refuse("%s/.git is not a directory", resolved)
	}
	if gs, ok := gi.Sys().(*syscall.Stat_t); !ok || int(gs.Uid) != os.Getuid() {
		return nil, refuse("%s/.git belongs to another user", resolved)
	}
	ok = true
	return &Repo{Path: resolved, GitDir: gitDir, Dev: uint64(st.Dev), Ino: st.Ino, dir: f}, nil
}

// Close releases the directory.
func (r *Repo) Close() error {
	if r.dir == nil {
		return nil
	}
	err := r.dir.Close()
	r.dir = nil
	return err
}

// Moved reports whether the path now names a different directory from
// the one that was opened.
func (r *Repo) Moved() bool {
	var st syscall.Stat_t
	if err := syscall.Stat(r.Path, &st); err != nil {
		return true
	}
	return uint64(st.Dev) != r.Dev || st.Ino != r.Ino
}

func cleanResolved(p string) string {
	if p == "" {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

func unwrapPath(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// GitHub repository names from an origin URL (TRUSTED-MODE §3).
var (
	httpsOrigin = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+?)(?:\.git)?/?$`)
	scpOrigin   = regexp.MustCompile(`^git@github\.com:([^/]+)/([^/]+?)(?:\.git)?$`)
	sshOrigin   = regexp.MustCompile(`^ssh://git@github\.com(?::22)?/([^/]+)/([^/]+?)(?:\.git)?/?$`)
)

// GitHubOf returns OWNER/REPO for an origin URL on github.com, or "" when
// the URL is anything else: such a repository is local only.
func GitHubOf(url string) string {
	for _, re := range []*regexp.Regexp{httpsOrigin, scpOrigin, sshOrigin} {
		if m := re.FindStringSubmatch(url); m != nil {
			id, err := workspace.ParseID(m[1] + "/" + m[2])
			if err != nil || id.Owner == "" {
				return ""
			}
			return id.String()
		}
	}
	return ""
}

// gitLockNames are Git's own lock files at the top of the Git directory.
var gitLockNames = []string{"index.lock", "HEAD.lock", "ORIG_HEAD.lock", "FETCH_HEAD.lock", "config.lock", "packed-refs.lock", "shallow.lock", "MERGE_HEAD.lock"}

// maxRefEntries bounds the walk of refs/ when looking for lock files.
const maxRefEntries = 100000

// GitLocks lists Git's lock files present in the repository, relative to
// its Git directory. Gitbox never creates, removes or waits out one: an
// operation that meets one stops and names it (D-074, TR-REPO-006).
func GitLocks(gitDir string) ([]string, error) {
	var out []string
	for _, n := range gitLockNames {
		if _, err := os.Lstat(filepath.Join(gitDir, n)); err == nil {
			out = append(out, n)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	seen := 0
	refs := filepath.Join(gitDir, "refs")
	err := filepath.WalkDir(refs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && p == refs {
				return filepath.SkipAll
			}
			return err
		}
		if seen++; seen > maxRefEntries {
			return fmt.Errorf("%s holds more than %d entries", refs, maxRefEntries)
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".lock") {
			rel, _ := filepath.Rel(gitDir, p)
			out = append(out, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// LockedError says which of Git's lock files stopped an operation.
type LockedError struct{ Files []string }

func (e *LockedError) Error() string {
	return fmt.Sprintf("another program is using Git in this repository (%s exists); Gitbox stopped without changing anything. When that program has finished, try again; Gitbox never removes Git's lock files", strings.Join(e.Files, ", "))
}

// CheckGitLocks returns a *LockedError when any of Git's lock files exist.
func CheckGitLocks(gitDir string) error {
	l, err := GitLocks(gitDir)
	if err != nil {
		return err
	}
	if len(l) > 0 {
		return &LockedError{Files: l}
	}
	return nil
}

// Origin is what the native repository's origin says.
type Origin struct {
	URL    string // as configured; "" without an origin
	GitHub string // OWNER/REPO, or "" when the origin is not on github.com
	// Why explains a local-only repository in plain words.
	Why string
}

// OriginOf reads remote.origin.url from the repository's own
// configuration file only: no included files, no global or system
// configuration, nothing that runs (D-074).
func OriginOf(ctx context.Context, r *Repo) (Origin, error) {
	c := exec.CommandContext(ctx, "git", "config", "--file", filepath.Join(r.GitDir, "config"), "--no-includes", "--get-all", "remote.origin.url")
	c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	var out bytes.Buffer
	c.Stdout = &out
	err := c.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return Origin{Why: "it has no remote named origin, so it is local only: uploads and fetches are refused"}, nil
	}
	if err != nil {
		return Origin{}, fmt.Errorf("reading origin from %s: %w", r.GitDir, err)
	}
	if out.Len() > 8192 {
		return Origin{Why: "its origin address is too long to be a GitHub repository: uploads and fetches are refused"}, nil
	}
	urls := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(urls) != 1 {
		return Origin{Why: "its origin has more than one address, so Gitbox cannot tell which GitHub repository it is: uploads and fetches are refused"}, nil
	}
	o := Origin{URL: urls[0], GitHub: GitHubOf(urls[0])}
	if o.GitHub == "" {
		o.Why = "its origin is not a repository on github.com, so it is local only: uploads and fetches are refused"
	}
	return o, nil
}

// operationNames says in plain words what each of Git's in-progress
// markers means.
var operationNames = map[string]string{
	"MERGE_HEAD":       "a merge",
	"CHERRY_PICK_HEAD": "a cherry-pick",
	"REVERT_HEAD":      "a revert",
	"rebase-merge":     "a rebase",
	"rebase-apply":     "a rebase",
	"sequencer":        "a series of cherry-picks or reverts",
}

// InProgress lists, in plain words and without duplicates, the Git
// operations that the repository's Git directory says are unfinished.
// It only looks; it never reads or changes Git's files.
func InProgress(gitDir string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, n := range gitMarkers {
		if _, err := os.Lstat(filepath.Join(gitDir, n)); err == nil {
			if w := operationNames[n]; !seen[w] {
				seen[w] = true
				out = append(out, w)
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return out, nil
}
