// Package gitop is the protocol between Gitbox on the host and the Git
// operations it runs inside a sandbox (`__gitop`, PLAN 13.1, D-053).
// Git never runs on the host against the workspace (D-022): the host
// sends one Request on the helper's standard input and reads one Result
// from its standard output. The result is written by code that runs next
// to the repository's untrusted content, so the host parses it strictly
// (ParseResult): unknown fields, wrong shapes, bad ids, oversized lists
// and strings are refused, never trusted or repaired. Strings in a valid
// result are still untrusted text and are escaped when shown.
package gitop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Version is the protocol version both sides must use.
const Version = 1

// Limits on what the host accepts.
const (
	MaxResultBytes  = 16 << 20
	MaxRequestBytes = 1 << 20
	MaxFiles        = 100000
	MaxCommits      = 500
	MaxBranches     = 10000
	MaxPatchBytes   = 4 << 20
	MaxPathBytes    = 4096
	MaxTextBytes    = 4096 // names, subjects, messages
	MaxDetailBytes  = 2000 // the error detail
)

// Ops.
const (
	OpStatus   = "status"
	OpLog      = "log"
	OpBranches = "branches"
	OpDiff     = "diff"
	// OpCommit changes the repository; the host runs it as a writing
	// operation, after a recovery snapshot.
	OpCommit = "commit"
	// Network ops: they reach GitHub through the session's broker.
	OpFetch = "fetch" // update the remote-tracking branches
	OpPush  = "push"  // upload a branch, never forced
	OpPull  = "pull"  // get latest: fetch, then fast-forward only
	// Branches (PLAN 13.5).
	OpSwitch       = "switch"        // switch to a branch, or create one and switch
	OpDeleteBranch = "delete-branch" // delete a local branch, keeping its commits
	// Combining work (PLAN 13.6).
	OpMerge    = "merge"        // combine a revision into the current branch
	OpConflict = "conflict"     // both versions of one conflicted file
	OpResolve  = "resolve"      // settle conflicted files one way
	OpFinish   = "finish-merge" // record the combination or revert once nothing conflicts
	OpAbort    = "abort-merge"  // go back to before combining or reverting
	// Undoing (PLAN 13.7).
	OpDiscard = "discard" // put files back as in the last commit
	OpRevert  = "revert"  // a new commit that undoes one
	OpReset   = "reset"   // move the current branch, keeping the old commit
	// Rewriting checkpoints (PLAN 13.9).
	OpAmend = "amend"       // change the last commit's message or add files to it
	OpCopy  = "cherry-pick" // copy one commit onto the current branch
	// OpRebase rearranges the commits of the current branch after Rev:
	// in a new order, some dropped, some folded into the one before.
	OpRebase = "rebase"

	// OpKept lists the commits Gitbox kept under refs/gitbox/ when a
	// branch was reset, deleted, rewritten or replaced on GitHub;
	// OpForgetKept stops keeping the ones named (D-064).
	OpKept       = "kept"
	OpForgetKept = "forget-kept"

	// OpBringBack puts the project in the state that the automatic backup
	// Rev was made from (Managed Mode).
	OpBringBack = "bring-back"
)

// Steps of a rearrangement (git rebase --interactive), one per commit.
const (
	StepPick   = "pick"   // keep the commit
	StepDrop   = "drop"   // leave it out
	StepSquash = "squash" // fold it into the one before, keeping both messages
	StepFixup  = "fixup"  // fold it into the one before, keeping that message
)

// MaxSteps bounds how many commits one rearrangement covers.
const MaxSteps = 1000

// Step is what a rearrangement does with one commit.
type Step struct {
	Action string `json:"action"`
	ID     string `json:"id"`
}

// EmptyAfterSettling is the detail of ErrNothingToSave when finishing a
// revert or copy whose files were settled so that nothing changes: it is
// over, and nothing was recorded.
const EmptyAfterSettling = "nothing changes as settled"

// NextConflicts is the detail of ErrConflict when finishing places one
// commit of a rebase and the next one conflicts too.
const NextConflicts = "the next commit conflicts too"

// LaterChanges is the detail of ErrConflict when a commit cannot be undone
// whole, because later ones changed the same lines.
const LaterChanges = "later commits changed the same lines"

// Reset modes.
const (
	ResetSoft  = "soft"  // keep every change, ready to record
	ResetMixed = "mixed" // keep every change in the files, not ready to record
	ResetHard  = "hard"  // put the files back as in the target commit
	// ResetKeep puts back only the files in which the two commits differ, and
	// refuses, changing nothing, when one of them has changes in no commit.
	ResetKeep = "keep"
)

// ResetRef is where the commit a reset moved away from is kept, so a
// reset never makes a commit unreachable (D-057).
func ResetRef(branch, id string) string { return "refs/gitbox/reset/" + branch + "/" + id }

// RewrittenRef is where amend and rebase keep the commit the branch was
// at before they rewrote it.
func RewrittenRef(branch, id string) string { return "refs/gitbox/rewritten/" + branch + "/" + id }

// ReplacedRef is where a replacing upload keeps the commit GitHub's
// branch was at, so the work it took off GitHub stays on this computer.
func ReplacedRef(branch, id string) string { return ReplacedPrefix + branch + "/" + id }

// ReplacedPrefix is where every ReplacedRef lives.
const ReplacedPrefix = "refs/gitbox/replaced/"

// Ways to settle a conflicted file.
const (
	TakeOurs   = "ours"   // the version on the current branch
	TakeTheirs = "theirs" // the version being combined in
	TakeEdited = "edited" // the file as the user edited it, markers removed
	TakeBoth   = "both"   // Git's combination, and where both changed something, ours and then theirs
)

// MaxVersionBytes is how much of each version of a conflicted file is
// returned.
const MaxVersionBytes = 1 << 20

// MaxConflictPatch is how much of the differences between both versions
// is returned.
const MaxConflictPatch = 256 << 10

// KeptRef is where a deleted branch's last commit is kept, so deleting a
// branch never loses work (D-055).
func KeptRef(branch, id string) string { return "refs/gitbox/deleted/" + branch + "/" + id }

// The kinds of kept commit, by the part of refs/gitbox/ they are under.
const (
	KeptReset     = "reset"
	KeptDeleted   = "deleted"
	KeptRewritten = "rewritten"
	KeptReplaced  = "replaced"
)

// KeptKinds are where Gitbox keeps commits, in the order listed.
var KeptKinds = []string{KeptReset, KeptDeleted, KeptRewritten, KeptReplaced}

// MaxKept bounds how many kept commits are listed or forgotten at once.
const MaxKept = 500

// ParseKeptRef splits a kept commit's ref into its kind, the branch it
// came from and the commit id, and says whether it is one Gitbox makes.
func ParseKeptRef(ref string) (kind, branch, id string, ok bool) {
	for _, k := range KeptKinds {
		rest, found := strings.CutPrefix(ref, "refs/gitbox/"+k+"/")
		if !found {
			continue
		}
		i := strings.LastIndexByte(rest, '/')
		if i < 0 || !ValidRefName(rest[:i]) || !ValidID(rest[i+1:]) || len(ref) > MaxTextBytes {
			return "", "", "", false
		}
		return k, rest[:i], rest[i+1:], true
	}
	return "", "", "", false
}

// KeptCommit is one kept commit.
type KeptCommit struct {
	Ref string `json:"ref"` // refs/gitbox/KIND/BRANCH/ID
	ID  string `json:"id"`  // what the ref points at
	// Listing only: the commit's date (Unix seconds), its subject, and how
	// many commits only it still holds: none is on a branch or GitHub's
	// copy as last fetched.
	Time    int64  `json:"time,omitempty"`
	Subject string `json:"subject,omitempty"`
	Only    int    `json:"only,omitempty"`
}

// Kept lists kept commits, newest first; More says some were left out.
type Kept struct {
	Commits []KeptCommit `json:"commits"`
	More    bool         `json:"more,omitempty"`
}

var remoteRE = regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]{1,5}/[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}\.git$`)

// RemoteOK says whether u is a session broker's repository URL, the only
// remote the helper takes.
func RemoteOK(u string) bool { return remoteRE.MatchString(u) }

// Network says whether op needs the broker.
func Network(op string) bool { return op == OpFetch || op == OpPush || op == OpPull }

// MaxMessageBytes bounds a commit message.
const MaxMessageBytes = 16 << 10

func validMessage(m string) bool {
	return strings.TrimSpace(m) != "" && len(m) <= MaxMessageBytes && strings.IndexByte(m, 0) < 0 && utf8.ValidString(m)
}

// Writes says whether op changes the workspace or the repository.
func Writes(op string) bool {
	switch op {
	case OpCommit, OpSwitch, OpDeleteBranch, OpMerge, OpResolve, OpFinish, OpAbort, OpDiscard, OpRevert, OpReset, OpAmend, OpCopy, OpRebase, OpForgetKept, OpBringBack:
		return true
	}
	return Network(op)
}

// Request is one operation.
type Request struct {
	Version int    `json:"version"`
	Op      string `json:"op"`
	// Log: the revision to start from ("" is HEAD), one whose history is
	// left out, and how many commits. Diff: Since and Rev compare two
	// commits. Revert, reset, merge: the commit.
	Rev   string `json:"rev,omitempty"`
	Since string `json:"since,omitempty"`
	Limit int    `json:"limit,omitempty"`
	// Push, pull, switch, delete-branch: the local branch.
	Branch string `json:"branch,omitempty"`
	// Switch: create the branch, at Rev or HEAD.
	Create bool `json:"create,omitempty"`
	// Delete-branch: delete even with commits no other branch has.
	Force bool `json:"force,omitempty"`
	// Resolve: how to settle the files in Paths.
	Take string `json:"take,omitempty"`
	// Revert: for a merge commit, the parent (from 1) whose side is kept.
	Parent int `json:"parent,omitempty"`
	// Reset: ResetSoft, ResetMixed or ResetHard.
	Mode string `json:"mode,omitempty"`
	// Push: replace GitHub's branch, but only if it is at this commit
	// (git push --force-with-lease); "" never replaces.
	Lease string `json:"lease,omitempty"`
	// Diff: the staged changes instead of the working tree's, or the
	// working tree against Rev, and the paths to limit it to (none is all).
	Staged bool `json:"staged,omitempty"`
	// Diff: the working tree against the last commit, whatever is staged,
	// with the content of new files; without a commit every file is new.
	All   bool     `json:"all,omitempty"`
	Paths []string `json:"paths,omitempty"`
	// Commit: the message; Paths are exactly the files it records.
	Message string `json:"message,omitempty"`
	// Commit: the name and email to record when the repository sets
	// none (the user's own, from the host's global Git configuration).
	Identity *Identity `json:"identity,omitempty"`
	// Rebase: every commit after Rev on the current branch, each once,
	// in the order wanted (oldest first).
	Steps []Step `json:"steps,omitempty"`
	// Forget-kept: the kept commits to stop keeping, each by its ref and
	// the commit it must still point at.
	Forget []KeptCommit `json:"forget,omitempty"`
}

// Identity is who a commit is recorded as.
type Identity struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Valid says whether git can record id as it is.
func (id *Identity) Valid() bool {
	ok := func(s string) bool {
		if s == "" || len(s) > 256 || !utf8.ValidString(s) || strings.ContainsAny(s, "<>") {
			return false
		}
		for _, r := range s {
			if r < 0x20 || r == 0x7f {
				return false
			}
		}
		return true
	}
	return ok(id.Name) && ok(id.Email)
}

// Error kinds. The host turns each into plain language (internal/app).
const (
	ErrNotRepository = "not_repository"  // /workspace has no repository
	ErrNoGit         = "no_git"          // git is not installed in the sandbox
	ErrBadRequest    = "bad_request"     // the helper refused the request
	ErrBadRevision   = "bad_revision"    // a revision that does not exist
	ErrGitFailed     = "git_failed"      // git failed; Detail says how
	ErrTooLarge      = "too_large"       // the answer would pass a limit
	ErrNoIdentity    = "no_identity"     // git has no name and email to record
	ErrNothingToSave = "nothing_to_save" // the files have no changes
	ErrConflict      = "conflict"        // unresolved conflicts stop the operation
	ErrRejected      = "rejected"        // GitHub has newer work: get it first
	ErrDiverged      = "diverged"        // both sides have new work: combine them
	ErrLocalChanges  = "local_changes"   // local changes would be overwritten
	ErrNoUpstream    = "no_upstream"     // the branch is not on GitHub
	ErrExists        = "exists"          // a branch with that name exists
	ErrCurrent       = "current_branch"  // the current branch cannot be deleted
	ErrUnmerged      = "unmerged"        // only this branch has some commits; Detail is how many
	ErrIsMerge       = "is_merge"        // reverting a merge commit needs a parent; Detail is how many it has
	ErrIgnored       = "ignored"         // a file Git ignores is not discarded (no snapshot holds it); Detail is the path
	ErrInTheWay      = "in_the_way"      // Managed Mode: files that Git does not keep are where it would write; Detail names them
	ErrInUse         = "in_use"          // Managed Mode: another program has files open that Git would replace; Detail names them
	ErrLeftOver      = "left_over"       // Managed Mode: it is done, but for files that another program held open; Detail names them
	ErrProtected     = "protected"       // GitHub protects the branch and refused the upload
)

// Error is a failed operation.
type Error struct {
	Kind   string `json:"kind"`
	Detail string `json:"detail,omitempty"`
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Kind
	}
	return e.Kind + ": " + e.Detail
}

// Result is the answer to one Request. Exactly one of Error and the
// field named by the op is set.
type Result struct {
	Version  int       `json:"version"`
	Error    *Error    `json:"error,omitempty"`
	Status   *Status   `json:"status,omitempty"`
	Log      *Log      `json:"log,omitempty"`
	Branches *Branches `json:"branches,omitempty"`
	Diff     *Diff     `json:"diff,omitempty"`
	Commit   *Saved    `json:"commit,omitempty"`
	Moved    *Moved    `json:"moved,omitempty"`
	Combined *Combined `json:"combined,omitempty"`
	Conflict *Conflict `json:"conflict,omitempty"`
	Kept     *Kept     `json:"kept,omitempty"`
}

// Combined is the outcome of a merge: New is the new commit, or "" when
// files conflict and are listed in Conflicts.
type Combined struct {
	Branch    string   `json:"branch"`
	Old       string   `json:"old"`
	New       string   `json:"new,omitempty"`
	Conflicts []string `json:"conflicts,omitempty"`
}

// conflicts is c's conflicted files; none for a nil result.
func (c *Combined) conflicts() []string {
	if c == nil {
		return nil
	}
	return c.Conflicts
}

// Conflict is both sides of one conflicted file. A missing side was
// deleted on that side; a side over MaxVersionBytes is cut and marked.
type Conflict struct {
	Path      string `json:"path"`
	Base      string `json:"base,omitempty"`
	Ours      string `json:"ours,omitempty"`
	Theirs    string `json:"theirs,omitempty"`
	HasBase   bool   `json:"has_base"`
	HasOurs   bool   `json:"has_ours"`
	HasTheirs bool   `json:"has_theirs"`
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated"`
	// Patch turns our version into theirs, when both have the file as
	// text; Cut says that it goes on.
	Patch string `json:"patch,omitempty"`
	Cut   bool   `json:"cut,omitempty"`
	// Settled: it conflicted and is settled. Gone says that it is deleted
	// then, Edited that the file is another by now than what was settled, and
	// Result how it is wherever the versions differed.
	Settled bool         `json:"settled,omitempty"`
	Gone    bool         `json:"gone,omitempty"`
	Edited  bool         `json:"edited,omitempty"`
	Result  []ResultLine `json:"result,omitempty"`
}

// ResultLine is a line of a settled file, and which version it is from: ""
// for one that both have.
type ResultLine struct {
	From string `json:"from,omitempty"`
	Text string `json:"text"`
}

const (
	FromOurs    = "ours"
	FromTheirs  = "theirs"
	FromNeither = "neither"
	FromGap     = "gap" // lines are left out here
)

// MaxResultLines bounds Conflict.Result.
const MaxResultLines = 400

// Moved is a branch that an upload or a get-latest moved; Old equals New
// when there was nothing to do.
type Moved struct {
	Branch string `json:"branch"`
	Old    string `json:"old,omitempty"` // "" for a branch that did not exist
	New    string `json:"new"`
}

// Saved is a new commit.
type Saved struct {
	ID     string `json:"id"`
	Branch string `json:"branch,omitempty"` // "" when not on a branch
}

// Status is the working tree and the checked-out branch.
type Status struct {
	Head     string `json:"head,omitempty"`     // commit id; "" before the first commit
	Branch   string `json:"branch,omitempty"`   // "" when detached
	Upstream string `json:"upstream,omitempty"` // e.g. origin/main
	Missing  bool   `json:"missing,omitempty"`  // GitHub did not have Upstream when last fetched
	Merging  string `json:"merging,omitempty"`  // the commit being combined in, mid-merge
	// Mid-merge: the files that conflicted and are settled, which can be
	// settled in another way until the end.
	Settled   []string `json:"settled,omitempty"`
	Reverting string   `json:"reverting,omitempty"` // the commit being undone, mid-revert
	Copying   string   `json:"copying,omitempty"`   // the commit being copied, mid-cherry-pick
	// Mid-rebase: the branch being rearranged (HEAD is detached until it
	// ends) and the commit being placed when it stopped.
	Rearranging string `json:"rearranging,omitempty"`
	Placing     string `json:"placing,omitempty"`
	Ahead       int    `json:"ahead"`
	Behind      int    `json:"behind"`
	Files       []File `json:"files"`
}

// File kinds.
const (
	KindChanged   = "changed"
	KindRenamed   = "renamed"
	KindConflict  = "conflict"
	KindUntracked = "untracked"
)

// File is one entry of the status. Index and Worktree are git's one-letter
// codes ('.', 'M', 'A', 'D', 'R', 'C', 'T', 'U', '?').
type File struct {
	Path     string `json:"path"`
	Orig     string `json:"orig,omitempty"` // a rename's old path
	Kind     string `json:"kind"`
	Index    string `json:"index"`
	Worktree string `json:"worktree"`
}

// Log is a list of commits, newest first.
type Log struct {
	Commits []Commit `json:"commits"`
	More    bool     `json:"more"` // the limit stopped the list
}

// Commit is one commit.
type Commit struct {
	ID      string   `json:"id"`
	Parents []string `json:"parents"`
	Author  string   `json:"author"`
	Email   string   `json:"email"`
	When    int64    `json:"when"` // unix seconds
	Subject string   `json:"subject"`
}

// Branches are the local and remote-tracking branches.
type Branches struct {
	Branches []Branch `json:"branches"`
	// Default is GitHub's main branch, as recorded when the workspace was
	// cloned (origin/HEAD); "" when unknown.
	Default string `json:"default,omitempty"`
}

// Branch is one branch.
type Branch struct {
	Name     string `json:"name"` // main, or origin/main for a remote one
	Remote   bool   `json:"remote"`
	Head     string `json:"head"`
	Current  bool   `json:"current"`
	Upstream string `json:"upstream,omitempty"`
	Ahead    int    `json:"ahead"`
	Behind   int    `json:"behind"`
	Gone     bool   `json:"gone"` // the upstream no longer exists
}

// Diff is a change summary and its patch.
type Diff struct {
	Files     []DiffFile `json:"files"`
	Patch     string     `json:"patch"`
	Truncated bool       `json:"truncated"` // the patch was cut at MaxPatchBytes
}

// DiffFile is one changed file. Binary files have no line counts.
type DiffFile struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
	Binary  bool   `json:"binary"`
	// Large: a new file too large to compare; nothing of it is in Patch.
	Large bool `json:"large,omitempty"`
}

var (
	idRE  = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	codes = ".MADRCTU?"
)

// ValidID says whether s is a full SHA-1 or SHA-256 object id.
func ValidID(s string) bool { return idRE.MatchString(s) }

// ValidRefName says whether s can name a branch or revision in a request
// or a result: what git check-ref-format allows, minus anything that
// could be read as an option, and at most MaxTextBytes.
func ValidRefName(s string) bool {
	if s == "" || len(s) > MaxTextBytes || !utf8.ValidString(s) || s[0] == '-' || s == "@" {
		return false
	}
	if strings.HasPrefix(s, "/") || strings.HasSuffix(s, "/") || strings.HasSuffix(s, ".") ||
		strings.HasSuffix(s, ".lock") || strings.Contains(s, "..") || strings.Contains(s, "//") ||
		strings.Contains(s, "@{") {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(" ~^:?*[\\", r) {
			return false
		}
	}
	for _, part := range strings.Split(s, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

// revSuffixRE matches trailing ~N and ^N steps.
var revSuffixRE = regexp.MustCompile(`([~^][0-9]{0,4})+$`)

// ValidRev says whether s is a revision a request may name: HEAD, an id
// or a ref name, optionally followed by ~N and ^N steps.
func ValidRev(s string) bool {
	base := revSuffixRE.ReplaceAllString(s, "")
	return base == "HEAD" || ValidID(base) || ValidRefName(base)
}

// ValidPath says whether p can name a file of the workspace in a request
// or a result: relative, clean, not an option, no NUL, at most
// MaxPathBytes.
func ValidPath(p string) bool {
	if p == "" || len(p) > MaxPathBytes || strings.IndexByte(p, 0) >= 0 ||
		strings.HasPrefix(p, "/") || strings.HasPrefix(p, "-") {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return false // git never names a file so
		}
	}
	return true
}

func validText(s string) bool { return len(s) <= MaxTextBytes && strings.IndexByte(s, 0) < 0 }

// Check validates a request; the helper refuses one that fails it.
func (r *Request) Check() error {
	if r.Version != Version {
		return fmt.Errorf("protocol version %d, want %d", r.Version, Version)
	}
	if r.Since != "" && (r.Op != OpLog && r.Op != OpDiff || !ValidRev(r.Since)) {
		return errors.New("since is a revision, for log and diff")
	}
	if r.All && (r.Op != OpDiff || r.Staged || r.Rev != "" || r.Since != "") {
		return errors.New("all is for diff, without a revision")
	}
	if r.Branch != "" && r.Op != OpPush && r.Op != OpPull && r.Op != OpSwitch && r.Op != OpDeleteBranch {
		return errors.New("branch is for push, pull, switch and delete-branch")
	}
	if r.Create && r.Op != OpSwitch || r.Force && r.Op != OpDeleteBranch || r.Take != "" && r.Op != OpResolve {
		return errors.New("create is for switch, force for delete-branch, take for resolve")
	}
	if r.Parent != 0 && r.Op != OpRevert && r.Op != OpCopy || r.Mode != "" && r.Op != OpReset {
		return errors.New("parent is for revert and cherry-pick, mode for reset")
	}
	if len(r.Steps) > 0 && r.Op != OpRebase {
		return errors.New("steps are for rebase")
	}
	if len(r.Forget) > 0 && r.Op != OpForgetKept {
		return errors.New("forget is for forget-kept")
	}
	if r.Lease != "" && (r.Op != OpPush || !ValidID(r.Lease)) {
		return errors.New("a lease is a commit id, for push")
	}
	if r.Identity != nil && !r.Identity.Valid() {
		return errors.New("the identity is not a valid name and email")
	}
	switch r.Op {
	case OpMerge, OpFinish, OpAbort:
		if r.Branch != "" || r.Limit != 0 || r.Staged || len(r.Paths) > 0 || r.Message != "" && r.Op != OpMerge || !validText(r.Message) {
			return fmt.Errorf("%s takes no arguments but a revision, a message and an identity", r.Op)
		}
		if (r.Op == OpMerge) != (r.Rev != "") || (r.Rev != "" && !ValidRev(r.Rev)) {
			return errors.New("merge takes a revision")
		}
		if r.Op == OpAbort && r.Identity != nil {
			return errors.New("abort-merge takes no identity")
		}
	case OpBringBack:
		if !ValidID(r.Rev) || r.Branch != "" || r.Limit != 0 || r.Staged || len(r.Paths) > 0 || r.Message != "" || r.Identity != nil {
			return errors.New("bring-back takes the id of a backup")
		}
	case OpRevert, OpReset, OpCopy:
		if !ValidRev(r.Rev) || r.Branch != "" || r.Limit != 0 || r.Staged || len(r.Paths) > 0 || r.Message != "" && r.Op != OpRevert || !validText(r.Message) {
			return fmt.Errorf("%s takes a revision, and revert a message", r.Op)
		}
		if r.Parent < 0 || r.Parent > 64 {
			return errors.New("the parent is out of range")
		}
		if r.Op == OpReset && (r.Identity != nil || r.Mode != ResetSoft && r.Mode != ResetMixed && r.Mode != ResetHard && r.Mode != ResetKeep) {
			return errors.New("reset takes a revision and soft, mixed, hard or keep")
		}
	case OpRebase:
		if !ValidRev(r.Rev) || r.Limit != 0 || r.Staged || len(r.Paths) > 0 || r.Message != "" {
			return errors.New("rebase takes a revision and steps")
		}
		if err := checkSteps(r.Steps); err != nil {
			return err
		}
	case OpDiscard:
		if r.Branch != "" || r.Rev != "" || r.Limit != 0 || r.Staged || r.Message != "" || r.Identity != nil {
			return errors.New("discard takes paths")
		}
		if len(r.Paths) == 0 || len(r.Paths) > MaxFiles {
			return errors.New("discard takes at least one path")
		}
		for _, p := range r.Paths {
			if !ValidPath(p) {
				return errors.New("a path is not valid")
			}
		}
	case OpConflict, OpResolve:
		if r.Branch != "" || r.Rev != "" || r.Limit != 0 || r.Staged || r.Message != "" || r.Identity != nil {
			return fmt.Errorf("%s takes paths", r.Op)
		}
		if len(r.Paths) == 0 || len(r.Paths) > MaxFiles || (r.Op == OpConflict && len(r.Paths) != 1) {
			return fmt.Errorf("%s takes one path, resolve at least one", r.Op)
		}
		for _, p := range r.Paths {
			if !ValidPath(p) {
				return errors.New("a path is not valid")
			}
		}
		if r.Op == OpResolve && r.Take != TakeOurs && r.Take != TakeTheirs && r.Take != TakeEdited && r.Take != TakeBoth {
			return errors.New("resolve takes ours, theirs, both or edited")
		}
	case OpSwitch, OpDeleteBranch:
		if !ValidRefName(r.Branch) || r.Limit != 0 || r.Staged || len(r.Paths) > 0 || r.Message != "" || r.Identity != nil {
			return fmt.Errorf("%s takes a branch", r.Op)
		}
		if r.Rev != "" && (!r.Create || !ValidRev(r.Rev)) {
			return errors.New("a start revision is only for creating a branch")
		}
	case OpPush, OpPull:
		if !ValidRefName(r.Branch) || r.Rev != "" || r.Limit != 0 || r.Staged || len(r.Paths) > 0 || r.Message != "" || r.Identity != nil {
			return fmt.Errorf("%s takes a branch", r.Op)
		}
	case OpForgetKept:
		if r.Rev != "" || r.Branch != "" || r.Limit != 0 || r.Staged || len(r.Paths) > 0 || r.Message != "" || r.Identity != nil {
			return errors.New("forget-kept takes only the kept commits")
		}
		if len(r.Forget) == 0 || len(r.Forget) > MaxKept {
			return fmt.Errorf("forget-kept takes 1 to %d kept commits", MaxKept)
		}
		seen := map[string]bool{}
		for _, k := range r.Forget {
			_, _, id, ok := ParseKeptRef(k.Ref)
			if !ok || k.ID != id || seen[k.Ref] || k.Time != 0 || k.Subject != "" || k.Only != 0 {
				return errors.New("forget-kept names each kept commit once, by its ref and id")
			}
			seen[k.Ref] = true
		}
	case OpStatus, OpBranches, OpFetch, OpKept:
		if r.Rev != "" || r.Limit != 0 || r.Staged || len(r.Paths) > 0 || r.Message != "" || r.Identity != nil {
			return fmt.Errorf("%s takes no arguments", r.Op)
		}
	case OpLog:
		if r.Rev != "" && !ValidRev(r.Rev) {
			return errors.New("not a revision")
		}
		if r.Limit < 1 || r.Limit > MaxCommits {
			return fmt.Errorf("the limit must be 1 to %d", MaxCommits)
		}
		if r.Staged || len(r.Paths) > 0 || r.Message != "" || r.Identity != nil {
			return errors.New("log takes a revision and a limit")
		}
	case OpAmend:
		if r.Rev != "" || r.Branch != "" || r.Limit != 0 || r.Staged {
			return errors.New("amend takes a message, paths and an identity")
		}
		if r.Message == "" && len(r.Paths) == 0 {
			return errors.New("amend needs a new message or paths to add")
		}
		if r.Message != "" && !validMessage(r.Message) {
			return errors.New("the message is empty, too long or not text")
		}
		if len(r.Paths) > MaxFiles {
			return errors.New("too many paths")
		}
		for _, p := range r.Paths {
			if !ValidPath(p) {
				return errors.New("a path is not valid")
			}
		}
	case OpDiff, OpCommit:
		if r.Op == OpDiff && (r.Limit != 0 || r.Message != "" || r.Identity != nil || (r.Rev != "" && (r.Staged || !ValidRev(r.Rev)))) {
			return errors.New("diff takes paths, and staged or a revision")
		}
		if r.Since != "" && (r.Rev == "" || r.Staged) {
			return errors.New("since needs a revision")
		}
		if r.Op == OpCommit {
			if r.Rev != "" || r.Limit != 0 || r.Staged || len(r.Paths) == 0 {
				return errors.New("commit takes a message and at least one path")
			}
			if !validMessage(r.Message) {
				return errors.New("the message is empty, too long or not text")
			}
			if r.Identity != nil && !r.Identity.Valid() {
				return errors.New("the identity is not a valid name and email")
			}
		}
		if len(r.Paths) > MaxFiles {
			return errors.New("too many paths")
		}
		for _, p := range r.Paths {
			if !ValidPath(p) {
				return errors.New("a path is not valid")
			}
		}
	default:
		return fmt.Errorf("unknown op %q", r.Op)
	}
	return nil
}

// checkSteps checks a rearrangement on its own: each commit once, known
// actions, and nothing folded into a commit that is not there.
func checkSteps(steps []Step) error {
	if len(steps) == 0 || len(steps) > MaxSteps {
		return errors.New("rebase takes between one and MaxSteps steps")
	}
	seen := map[string]bool{}
	kept := false
	for _, st := range steps {
		if !ValidID(st.ID) || seen[st.ID] {
			return errors.New("each step names a different commit by its id")
		}
		seen[st.ID] = true
		switch st.Action {
		case StepPick:
			kept = true
		case StepDrop:
		case StepSquash, StepFixup:
			if !kept {
				return errors.New("a commit can only be folded into one kept before it")
			}
		default:
			return fmt.Errorf("unknown step %q", st.Action)
		}
	}
	return nil
}

// ParseRequest reads and checks one request.
func ParseRequest(rd io.Reader) (*Request, error) {
	b, err := io.ReadAll(io.LimitReader(rd, MaxRequestBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxRequestBytes {
		return nil, errors.New("the request is too large")
	}
	var r Request
	if err := decodeStrict(b, &r); err != nil {
		return nil, err
	}
	return &r, r.Check()
}

func decodeStrict(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return errors.New("trailing data")
	}
	return nil
}

// ErrMalformed wraps every reason a result is refused.
var ErrMalformed = errors.New("the Git helper's answer was refused")

// ParseResult reads the helper's answer to req and refuses anything that
// is not a well-formed answer to that op. A valid answer that reports a
// failure is returned as *Error.
func ParseResult(req *Request, b []byte) (*Result, error) {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: %s", ErrMalformed, fmt.Sprintf(format, a...))
	}
	if len(b) > MaxResultBytes {
		return nil, bad("larger than %d bytes", MaxResultBytes)
	}
	var r Result
	if err := decodeStrict(b, &r); err != nil {
		return nil, bad("%v", err)
	}
	if r.Version != Version {
		return nil, bad("protocol version %d", r.Version)
	}
	set := 0
	for _, p := range []bool{r.Status != nil, r.Log != nil, r.Branches != nil, r.Diff != nil, r.Commit != nil, r.Moved != nil, r.Combined != nil, r.Conflict != nil, r.Kept != nil} {
		if p {
			set++
		}
	}
	if r.Error != nil {
		if set != 0 {
			return nil, bad("an error with a result")
		}
		switch r.Error.Kind {
		case ErrNotRepository, ErrNoGit, ErrBadRequest, ErrBadRevision, ErrGitFailed, ErrTooLarge,
			ErrNoIdentity, ErrNothingToSave, ErrConflict, ErrRejected, ErrDiverged, ErrLocalChanges, ErrNoUpstream,
			ErrExists, ErrCurrent, ErrUnmerged, ErrIsMerge, ErrIgnored, ErrInTheWay, ErrInUse, ErrLeftOver, ErrProtected:
		default:
			return nil, bad("unknown error kind")
		}
		if len(r.Error.Detail) > MaxDetailBytes {
			return nil, bad("error detail too long")
		}
		return &r, r.Error
	}
	if set != 1 {
		return nil, bad("%d results", set)
	}
	var err error
	switch req.Op {
	case OpStatus:
		err = checkStatus(r.Status)
	case OpLog:
		err = checkLog(r.Log, req.Limit)
	case OpBranches, OpFetch:
		err = checkBranches(r.Branches)
	case OpPush, OpPull, OpSwitch:
		m := r.Moved
		if m == nil || m.Branch != req.Branch || !ValidID(m.New) || (m.Old != "" && !ValidID(m.Old)) {
			err = errors.New("bad moved branch")
		} else if req.Lease != "" && m.Old != req.Lease {
			err = errors.New("a replacing upload moved the branch from another commit")
		}
	case OpAmend:
		m := r.Moved
		if m == nil || !ValidRefName(m.Branch) || !ValidID(m.Old) || !ValidID(m.New) || m.Old == m.New {
			err = errors.New("bad amended commit")
		}
	case OpDeleteBranch:
		// The branch is gone: New is empty and Old is the kept commit.
		m := r.Moved
		if m == nil || m.Branch != req.Branch || m.New != "" || !ValidID(m.Old) {
			err = errors.New("bad deleted branch")
		}
	case OpDiff:
		err = checkDiff(r.Diff)
	case OpCommit, OpFinish, OpAbort:
		if r.Commit == nil || !ValidID(r.Commit.ID) || (r.Commit.Branch != "" && !ValidRefName(r.Commit.Branch)) {
			err = errors.New("bad commit result")
		}
	case OpResolve, OpDiscard:
		err = checkStatus(r.Status)
	case OpReset:
		m := r.Moved
		if m == nil || !ValidRefName(m.Branch) || !ValidID(m.Old) || !ValidID(m.New) {
			err = errors.New("bad reset")
		}
	case OpBringBack:
		// Before the first checkpoint there is no commit, old or new.
		m := r.Moved
		if m == nil || !ValidRefName(m.Branch) || (m.Old != "" && !ValidID(m.Old)) || (m.New != "" && !ValidID(m.New)) {
			err = errors.New("bad moved branch")
		}
	case OpMerge, OpRevert, OpCopy, OpRebase:
		c := r.Combined
		switch {
		case c == nil || !ValidRefName(c.Branch) || !ValidID(c.Old) || len(c.Conflicts) > MaxFiles:
			err = errors.New("bad merge result")
		case (c.New == "") == (len(c.Conflicts) == 0) || (c.New != "" && !ValidID(c.New)) || (req.Op == OpRebase && c.New == c.Old):
			err = errors.New("a merge result needs a commit or conflicts")
		}
		for _, p := range r.Combined.conflicts() {
			if err == nil && !ValidPath(p) {
				err = errors.New("bad conflicted path")
			}
		}
	case OpKept:
		err = checkKept(r.Kept, nil)
	case OpForgetKept:
		err = checkKept(r.Kept, req.Forget)
	case OpConflict:
		c := r.Conflict
		if c == nil || c.Path != req.Paths[0] || len(c.Base) > MaxVersionBytes || len(c.Ours) > MaxVersionBytes || len(c.Theirs) > MaxVersionBytes ||
			(!c.HasBase && c.Base != "") || (!c.HasOurs && c.Ours != "") || (!c.HasTheirs && c.Theirs != "") || (c.Binary && c.Base+c.Ours+c.Theirs != "") ||
			len(c.Patch) > MaxConflictPatch || len(c.Result) > MaxResultLines || len(c.Result) > 0 && (!c.Settled || c.Gone || c.Binary) || (c.Patch != "" && (c.Binary || !c.HasOurs || !c.HasTheirs)) {
			err = errors.New("bad conflict")
		}
	default:
		err = errors.New("unknown op")
	}
	if err != nil {
		return nil, bad("%v", err)
	}
	return &r, nil
}

// checkKept checks a list of kept commits; for forget-kept, it must be
// exactly the ones asked for, in order.
func checkKept(k *Kept, asked []KeptCommit) error {
	if k == nil || len(k.Commits) > MaxKept {
		return errors.New("bad kept list")
	}
	if asked != nil && (k.More || len(k.Commits) != len(asked)) {
		return errors.New("forgot other kept commits than asked")
	}
	seen := map[string]bool{}
	for i, c := range k.Commits {
		if _, _, _, ok := ParseKeptRef(c.Ref); !ok || !ValidID(c.ID) || seen[c.Ref] || c.Time < 0 || c.Only < 0 ||
			len(c.Subject) > MaxTextBytes || !utf8.ValidString(c.Subject) {
			return errors.New("bad kept commit")
		}
		seen[c.Ref] = true
		if asked != nil && (c.Ref != asked[i].Ref || c.ID != asked[i].ID) {
			return errors.New("forgot other kept commits than asked")
		}
	}
	return nil
}

func checkCode(c string) bool { return len(c) == 1 && strings.Contains(codes, c) }

func checkStatus(s *Status) error {
	if s == nil {
		return errors.New("no status")
	}
	if s.Head != "" && !ValidID(s.Head) {
		return errors.New("bad head")
	}
	if s.Branch != "" && !ValidRefName(s.Branch) {
		return errors.New("bad branch name")
	}
	if s.Upstream != "" && !ValidRefName(s.Upstream) {
		return errors.New("bad upstream name")
	}
	if s.Merging != "" && !ValidID(s.Merging) || s.Reverting != "" && !ValidID(s.Reverting) || s.Copying != "" && !ValidID(s.Copying) {
		return errors.New("bad merge, revert or cherry-pick head")
	}
	if s.Rearranging != "" && !ValidRefName(s.Rearranging) || s.Placing != "" && (s.Rearranging == "" || !ValidID(s.Placing)) {
		return errors.New("bad rebase state")
	}
	if s.Ahead < 0 || s.Behind < 0 || ((s.Upstream == "" || s.Missing) && (s.Ahead != 0 || s.Behind != 0)) || s.Missing && s.Upstream == "" {
		return errors.New("bad ahead/behind")
	}
	if len(s.Files) > MaxFiles {
		return errors.New("too many files")
	}
	for _, f := range s.Files {
		if !ValidPath(f.Path) || (f.Orig != "" && !ValidPath(f.Orig)) {
			return errors.New("bad path")
		}
		if !checkCode(f.Index) || !checkCode(f.Worktree) {
			return errors.New("bad status code")
		}
		switch f.Kind {
		case KindChanged, KindConflict, KindUntracked:
			if f.Orig != "" {
				return errors.New("an old path on a file that was not renamed")
			}
		case KindRenamed:
			if f.Orig == "" {
				return errors.New("a rename without its old path")
			}
		default:
			return errors.New("bad file kind")
		}
	}
	return nil
}

func checkLog(l *Log, limit int) error {
	if l == nil {
		return errors.New("no log")
	}
	if len(l.Commits) > limit {
		return errors.New("more commits than asked for")
	}
	for _, c := range l.Commits {
		if !ValidID(c.ID) || len(c.Parents) > 64 {
			return errors.New("bad commit")
		}
		for _, p := range c.Parents {
			if !ValidID(p) {
				return errors.New("bad parent")
			}
		}
		if !validText(c.Author) || !validText(c.Email) || !validText(c.Subject) || c.When < 0 {
			return errors.New("bad commit fields")
		}
	}
	return nil
}

func checkBranches(b *Branches) error {
	if b == nil {
		return errors.New("no branches")
	}
	if len(b.Branches) > MaxBranches {
		return errors.New("too many branches")
	}
	current := 0
	for _, br := range b.Branches {
		if !ValidRefName(br.Name) || !ValidID(br.Head) {
			return errors.New("bad branch")
		}
		if br.Upstream != "" && !ValidRefName(br.Upstream) {
			return errors.New("bad upstream")
		}
		if br.Ahead < 0 || br.Behind < 0 {
			return errors.New("bad ahead/behind")
		}
		if br.Remote && (br.Current || br.Upstream != "" || br.Gone) {
			return errors.New("a remote branch with local fields")
		}
		if br.Current {
			current++
		}
	}
	if current > 1 {
		return errors.New("more than one current branch")
	}
	if b.Default != "" && !ValidRefName(b.Default) {
		return errors.New("bad default branch")
	}
	return nil
}

func checkDiff(d *Diff) error {
	if d == nil {
		return errors.New("no diff")
	}
	if len(d.Files) > MaxFiles || len(d.Patch) > MaxPatchBytes {
		return errors.New("diff too large")
	}
	for _, f := range d.Files {
		if !ValidPath(f.Path) || f.Added < 0 || f.Deleted < 0 || (f.Binary && (f.Added != 0 || f.Deleted != 0)) {
			return errors.New("bad diff entry")
		}
	}
	return nil
}
