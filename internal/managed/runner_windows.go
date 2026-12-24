package managed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/gitstate"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/vstudio"
	"github.com/nishant-dd-24/gitbox/internal/winproc"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// ErrInUse: another Gitbox works on the project.
var ErrInUse = errors.New("the project is open in another Gitbox window on this PC")

// Lock is held while a Gitbox works on a project.
type Lock struct{ f *os.File }

// Lock takes the project for this Gitbox, or returns ErrInUse. Only its
// holder runs Git here, so lock files of Git's that are left are those
// of a Git that a crash or a power cut ended, and they are removed: in
// this mode nobody else would. It returns their names.
func (p *Project) Lock() (*Lock, []string, error) {
	f, err := fsafe.OpenFile(filepath.Join(p.dir, "lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, nil, err
	}
	if err := fsafe.TryLock(f); err != nil {
		f.Close()
		if errors.Is(err, fsafe.ErrLocked) {
			err = ErrInUse
		}
		return nil, nil, err
	}
	stale, err := gitstate.Locks(p.GitDir())
	for _, n := range stale {
		if e := os.Remove(filepath.Join(p.GitDir(), n)); e != nil && err == nil {
			err = e
		}
	}
	if err != nil {
		fsafe.Unlock(f)
		return nil, nil, err
	}
	return &Lock{f}, stale, nil
}

// Release lets another Gitbox work on the project.
func (l *Lock) Release() error { return fsafe.Unlock(l.f) }

// Runner carries out Git operations in a managed project: it is the
// app's way to Git (app.Runner). Each runs in a process of its own,
// `gitbox __gitop --managed`, as the user.
type Runner struct {
	Project *Project
	Self    string // gitbox.exe
	// BeforeWrite runs before every operation that may change something,
	// to keep a recovery copy. Without it such operations are refused.
	// paths are the files that were chosen for it.
	BeforeWrite func(ctx context.Context, name string, paths []string) error
	// GitHub is for uploads and downloads; without it they are refused.
	GitHub *GitHub
	// After, if set, runs after each operation that may have changed the
	// project, or what GitHub has of it.
	After func()

	// writing is held while an operation changes the project.
	writing sync.Mutex
	over    bool // the session has ended; under writing
}

// ErrEnded: the session is over, and with it the lock on the project.
var ErrEnded = errors.New("this Gitbox session has ended; nothing was changed")

// writeLimit is how long an operation that changes something may take.
const writeLimit = 10 * time.Minute

// ErrNoCopy: no recovery copy could be made first.
var ErrNoCopy = errors.New("no recovery copy could be made first, so nothing was changed")

// ErrNetwork: this session has no way to GitHub.
var ErrNetwork = errors.New("this session does not reach GitHub; nothing was changed")

// Run carries out one request. name is the operation, for messages.
func (r *Runner) Run(ctx context.Context, name string, request []byte, write, network bool) ([]byte, error) {
	if err := r.Project.CheckFolder(); err != nil {
		return nil, err
	}
	if (write || network) && r.After != nil {
		defer r.After()
	}
	if network {
		// Recovery copies go on being made while GitHub is asked: that
		// changes nothing in the project's folder.
		var req gitop.Request
		if err := json.Unmarshal(request, &req); err != nil {
			return nil, err
		}
		out, done, err := r.network(ctx, &req)
		if err != nil || done {
			return out, err
		}
		if req.Op == gitop.OpFetch { // what is left is to show them
			request, write = []byte(fmt.Sprintf(`{"version":%d,"op":%q}`, gitop.Version, gitop.OpBranches)), false
		}
	}
	limit := time.Duration(0)
	if write {
		r.writing.Lock()
		defer r.writing.Unlock()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if r.over {
			return nil, ErrEnded
		}
		t, err := r.Project.Look()
		if err != nil {
			return nil, err
		}
		if !t.None() {
			return nil, t
		}
		var req gitop.Request
		if err := json.Unmarshal(request, &req); err != nil {
			return nil, err
		}
		if rev := r.Project.target(ctx, &req); rev != "" {
			if err := r.Project.Supported(ctx, rev); err != nil {
				return nil, err
			}
		}
		if r.BeforeWrite == nil {
			return nil, fmt.Errorf("%s: %w", name, ErrNoCopy)
		}
		if err := r.BeforeWrite(ctx, name, req.Paths); err != nil {
			return nil, fmt.Errorf("%s: %w: %v", name, ErrNoCopy, err)
		}
		// Once Git writes it is left to finish: stopped half way, it
		// leaves the project half done.
		ctx, limit = context.WithoutCancel(ctx), writeLimit
	}
	return r.Project.helper(ctx, r.Self, "__gitop", request, gitop.MaxResultBytes, limit)
}

// helper runs one of Gitbox's own subcommands on the project and returns
// what it wrote.
func (p *Project) helper(ctx context.Context, self, command string, in []byte, max int, limit time.Duration) ([]byte, error) {
	c := exec.Command(self, command, "--managed", p.GitDir(), p.Folder)
	c.Dir = p.dir // a program's own folder cannot be deleted or renamed
	c.Env = winproc.Env(baseEnv(p.git))
	c.Stdin = bytes.NewReader(in)
	out, errb := &capped{n: max}, &capped{n: gitop.MaxDetailBytes}
	c.Stdout, c.Stderr = out, errb
	err := winproc.Run(ctx, c, limit)
	switch {
	case errors.Is(err, winproc.ErrTimeLimit), ctx.Err() != nil && errors.Is(err, ctx.Err()):
		return nil, err
	case err != nil:
		if d := strings.TrimSpace(errb.String()); d != "" {
			return nil, fmt.Errorf("the Git helper failed: %s", d)
		}
		return nil, fmt.Errorf("the Git helper failed: %w", err)
	case out.over:
		return nil, fmt.Errorf("the Git helper's answer is larger than %d bytes", max)
	}
	return out.Bytes(), nil
}

// capped keeps the first n bytes written and notes whether there were more.
type capped struct {
	bytes.Buffer
	n    int
	over bool
}

func (c *capped) Write(b []byte) (int, error) {
	keep := min(len(b), c.n-c.Len())
	c.over = c.over || keep < len(b)
	c.Buffer.Write(b[:keep])
	return len(b), nil
}

// State and Files are app.Watch: a reviewed plan is refused when the
// project changed after the review (D-074), which Visual Studio can do
// at any moment.
func (p *Project) State() (string, error) {
	if err := p.CheckFolder(); err != nil {
		return "", err
	}
	gr, err := os.OpenRoot(p.GitDir())
	if err != nil {
		return "", err
	}
	defer gr.Close()
	return gitstate.State(gr)
}

// Files is a digest of a status and of the files it lists.
func (p *Project) Files(st *gitop.Status) (string, error) {
	if err := p.CheckFolder(); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(p.Folder)
	if err != nil {
		return "", err
	}
	defer root.Close()
	return gitstate.Files(root, st)
}

// Copies keeps recovery copies of a project on this PC: when a session
// starts, before every change, every few minutes, and at the end.
type Copies struct {
	Project *Project
	Store   *recovery.Store
	Self    string
	Session string // 16 hex digits
	Journal *recovery.Journal

	// Notice hears of a copy that had to do without Git, or without what
	// Visual Studio holds unsaved; may be nil.
	Notice func(string)
	// Ask is how the copies ask Visual Studio for unsaved text; tests
	// replace it.
	Ask func() *Editors

	mu     sync.Mutex
	last   string             // the tree digest of the last copy
	kept   *recovery.Manifest // the last copy
	before string             // the copy of how things were before the last change
	alone  bool               // start no other program: Windows is shutting down
	commit string             // where Git last said that the project is
	branch string
	// ignored are the files that Git left out the last time it was
	// asked, by the names that Windows compares.
	ignored map[string]bool
}

// OpenCopies opens the project's recovery store, in its private folder.
func (p *Project) OpenCopies(self, session string) (*Copies, error) {
	s, err := recovery.Open(p.dir, StoreKey)
	if err != nil {
		return nil, err
	}
	c := &Copies{Project: p, Store: s, Self: self, Session: session}
	c.Ask = func() *Editors {
		if c.alone {
			return p.EditorsAlone(aloneLimit)
		}
		return p.Editors(self, vstudio.DoRead)
	}
	// What the newest copy holds, whole and checked, needs no second one.
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	if n := len(all); n > 0 && all[n-1].Status == recovery.StatusOK && s.Verify(all[n-1].Manifest) == nil {
		c.kept, c.last = all[n-1].Manifest, recovery.TreeDigest(all[n-1].Manifest.Files)
	}
	return c, nil
}

// aloneLimit is how long Visual Studio has to answer while Windows shuts
// down, which gives Gitbox a few seconds in all.
const aloneLimit = 1500 * time.Millisecond

// Take copies every file that Git would keep, with what Visual Studio
// holds unsaved (WINDOWS.md §10, S2), unless nothing changed since the
// last copy; it returns nil, nil then.
func (c *Copies) Take(ctx context.Context, reason string) (*recovery.Manifest, error) {
	return c.take(ctx, reason, true, "", nil)
}

// take is Take, with what Visual Studio holds unsaved or without. action is
// what the copy is made before, and paths are the files chosen for it: one
// that changes files has a copy of its own, so that the copy can say so.
func (c *Copies) take(ctx context.Context, reason string, unsaved bool, action string, paths []string) (*recovery.Manifest, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.Project
	if err := p.CheckFolder(); err != nil {
		return nil, err
	}
	t, err := p.Look()
	if err != nil {
		return nil, err
	}
	l := &recovery.Listing{Commit: c.commit, Branch: c.branch}
	// Git leaves out what lies in another repository, and that may be all
	// the user's files. The copy must not.
	direct := c.alone || len(t.Repositories) > 0
	if !direct {
		listed, err := c.list(ctx)
		switch {
		case err == nil:
			l, c.commit, c.branch = listed, listed.Commit, listed.Branch
			c.ignored = p.leftOut(listed.Files)
		case ctx.Err() != nil:
			return nil, ctx.Err()
		default:
			// A copy must not depend on Git.
			direct = true
			if c.Notice != nil {
				c.Notice(fmt.Sprintf("Git could not list the project's files (%v), so the recovery copy holds every file but those that Git ignored before", err))
			}
		}
	}
	if direct {
		l.Files, err = p.walk()
		if len(t.Repositories) == 0 {
			// Large ones, such as a database, would take longer than
			// Windows waits. What is new since then is copied.
			l.Files = slices.DeleteFunc(l.Files, func(f string) bool { return c.ignored[winsys.UpperName(f)] })
		}
	}
	if err != nil {
		return nil, fmt.Errorf("listing the files of %s: %w", p.Folder, err)
	}
	var texts map[string][]byte
	var missing string
	if unsaved {
		texts, missing = p.typed(c.Ask(), l)
	}
	if missing != "" && c.Notice != nil {
		c.Notice("what is not saved in Visual Studio may be missing from the recovery copies: " + note(missing))
	}
	m, err := recovery.Capture(c.Store, p.Folder, l.Files, recovery.CaptureOptions{Recheck: true, Typed: texts})
	if err != nil {
		return nil, err
	}
	m.NoTyping = note(missing)
	if len(m.Files) == 0 {
		return nil, nil
	}
	digest := recovery.TreeDigest(m.Files)
	if digest == c.last && len(m.Changing) == 0 && (action == "" || filesStay(action)) {
		return nil, nil
	}
	// Visual Studio may write at any moment: never "complete".
	m.Repo, m.Session, m.Reason, m.Consistency = p.Repo, c.Session, reason, recovery.BestEffort
	m.BaseCommit, m.Branch, m.BootID = l.Commit, l.Branch, winsys.BootID()
	m.Action, m.Chosen = action, paths
	if err := c.Store.Commit(m); err != nil {
		return nil, err
	}
	c.kept, c.last = m, digest
	if c.Journal != nil {
		// A journal that cannot be written does not undo the copy.
		c.Journal.Append(recovery.Record{Type: recovery.JournalSnapshot, Snapshot: m.ID})
	}
	return m, nil
}

// newest is the last copy, or nil.
func (c *Copies) newest() *recovery.Manifest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.kept
}

// leftOut are the project's files that are not among listed. The names
// are compared as Windows does: Git may know a file by another spelling,
// and it must not count as left out then. Without an answer it is none.
func (p *Project) leftOut(listed []string) map[string]bool {
	all, err := p.walk()
	if err != nil {
		return nil
	}
	kept := make(map[string]bool, len(listed))
	for _, f := range listed {
		kept[winsys.UpperName(f)] = true
	}
	out := map[string]bool{}
	for _, f := range all {
		if k := winsys.UpperName(f); !kept[k] {
			out[k] = true
		}
	}
	return out
}

// list asks Git, through Gitbox's helper, for the files it would keep.
func (c *Copies) list(ctx context.Context) (*recovery.Listing, error) {
	raw, err := c.Project.helper(ctx, c.Self, "__snaplist", nil, recovery.MaxListBytes, 2*time.Minute)
	if err != nil {
		return nil, err
	}
	return recovery.ParseList(raw)
}

// BeforeWrite is Runner.BeforeWrite.
func (c *Copies) BeforeWrite(ctx context.Context, name string, paths []string) error {
	m, err := c.take(ctx, recovery.ReasonBeforeGitOp, true, name, paths)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if m == nil { // nothing had changed since the last one
		m = c.kept
	}
	if c.before = ""; m != nil {
		c.before = m.ID
	}
	return nil
}

// Before is the copy of how things were before the last change, or "".
func (c *Copies) Before() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.before
}

// filesStay is whether an operation changes no file of the project's.
func filesStay(name string) bool {
	switch name {
	case gitop.OpCommit, gitop.OpAmend, gitop.OpFetch, gitop.OpPush, gitop.OpForgetKept:
		return true
	}
	return false
}
