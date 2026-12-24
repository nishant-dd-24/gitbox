// Package app is the only home of Gitbox's Git operations (D-047): their
// preconditions, the snapshot taken before a change, the data a
// confirmation shows, and the translation of failures into plain
// language (addendum §5, §7, §9, §10). The TUI, the web UI and the CLI
// only render what it returns. Git itself always runs inside a sandbox
// (D-022): App reaches it only through a Runner.
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// Runner runs one `__gitop` request for the App's repository and returns
// the helper's raw answer. In Gitbox it is a session in a verified
// sandbox (session.GitOp). Tests may run the helper in process.
type Runner interface {
	RunGit(ctx context.Context, c Call) ([]byte, error)
}

// Call is one operation for a Runner.
type Call struct {
	Name    string // the op, for logs
	Request []byte
	// Write: the operation may change the workspace, so the runner takes
	// a recovery snapshot first and fails when it cannot.
	Write bool
	// Network: the operation reaches GitHub through the session's broker
	// (sign-in included); the helper is given the broker's URL.
	Network bool
}

// App runs operations on one repository's workspace.
type App struct {
	Repo   string // OWNER/REPO, for messages
	Runner Runner
	// Identity is recorded on checkpoints when the repository sets no
	// name and email of its own; nil leaves it to the repository.
	Identity *gitop.Identity
	// Who, when set, is asked for the Identity each time: a sign-in can
	// change it.
	Who func() *gitop.Identity
	// Activity, when set, keeps a history of each change (PLAN 14.4).
	// RecordFailed hears when an entry could not be kept; the change
	// itself has already happened and stands.
	Activity     Recorder
	RecordFailed func(error)
	Now          func() time.Time // for tests; nil is time.Now
	// Watch, in Trusted Mode, reads the repository's state so a plan is
	// refused when another program changed it after the review (D-074).
	Watch Watch
	// Trusted: the repository is the user's own folder (D-071), so the
	// advice names their own tools, not a Gitbox session or workspace.
	Trusted bool
	// Managed: Trusted, in Managed Mode on Windows (D-086), where Gitbox
	// has Git to itself and the PC may be shared.
	Managed bool
	// Editor, when set, is asked what it has not saved.
	Editor Editor
	// Backup is the automatic backup to GitHub; nil without one.
	Backup *BackupLink
	// Databases copies the project's databases; nil where nothing does.
	Databases *DatabaseLink
	// Copies brings files back from the recovery copies; nil without that.
	Copies *CopyLink
}

func (a *App) identity() *gitop.Identity {
	if a.Who != nil {
		return a.Who()
	}
	return a.Identity
}

// call runs req and returns the checked result.
func (a *App) call(ctx context.Context, req gitop.Request, write bool) (*gitop.Result, error) {
	return a.callNet(ctx, req, write, false)
}

func (a *App) callNet(ctx context.Context, req gitop.Request, write, network bool) (*gitop.Result, error) {
	req.Version = gitop.Version
	if err := req.Check(); err != nil {
		return nil, fmt.Errorf("app: %s: %w", req.Op, err) // a bug in App, not a user problem
	}
	if err := a.editorReady(ctx, req); err != nil {
		return nil, err
	}
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	out, err := a.Runner.RunGit(ctx, Call{Name: req.Op, Request: b, Write: write, Network: network})
	if err != nil {
		return nil, a.translate(req, err)
	}
	r, err := gitop.ParseResult(&req, out)
	if err != nil {
		return nil, a.translate(req, err)
	}
	if write {
		a.record(req, r)
	}
	return r, nil
}

// Status is the working tree and the checked-out branch.
func (a *App) Status(ctx context.Context) (*gitop.Status, error) {
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpStatus}, false)
	if err != nil {
		return nil, err
	}
	return r.Status, nil
}

// History lists up to limit commits from rev ("" is the current one),
// newest first.
func (a *App) History(ctx context.Context, rev string, limit int) (*gitop.Log, error) {
	if rev != "" && !gitop.ValidRev(rev) {
		return nil, &Problem{Kind: ProblemInput, What: "That is not the name of a checkpoint or a branch."}
	}
	if limit < 1 || limit > gitop.MaxCommits {
		limit = 50
	}
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpLog, Rev: rev, Limit: limit}, false)
	if err != nil {
		return nil, err
	}
	return r.Log, nil
}

// Branches lists the local and remote-tracking branches.
func (a *App) Branches(ctx context.Context) (*gitop.Branches, error) {
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpBranches}, false)
	if err != nil {
		return nil, err
	}
	return r.Branches, nil
}

// Changes is the diff of the working tree (or, staged, of what the next
// checkpoint would hold) against the last checkpoint, limited to paths.
func (a *App) Changes(ctx context.Context, staged bool, paths []string) (*gitop.Diff, error) {
	for _, p := range paths {
		if !gitop.ValidPath(p) {
			return nil, &Problem{Kind: ProblemInput, What: "That is not a file in the project."}
		}
	}
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpDiff, Staged: staged, Paths: paths}, false)
	if err != nil {
		return nil, err
	}
	return r.Diff, nil
}

// AllChanges is everything that changed since the last checkpoint, whatever
// is staged, with the content of new files, limited to paths. It is what a
// checkpoint of these files would hold.
func (a *App) AllChanges(ctx context.Context, paths []string) (*gitop.Diff, error) {
	for _, p := range paths {
		if !gitop.ValidPath(p) {
			return nil, &Problem{Kind: ProblemInput, What: "That is not a file in the project."}
		}
	}
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpDiff, All: true, Paths: paths}, false)
	if err != nil {
		return nil, err
	}
	return r.Diff, nil
}

// FileState describes a changed file's state in plain words, as every
// interface lists it.
func FileState(f gitop.File) string {
	switch f.Kind {
	case gitop.KindConflict:
		return "conflict"
	case gitop.KindUntracked:
		return "new, not tracked"
	}
	words := map[string]string{"M": "modified", "A": "added", "D": "deleted", "T": "type changed", "R": "renamed", "C": "copied"}
	if f.Index != "." && f.Worktree != "." {
		return words[f.Worktree] + ", partly staged"
	}
	if f.Index != "." {
		return words[f.Index] + ", staged"
	}
	return words[f.Worktree]
}

// OnGitHub is whether the branch the user is on has a copy on GitHub to
// compare it with, as last fetched.
func OnGitHub(s *gitop.Status) bool { return s.Upstream != "" && !s.Missing }

// Sync says how the branch the user is on compares with GitHub's copy, as
// last fetched.
func Sync(s *gitop.Status) string {
	switch {
	case s.Branch != "" && s.Head != "" && s.Upstream == "":
		return "not uploaded yet"
	case s.Missing:
		return "not on GitHub, as last fetched"
	}
	return AheadBehind(s.Ahead, s.Behind)
}

// AheadBehind says how a branch compares with GitHub's copy, as last
// fetched.
func AheadBehind(ahead, behind int) string {
	switch {
	case ahead == 0 && behind == 0:
		return "up to date, as last fetched"
	case behind == 0:
		return count(ahead, "checkpoint") + " not uploaded"
	case ahead == 0:
		return count(behind, "checkpoint") + " to get"
	}
	return count(ahead, "checkpoint") + " not uploaded, " + count(behind, "checkpoint") + " to get"
}
