// Package workspace manages persistent repository workspaces on the host
// (SRS §7). Workspaces are the only persistent writable data a sandbox
// sees; this package makes sure the path mounted is the one intended.
package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

// DefaultName is the workspace used when no repository is given.
const DefaultName = "default"

var (
	ownerRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9]|-[A-Za-z0-9]){0,38}$`)
	repoRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// ID identifies a workspace. Owner is empty for the default workspace.
type ID struct {
	Owner string
	Repo  string
}

// String returns OWNER/REPO, or "default".
func (id ID) String() string {
	if id.Owner == "" {
		return id.Repo
	}
	return id.Owner + "/" + id.Repo
}

// IsDefault reports whether this is the default workspace.
func (id ID) IsDefault() bool { return id.Owner == "" && id.Repo == DefaultName }

// ParseID validates "OWNER/REPO". An empty string selects the default
// workspace.
func ParseID(s string) (ID, error) {
	if s == "" {
		return ID{Repo: DefaultName}, nil
	}
	owner, repo, ok := strings.Cut(s, "/")
	if !ok || strings.Contains(repo, "/") {
		return ID{}, fmt.Errorf("repository %q: want OWNER/REPO", s)
	}
	repo = strings.TrimSuffix(repo, ".git")
	if len(owner) > 39 || !ownerRe.MatchString(owner) {
		return ID{}, fmt.Errorf("repository %q: invalid owner name", s)
	}
	if !repoRe.MatchString(repo) || repo == "." || repo == ".." || strings.HasPrefix(repo, "..") {
		return ID{}, fmt.Errorf("repository %q: invalid repository name", s)
	}
	return ID{Owner: owner, Repo: repo}, nil
}

// Manager owns a workspace root and a host-side state directory.
type Manager struct {
	Root     string // e.g. ~/gitbox/workspaces (expanded, absolute)
	StateDir string // e.g. ~/gitbox/state; never mounted into a sandbox
}

// ExpandHome expands a leading ~/ using the caller's home directory.
func ExpandHome(p string) (string, error) {
	if !strings.HasPrefix(p, "~/") {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, p[2:]), nil
}

// NewManager builds a manager for root (may start with ~/). The state dir
// is a sibling "state" directory of root's parent's "gitbox" convention:
// <dir(root)>/state.
func NewManager(root string) (*Manager, error) {
	r, err := ExpandHome(root)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(r) {
		return nil, fmt.Errorf("workspace root %q is not absolute", root)
	}
	r = filepath.Clean(r)
	return &Manager{Root: r, StateDir: filepath.Join(filepath.Dir(r), "state")}, nil
}

// checkPrivate verifies a path is a real directory owned by the caller and
// not writable by group or others.
func checkPrivate(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink; refusing to use it", path)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", path)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%s is not owned by you", path)
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s is writable by group or others (mode %o)", path, fi.Mode().Perm())
	}
	return nil
}

func ensureDir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	return checkPrivate(path)
}

// Path returns the workspace path for id without touching the filesystem.
func (m *Manager) Path(id ID) string { return filepath.Join(m.Root, id.Repo) }

// Workspace is a validated, existing workspace directory.
type Workspace struct {
	ID      ID
	Path    string // absolute, symlink-free
	Existed bool   // directory existed before this session
	IsRepo  bool   // contains a .git directory
}

type record struct {
	Owner   string    `json:"owner"`
	Created time.Time `json:"created"`
}

func (m *Manager) stateFile() string { return filepath.Join(m.StateDir, "workspaces.json") }

func (m *Manager) loadState() (map[string]record, error) {
	st := map[string]record{}
	b, err := os.ReadFile(m.stateFile())
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("%s: %w", m.stateFile(), err)
	}
	return st, nil
}

func (m *Manager) saveState(st map[string]record) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.stateFile() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.stateFile())
}

// withStateLock serialises read-modify-write cycles on workspaces.json
// between concurrent Gitbox processes.
func (m *Manager) withStateLock(fn func() error) error {
	f, err := os.OpenFile(filepath.Join(m.StateDir, ".state.lock"), os.O_CREATE|os.O_RDWR|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return fn()
}

// ErrConflict is returned when a workspace name is bound to another owner.
var ErrConflict = errors.New("workspace conflict")

// Open validates or creates the workspace for id and returns it. It never
// deletes anything.
func (m *Manager) Open(id ID) (*Workspace, error) {
	if err := ensureDir(m.Root); err != nil {
		return nil, fmt.Errorf("workspace root: %w", err)
	}
	if err := ensureDir(m.StateDir); err != nil {
		return nil, fmt.Errorf("state dir: %w", err)
	}
	if err := CheckAncestors(m.Root); err != nil {
		return nil, fmt.Errorf("workspace root: %w", err)
	}
	var ws *Workspace
	err := m.withStateLock(func() error {
		var err error
		ws, err = m.open(id)
		return err
	})
	return ws, err
}

func (m *Manager) open(id ID) (*Workspace, error) {
	st, err := m.loadState()
	if err != nil {
		return nil, err
	}
	if rec, ok := st[id.Repo]; ok && rec.Owner != id.Owner {
		other := rec.Owner + "/" + id.Repo
		if rec.Owner == "" {
			other = "the default workspace"
		}
		return nil, fmt.Errorf("%w: %s is already used by %s", ErrConflict, m.Path(id), other)
	}
	p := m.Path(id)
	ws := &Workspace{ID: id}
	if _, err := os.Lstat(p); err == nil {
		ws.Existed = true
		if _, ok := st[id.Repo]; !ok {
			return nil, fmt.Errorf("%w: %s exists but was not created by Gitbox; move it away or choose another name", ErrConflict, p)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	} else if err := os.Mkdir(p, 0o700); err != nil {
		return nil, err
	}
	if err := checkPrivate(p); err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return nil, err
	}
	rootReal, err := filepath.EvalSymlinks(m.Root)
	if err != nil {
		return nil, err
	}
	if filepath.Dir(real) != rootReal {
		return nil, fmt.Errorf("workspace %s resolves outside the workspace root", p)
	}
	ws.Path = real
	if fi, err := os.Lstat(filepath.Join(real, ".git")); err == nil && fi.IsDir() {
		ws.IsRepo = true
	}
	if _, ok := st[id.Repo]; !ok {
		st[id.Repo] = record{Owner: id.Owner, Created: time.Now().UTC()}
		if err := m.saveState(st); err != nil {
			return nil, err
		}
	}
	return ws, nil
}

// Existing checks the workspace for id as Open does, but never creates
// or records it: a Git operation works only on a workspace that Gitbox
// made for this repository. It returns an error matching
// os.ErrNotExist when there is none.
func (m *Manager) Existing(id ID) (*Workspace, error) {
	p := m.Path(id)
	if _, err := os.Lstat(p); err != nil {
		return nil, err
	}
	if err := CheckAncestors(m.Root); err != nil {
		return nil, fmt.Errorf("workspace root: %w", err)
	}
	st, err := m.loadState()
	if err != nil {
		return nil, err
	}
	rec, ok := st[id.Repo]
	switch {
	case !ok:
		return nil, fmt.Errorf("%w: %s exists but was not created by Gitbox; move it away or choose another name", ErrConflict, p)
	case rec.Owner != id.Owner:
		other := rec.Owner + "/" + id.Repo
		if rec.Owner == "" {
			other = "the default workspace"
		}
		return nil, fmt.Errorf("%w: %s is used by %s", ErrConflict, p, other)
	}
	if err := checkPrivate(p); err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return nil, err
	}
	rootReal, err := filepath.EvalSymlinks(m.Root)
	if err != nil {
		return nil, err
	}
	if filepath.Dir(real) != rootReal {
		return nil, fmt.Errorf("workspace %s resolves outside the workspace root", p)
	}
	ws := &Workspace{ID: id, Path: real, Existed: true}
	if fi, err := os.Lstat(filepath.Join(real, ".git")); err == nil && fi.IsDir() {
		ws.IsRepo = true
	}
	return ws, nil
}

// Lock takes an exclusive, non-blocking lock on the workspace so that two
// sessions never share it. The kernel releases it if the process dies.
func (m *Manager) Lock(id ID) (release func(), err error) {
	if err := ensureDir(m.StateDir); err != nil {
		return nil, err
	}
	if err := CheckAncestors(m.StateDir); err != nil {
		return nil, fmt.Errorf("state dir: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(m.StateDir, id.Repo+".lock"), os.O_CREATE|os.O_RDWR|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("workspace %s is in use by another Gitbox session", id)
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}

// Listed is one workspace in List.
type Listed struct {
	ID      ID
	Path    string
	Created time.Time
	Missing bool // recorded, but its directory is gone
}

// List returns the workspaces Gitbox created, the default one included,
// sorted by name. It reads the record without the state lock: a
// workspace created at the same moment may be missing from the list.
func (m *Manager) List() ([]Listed, error) {
	st, err := m.loadState()
	if err != nil {
		return nil, err
	}
	var out []Listed
	for repo, rec := range st {
		id := ID{Owner: rec.Owner, Repo: repo}
		l := Listed{ID: id, Path: m.Path(id), Created: rec.Created}
		if _, err := os.Lstat(l.Path); errors.Is(err, os.ErrNotExist) {
			l.Missing = true
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID.String() < out[j].ID.String() })
	return out, nil
}

// Destroy deletes a workspace after confirm returns the exact repository
// name. It is only reachable from `gitbox --destroy` (SRS §7.3).
func (m *Manager) Destroy(id ID, confirm func(prompt string) (string, error)) error {
	st, err := m.loadState()
	if err != nil {
		return err
	}
	rec, ok := st[id.Repo]
	if !ok || rec.Owner != id.Owner {
		return fmt.Errorf("no Gitbox workspace for %s", id)
	}
	release, err := m.Lock(id)
	if err != nil {
		return err
	}
	defer release()
	p := m.Path(id)
	if err := checkPrivate(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	answer, err := confirm(fmt.Sprintf("This permanently deletes %s and any uncommitted or unpushed work in it.\nType the repository name (%s) to confirm: ", p, id.Repo))
	if err != nil {
		return err
	}
	if strings.TrimSpace(answer) != id.Repo {
		return errors.New("confirmation did not match; nothing was deleted")
	}
	if err := removeTree(p); err != nil {
		return err
	}
	if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s still exists after deletion", p)
	}
	return m.withStateLock(func() error {
		st, err := m.loadState()
		if err != nil {
			return err
		}
		delete(st, id.Repo)
		return m.saveState(st)
	})
}
