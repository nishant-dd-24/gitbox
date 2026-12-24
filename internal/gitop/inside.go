package gitop

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nishant-dd-24/gitbox/internal/fdguard"
	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// gitConfig keeps git from running commands the repository configures
// while Gitbox reads it, and from paging, colouring or quoting output.
// The helper runs inside the sandbox, so this is about predictable
// output, not isolation.
var gitConfig = []string{
	"-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false",
	"-c", "safe.directory=*", "-c", "core.quotePath=false",
	"-c", "color.ui=false", "-c", "core.pager=cat",
	"-c", "diff.external=", "-c", "log.showSignature=false",
}

// Main is `gitbox __gitop`, run inside a sandbox at /workspace: one
// request on standard input, one result on standard output. It exits 0
// whenever it wrote a result, failed operations included.
//
// The one optional argument is the session broker's URL for the
// repository, given only to network operations. `--transfer URL` runs
// the request in a transfer repository instead (RunTransfer).
func Main(args []string) int {
	remote, transfer, native := "", false, false
	dir := "/workspace"
	switch {
	case len(args) == 2 && args[0] == "--native":
		// Trusted Mode's local steps (D-072): the native repository, as
		// the user's own Git, never with a remote. Descriptors the
		// supervisor inherited are not passed on to git.
		if !filepath.IsAbs(args[1]) || filepath.Clean(args[1]) != args[1] {
			fmt.Fprintln(os.Stderr, "gitbox __gitop: --native takes a clean absolute path")
			return 125
		}
		if err := fdguard.CloseOnExecAbove(2); err != nil {
			fmt.Fprintln(os.Stderr, "gitbox __gitop:", err)
			return 125
		}
		dir, native = args[1], true
	case len(args) == 3 && args[0] == "--managed":
		for _, p := range args[1:] {
			if !filepath.IsAbs(p) || filepath.Clean(p) != p {
				fmt.Fprintln(os.Stderr, "gitbox __gitop: --managed takes two clean absolute paths")
				return 125
			}
		}
		return answer(RunManaged(args[1], args[2], os.Stdin))
	case len(args) == 1 && RemoteOK(args[0]):
		remote = args[0]
	case len(args) == 2 && args[0] == "--transfer" && RemoteOK(args[1]):
		remote, transfer = args[1], true
	case len(args) != 0:
		fmt.Fprintln(os.Stderr, "gitbox __gitop: the only arguments are [--transfer] and the broker's URL, --native and a path, or --managed and two paths")
		return 125
	}
	var res *Result
	switch {
	case transfer:
		res = RunTransfer(dir, remote, os.Stdin)
	case native:
		res = RunNative(dir, os.Stdin)
	default:
		res = Run(dir, remote, os.Stdin)
	}
	return answer(res)
}

// answer writes the result to standard output.
func answer(res *Result) int {
	w := bufio.NewWriter(os.Stdout)
	if err := json.NewEncoder(w).Encode(res); err != nil {
		return 125
	}
	if err := w.Flush(); err != nil {
		return 125
	}
	return 0
}

// Run reads one request and carries it out in the repository at dir.
// remote is where network operations fetch from and push to; "" refuses
// them.
func Run(dir, remote string, in io.Reader) *Result {
	return run(func() (*gitRunner, *Result) { return open(dir) }, remote, false, in)
}

// RunNative is Run for Trusted Mode's native repository (D-072). Fetch
// and upload are refused: they happen in a transfer repository. Get
// latest is only its local half, a fast-forward to the remote-tracking
// branch that the network step brought back.
func RunNative(dir string, in io.Reader) *Result {
	return run(func() (*gitRunner, *Result) { return open(dir) }, "", true, in)
}

// run carries out the request in the repository that open opens. local
// is whether network operations happen elsewhere and only their local
// half here.
func run(open func() (*gitRunner, *Result), remote string, local bool, in io.Reader) *Result {
	req, err := ParseRequest(in)
	if err != nil {
		return fail(ErrBadRequest, err.Error())
	}
	if Network(req.Op) && remote == "" && !(local && req.Op == OpPull) {
		return fail(ErrBadRequest, req.Op+" needs the broker")
	}
	g, res := open()
	if res != nil {
		return res
	}
	r := &Result{Version: Version}
	var oerr *Error
	switch req.Op {
	case OpStatus:
		r.Status, oerr = g.status()
	case OpLog:
		r.Log, oerr = g.log(req.Rev, req.Since, req.Limit)
	case OpBranches:
		r.Branches, oerr = g.branches()
	case OpDiff:
		if req.All {
			r.Diff, oerr = g.diffAll(req.Paths)
		} else {
			r.Diff, oerr = g.diff(req.Staged, req.Since, req.Rev, req.Paths)
		}
	case OpCommit:
		r.Commit, oerr = g.commit(req.Message, req.Paths, req.Identity)
	case OpFetch:
		r.Branches, oerr = g.fetch(remote)
	case OpPush:
		r.Moved, oerr = g.push(remote, req.Branch, req.Lease)
	case OpPull:
		r.Moved, oerr = g.pull(remote, req.Branch)
	case OpSwitch:
		r.Moved, oerr = g.switchTo(req.Branch, req.Rev, req.Create)
	case OpDeleteBranch:
		r.Moved, oerr = g.deleteBranch(req.Branch, req.Force)
	case OpMerge:
		r.Combined, oerr = g.merge(req.Rev, req.Message, req.Identity)
	case OpConflict:
		r.Conflict, oerr = g.conflict(req.Paths[0])
	case OpResolve:
		r.Status, oerr = g.resolve(req.Paths, req.Take)
	case OpFinish:
		r.Commit, oerr = g.finish(req.Identity)
	case OpAbort:
		r.Commit, oerr = g.abort()
	case OpDiscard:
		r.Status, oerr = g.discard(req.Paths)
	case OpRevert:
		r.Combined, oerr = g.apply("revert", req.Rev, req.Message, req.Parent, req.Identity)
	case OpCopy:
		r.Combined, oerr = g.apply("cherry-pick", req.Rev, "", req.Parent, req.Identity)
	case OpReset:
		r.Moved, oerr = g.reset(req.Rev, req.Mode)
	case OpAmend:
		r.Moved, oerr = g.amend(req.Message, req.Paths, req.Identity)
	case OpRebase:
		r.Combined, oerr = g.rebase(req.Rev, req.Steps, req.Identity)
	case OpBringBack:
		r.Moved, oerr = g.bringBack(req.Rev)
	case OpKept:
		r.Kept, oerr = g.kept()
	case OpForgetKept:
		r.Kept, oerr = g.forgetKept(req.Forget)
	}
	if oerr != nil {
		return &Result{Version: Version, Error: oerr}
	}
	return r
}

// cut keeps a detail within MaxDetailBytes, on a UTF-8 boundary.
func cut(detail string) string {
	if len(detail) <= MaxDetailBytes {
		return detail
	}
	detail = detail[:MaxDetailBytes]
	for len(detail) > 0 && !utf8.ValidString(detail) {
		detail = detail[:len(detail)-1]
	}
	return detail
}

func fail(kind, detail string) *Result {
	detail = cut(detail)
	return &Result{Version: Version, Error: &Error{Kind: kind, Detail: detail}}
}

type gitRunner struct {
	bin, dir string
	gitDir   string   // the repository's metadata
	base     []string // environment that every command gets
	env      []string // more environment for the next commands
	cfg      []string // more -c settings, after gitConfig
	// clean: Managed Mode. Commands get none of the caller's GIT_*
	// variables, and Gitbox looks at each file before Git changes it.
	clean bool
}

func open(dir string) (*gitRunner, *Result) {
	fi, err := os.Lstat(filepath.Join(dir, ".git"))
	if err != nil || !fi.IsDir() {
		// A .git file names a repository elsewhere: not followed.
		return nil, fail(ErrNotRepository, "")
	}
	bin, err := exec.LookPath("git")
	if err != nil {
		return nil, fail(ErrNoGit, "")
	}
	return &gitRunner{bin: bin, dir: dir, gitDir: filepath.Join(dir, ".git")}, nil
}

// errTooLarge is returned by run when the output passed its limit.
var errTooLarge = errors.New("output too large")

// run runs git and returns at most max bytes of its output.
func (g *gitRunner) run(max int, args ...string) ([]byte, *Error) {
	out, truncated, err := g.runCut(max, args...)
	if err != nil {
		return nil, err
	}
	if truncated {
		return nil, &Error{Kind: ErrTooLarge, Detail: "git " + opName(args)}
	}
	return out, nil
}

// runCut runs git and keeps the first max bytes of its output, saying
// whether there was more.
func (g *gitRunner) runCut(max int, args ...string) ([]byte, bool, *Error) {
	out, over, err := g.runAll(max, args...)
	if err != nil {
		return nil, false, err
	}
	return out, over, nil
}

// runAll is runCut that also returns the output of a failed command.
func (g *gitRunner) runAll(max int, args ...string) ([]byte, bool, *Error) {
	pre := append(append(append([]string(nil), gitConfig...), g.cfg...), "-C", g.dir)
	c := exec.Command(g.bin, append(pre, args...)...)
	env := os.Environ()
	if g.clean {
		env = env[:0:0]
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "GIT_") {
				env = append(env, kv)
			}
		}
	}
	c.Env = append(env, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "GIT_PAGER=cat",
		// A path is a name, never pathspec magic such as ":(glob)" or ":!".
		"GIT_LITERAL_PATHSPECS=1", "GIT_EDITOR=true")
	c.Env = append(append(c.Env, g.base...), g.env...)
	var out bytes.Buffer
	var errb strings.Builder
	lim := &limited{w: &out, n: max}
	c.Stdout, c.Stderr = lim, &limited{w: &errb, n: MaxDetailBytes}
	if err := c.Run(); err != nil {
		detail := strings.TrimSpace(errb.String())
		if detail == "" {
			detail = err.Error()
		}
		return out.Bytes(), lim.over, &Error{Kind: ErrGitFailed, Detail: cut("git " + opName(args) + ": " + detail)}
	}
	return out.Bytes(), lim.over, nil
}

// opName is the git command in args, past any -c settings.
func opName(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" {
			i++
			continue
		}
		return args[i]
	}
	return "?"
}

// limited keeps the first n bytes written and drops the rest, so git is
// never blocked by a full pipe.
type limited struct {
	w    io.Writer
	n    int
	over bool
}

func (l *limited) Write(p []byte) (int, error) {
	k := len(p)
	if len(p) > l.n {
		l.over = true
		p = p[:l.n]
	}
	l.n -= len(p)
	if _, err := l.w.Write(p); err != nil {
		return 0, err
	}
	return k, nil
}

func (g *gitRunner) status() (*Status, *Error) {
	out, err := g.run(MaxResultBytes/2, "status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	s, perr := parseStatus(out)
	if perr != nil {
		return nil, &Error{Kind: ErrGitFailed, Detail: "unexpected git status output: " + perr.Error()}
	}
	if s.Reverting, err = g.revID("REVERT_HEAD"); err != nil {
		return nil, err
	}
	if s.Merging, err = g.revID("MERGE_HEAD"); err != nil {
		return nil, err
	}
	if s.Merging != "" {
		if s.Settled, err = g.settledFiles(); err != nil {
			return nil, err
		}
	}
	if s.Copying, err = g.revID("CHERRY_PICK_HEAD"); err != nil {
		return nil, err
	}
	if on, branch := g.rebasing(); on && ValidRefName(branch) {
		s.Rearranging = branch
		if s.Placing, err = g.revID("REBASE_HEAD"); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func parseStatus(out []byte) (*Status, error) {
	s := &Status{Files: []File{}}
	recs := strings.Split(string(out), "\x00")
	for i := 0; i < len(recs); i++ {
		rec := recs[i]
		if rec == "" {
			continue
		}
		if len(s.Files) >= MaxFiles {
			return nil, errors.New("too many files")
		}
		switch rec[0] {
		case '#':
			f := strings.SplitN(rec, " ", 3)
			if len(f) != 3 {
				return nil, errors.New("bad header")
			}
			switch f[1] {
			case "branch.oid":
				if f[2] != "(initial)" {
					s.Head = f[2]
				}
			case "branch.head":
				if f[2] != "(detached)" {
					s.Branch = f[2]
				}
			case "branch.upstream":
				s.Upstream, s.Missing = f[2], true
			case "branch.ab": // only when there is something to compare with
				s.Missing = false
				if _, err := fmt.Sscanf(f[2], "+%d -%d", &s.Ahead, &s.Behind); err != nil {
					return nil, errors.New("bad ahead/behind")
				}
			}
		case '1', '2', 'u':
			n := map[byte]int{'1': 9, '2': 10, 'u': 11}[rec[0]]
			f := strings.SplitN(rec, " ", n)
			if len(f) != n || len(f[1]) != 2 {
				return nil, errors.New("bad entry")
			}
			file := File{Path: f[n-1], Index: f[1][:1], Worktree: f[1][1:], Kind: KindChanged}
			switch rec[0] {
			case '2':
				i++
				if i >= len(recs) {
					return nil, errors.New("a rename without its old path")
				}
				file.Kind, file.Orig = KindRenamed, recs[i]
			case 'u':
				file.Kind = KindConflict
			}
			s.Files = append(s.Files, file)
		case '?':
			if len(rec) < 3 {
				return nil, errors.New("bad untracked entry")
			}
			s.Files = append(s.Files, File{Path: rec[2:], Kind: KindUntracked, Index: "?", Worktree: "?"})
		default:
			return nil, fmt.Errorf("unknown entry %q", rec[:1])
		}
	}
	if s.Head == "" { // nothing here to compare either
		s.Missing = false
	}
	return s, nil
}

func (g *gitRunner) log(rev, since string, limit int) (*Log, *Error) {
	if rev == "" {
		rev = "HEAD"
	}
	if _, err := g.run(4096, "rev-parse", "--verify", "-q", "--end-of-options", rev+"^{commit}"); err != nil {
		if rev == "HEAD" {
			return &Log{Commits: []Commit{}}, nil // no commit yet
		}
		return nil, &Error{Kind: ErrBadRevision}
	}
	revs := []string{rev}
	if since != "" {
		if _, err := g.run(4096, "rev-parse", "--verify", "-q", "--end-of-options", since+"^{commit}"); err != nil {
			return nil, &Error{Kind: ErrBadRevision}
		}
		revs = append(revs, "^"+since)
	}
	out, err := g.run(MaxResultBytes/2, append(append([]string{"log", "-z", "--no-color", "--max-count=" + strconv.Itoa(limit+1),
		"--format=%H%x00%P%x00%an%x00%ae%x00%at%x00%s", "--end-of-options"}, revs...), "--")...)
	if err != nil {
		return nil, err
	}
	l, perr := parseLog(out, limit)
	if perr != nil {
		return nil, &Error{Kind: ErrGitFailed, Detail: "unexpected git log output: " + perr.Error()}
	}
	return l, nil
}

func parseLog(out []byte, limit int) (*Log, error) {
	l := &Log{Commits: []Commit{}}
	f := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if len(out) == 0 {
		return l, nil
	}
	// Six fields a commit, each ended by a NUL (-z ends records with
	// NUL too; subjects and names cannot hold one).
	if len(f)%6 != 0 {
		return nil, errors.New("bad record")
	}
	for i := 0; i < len(f); i += 6 {
		when, err := strconv.ParseInt(f[i+4], 10, 64)
		if err != nil {
			return nil, errors.New("bad time")
		}
		c := Commit{ID: f[i], Parents: []string{}, Author: cutText(f[i+2]), Email: cutText(f[i+3]), When: when, Subject: cutText(f[i+5])}
		if f[i+1] != "" {
			c.Parents = strings.Split(f[i+1], " ")
		}
		if len(l.Commits) == limit {
			l.More = true
			break
		}
		l.Commits = append(l.Commits, c)
	}
	return l, nil
}

func (g *gitRunner) branches() (*Branches, *Error) {
	out, err := g.run(MaxResultBytes/2, "for-each-ref",
		"--format=%(refname)%00%(objectname)%00%(HEAD)%00%(upstream:short)%00%(upstream:track,nobracket)",
		"refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	b, perr := parseBranches(out)
	if perr != nil {
		return nil, &Error{Kind: ErrGitFailed, Detail: "unexpected git for-each-ref output: " + perr.Error()}
	}
	// origin/HEAD names GitHub's main branch; a missing one is not an error.
	if def, err := g.run(4096, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); err == nil {
		name := strings.TrimPrefix(strings.TrimSpace(string(def)), "refs/remotes/origin/")
		if ValidRefName(name) {
			b.Default = name
		}
	}
	return b, nil
}

func parseBranches(out []byte) (*Branches, error) {
	b := &Branches{Branches: []Branch{}}
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		if len(b.Branches) >= MaxBranches {
			return nil, errors.New("too many branches")
		}
		f := strings.Split(line, "\x00")
		if len(f) != 5 {
			return nil, errors.New("bad record")
		}
		br := Branch{Head: f[1]}
		switch {
		case strings.HasPrefix(f[0], "refs/heads/"):
			br.Name = strings.TrimPrefix(f[0], "refs/heads/")
			br.Current, br.Upstream = f[2] == "*", f[3]
			for _, part := range strings.Split(f[4], ", ") {
				switch {
				case part == "":
				case part == "gone":
					br.Gone = true
				case strings.HasPrefix(part, "ahead "):
					br.Ahead, _ = strconv.Atoi(strings.TrimPrefix(part, "ahead "))
				case strings.HasPrefix(part, "behind "):
					br.Behind, _ = strconv.Atoi(strings.TrimPrefix(part, "behind "))
				default:
					return nil, errors.New("bad tracking")
				}
			}
		case strings.HasPrefix(f[0], "refs/remotes/"):
			br.Name, br.Remote = strings.TrimPrefix(f[0], "refs/remotes/"), true
			if strings.HasSuffix(br.Name, "/HEAD") {
				continue // a symbolic ref naming the remote's default branch
			}
		default:
			return nil, errors.New("unexpected ref")
		}
		b.Branches = append(b.Branches, br)
	}
	return b, nil
}

func (g *gitRunner) diff(staged bool, since, rev string, paths []string) (*Diff, *Error) {
	var revArgs []string
	for _, r := range []string{since, rev} {
		if r == "" {
			continue
		}
		id, err := g.revID(r)
		if err != nil {
			return nil, err
		}
		if id == "" {
			return nil, &Error{Kind: ErrBadRevision}
		}
		revArgs = append(revArgs, id)
	}
	return g.diffArgs(staged, revArgs, paths)
}

// diffArgs compares what revArgs name, commits or trees.
func (g *gitRunner) diffArgs(staged bool, revArgs, paths []string) (*Diff, *Error) {
	args := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames"}
	if staged {
		args = append(args, "--cached")
	}
	if len(revArgs) > 0 {
		revArgs = append([]string{"--end-of-options"}, revArgs...)
	}
	tail := append(revArgs, append([]string{"--"}, paths...)...)
	num, err := g.run(MaxResultBytes/4, append(append(append([]string(nil), args...), "--numstat", "-z"), tail...)...)
	if err != nil {
		return nil, err
	}
	d := &Diff{Files: []DiffFile{}}
	for _, rec := range strings.Split(string(num), "\x00") {
		if rec == "" {
			continue
		}
		f := strings.SplitN(rec, "\t", 3)
		if len(f) != 3 {
			return nil, &Error{Kind: ErrGitFailed, Detail: "unexpected git diff --numstat output"}
		}
		df := DiffFile{Path: f[2]}
		if f[0] == "-" && f[1] == "-" {
			df.Binary = true
		} else {
			a, e1 := strconv.Atoi(f[0])
			dl, e2 := strconv.Atoi(f[1])
			if e1 != nil || e2 != nil {
				return nil, &Error{Kind: ErrGitFailed, Detail: "unexpected git diff --numstat output"}
			}
			df.Added, df.Deleted = a, dl
		}
		d.Files = append(d.Files, df)
	}
	patch, truncated, err := g.runCut(MaxPatchBytes, append(args, tail...)...)
	if err != nil {
		return nil, err
	}
	d.Patch, d.Truncated = string(patch), truncated
	return d, nil
}

// emptyTree is the tree without files, which Git knows without having it.
func (g *gitRunner) emptyTree() string {
	if out, err := g.run(64, "rev-parse", "--show-object-format"); err == nil && strings.TrimSpace(string(out)) == "sha256" {
		return "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"
	}
	return "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
}

// diffAll is everything that changed since the last commit: what is staged
// and what is not alike, and new files with their content. Git compares new
// files only when the index names them, so it is given a copy of the index
// that does; the repository itself is not touched, which may be read-only
// here.
func (g *gitRunner) diffAll(paths []string) (*Diff, *Error) {
	base, err := g.revID("HEAD")
	if err != nil {
		return nil, err
	}
	if base == "" {
		base = g.emptyTree()
	}
	out, over, err := g.runCut(MaxResultBytes/4, append([]string{"ls-files", "--others", "--exclude-standard", "-z", "--"}, paths...)...)
	if err != nil {
		return nil, err
	}
	names := strings.Split(string(out), "\x00")
	names = names[:len(names)-1] // what is after the last NUL is nothing, or cut off
	var fresh []string
	var large []DiffFile
	for _, n := range names {
		if strings.HasSuffix(n, "/") || !ValidPath(n) {
			continue // a repository in a folder of its own
		}
		if fi, err := os.Lstat(filepath.Join(g.dir, n)); err != nil {
			continue // gone meanwhile
		} else if fi.Size() > MaxPatchBytes {
			large = append(large, DiffFile{Path: n, Large: true})
			continue
		}
		fresh = append(fresh, n)
	}
	if len(fresh) > 0 {
		tmp, terr := os.MkdirTemp("", "gitbox-diff-")
		if terr != nil {
			return nil, &Error{Kind: ErrGitFailed, Detail: terr.Error()}
		}
		defer os.RemoveAll(tmp)
		index, list := filepath.Join(tmp, "index"), filepath.Join(tmp, "new")
		b, rerr := os.ReadFile(filepath.Join(g.gitDir, "index"))
		if rerr == nil {
			rerr = os.WriteFile(index, b, 0o600)
		} else if os.IsNotExist(rerr) {
			rerr = nil // nothing was ever staged
		}
		if rerr == nil {
			rerr = os.WriteFile(list, []byte(strings.Join(fresh, "\x00")), 0o600)
		}
		if rerr == nil {
			rerr = os.Mkdir(filepath.Join(tmp, "objects"), 0o700)
		}
		if rerr != nil {
			return nil, &Error{Kind: ErrGitFailed, Detail: rerr.Error()}
		}
		was := g.env
		g.env = append(append([]string(nil), was...), "GIT_INDEX_FILE="+index,
			"GIT_OBJECT_DIRECTORY="+filepath.Join(tmp, "objects"),
			"GIT_ALTERNATE_OBJECT_DIRECTORIES="+listed(filepath.Join(g.gitDir, "objects")))
		defer func() { g.env = was }()
		if _, err := g.run(4096, "add", "--intent-to-add", "--pathspec-from-file="+list, "--pathspec-file-nul"); err != nil {
			return nil, err
		}
	}
	d, err := g.diffArgs(false, []string{base}, paths)
	if err != nil {
		return nil, err
	}
	d.Files = append(d.Files, large[:min(len(large), max(0, MaxFiles-len(d.Files)))]...)
	d.Truncated = d.Truncated || over
	return d, nil
}

// listed is a folder as an entry of a list in Git's environment, quoted
// when its name holds what separates the entries.
func listed(dir string) string {
	if !strings.ContainsRune(dir, os.PathListSeparator) {
		return dir
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(dir) + `"`
}

// commit records exactly paths, as they are in the working tree, with
// message. Anything else already staged stays staged and is not
// recorded. Hooks run: they are the project's own and run in the sandbox.
// stage stages each path as it is in the working tree, so commit --only
// can take new files, and deletions whose name is already gone from the
// index (a rename's old path) are recorded too.
func (g *gitRunner) stage(paths []string) *Error {
	var present, gone []string
	for _, p := range paths {
		if _, err := os.Lstat(filepath.Join(g.dir, p)); err == nil {
			present = append(present, p)
		} else {
			gone = append(gone, p)
		}
	}
	if len(present) > 0 {
		if _, err := g.run(4096, append([]string{"add", "--all", "--"}, present...)...); err != nil {
			return err
		}
	}
	if len(gone) > 0 {
		if _, err := g.run(4096, append([]string{"rm", "--cached", "--quiet", "--ignore-unmatch", "--"}, gone...)...); err != nil {
			return err
		}
	}
	return nil
}

// keepIndex reads the index, and returns what puts it back byte for byte:
// a step that stages files and is then refused leaves nothing behind
// (UX-04). It is no reset, as somebody may have staged files on purpose.
func (g *gitRunner) keepIndex() (func(), *Error) {
	name := filepath.Join(g.gitDir, "index")
	was, err := os.ReadFile(name)
	if err != nil && !os.IsNotExist(err) {
		return nil, &Error{Kind: ErrGitFailed, Detail: "the index cannot be read: " + err.Error()}
	}
	none := err != nil
	return func() {
		// Git's own lock, so that no other Git writes it meanwhile.
		f, err := os.OpenFile(name+".lock", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return
		}
		if none {
			f.Close()
			os.Remove(name)
			os.Remove(name + ".lock")
			return
		}
		_, err = f.Write(was)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Rename(name+".lock", name)
		}
		if err != nil {
			os.Remove(name + ".lock")
		}
	}, nil
}

// named says beforehand whether Git has a name and an email to record.
func (g *gitRunner) named(id []string) *Error {
	for _, who := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		if _, err := g.run(4096, append(append([]string(nil), id...), "var", who)...); err != nil && noIdentity(err.Detail) {
			return &Error{Kind: ErrNoIdentity, Detail: err.Detail}
		}
	}
	return nil
}

// amend rewrites the last commit with a new message, the named files as
// they are now, or both. The commit it replaces is kept first.
func (g *gitRunner) amend(message string, paths []string, id *Identity) (_ *Moved, oerr *Error) {
	if err := g.idle(); err != nil {
		return nil, err
	}
	if c, err := g.conflicts(); err != nil {
		return nil, err
	} else if len(c) > 0 {
		return nil, &Error{Kind: ErrConflict}
	}
	b, err := g.run(4096, "symbolic-ref", "-q", "--short", "HEAD")
	if err != nil {
		return nil, &Error{Kind: ErrBadRequest, Detail: "not on a branch"}
	}
	m := &Moved{Branch: strings.TrimSpace(string(b))}
	if m.Old, err = g.revID("HEAD"); err != nil {
		return nil, err
	}
	if m.Old == "" {
		return nil, &Error{Kind: ErrBadRevision}
	}
	putBack, err := g.keepIndex()
	if err != nil {
		return nil, err
	}
	saved := false
	defer func() {
		if oerr != nil && !saved {
			putBack()
		}
	}()
	if err := g.stage(paths); err != nil {
		return nil, err
	}
	if _, err := g.run(4096, "update-ref", RewrittenRef(m.Branch, m.Old), m.Old); err != nil {
		return nil, err
	}
	args := append(g.identity(id), "commit", "--quiet", "--amend", "--only", "--cleanup=strip")
	if message != "" {
		args = append(args, "-m", message)
	} else {
		args = append(args, "--no-edit")
	}
	if _, err := g.run(MaxDetailBytes, append(append(args, "--"), paths...)...); err != nil {
		if noIdentity(err.Detail) {
			return nil, &Error{Kind: ErrNoIdentity, Detail: err.Detail}
		}
		return nil, err
	}
	saved = true
	if m.New, err = g.revID("HEAD"); err != nil {
		return nil, err
	}
	return m, nil
}

func (g *gitRunner) commit(message string, paths []string, id *Identity) (_ *Saved, oerr *Error) {
	if out, err := g.run(MaxResultBytes/4, "diff", "--name-only", "-z", "--diff-filter=U"); err != nil {
		return nil, err
	} else if len(out) > 0 {
		return nil, &Error{Kind: ErrConflict}
	}
	tail := append([]string{"--"}, paths...)
	who := g.identity(id)
	if err := g.named(who); err != nil {
		return nil, err
	}
	putBack, err := g.keepIndex()
	if err != nil {
		return nil, err
	}
	saved := false
	defer func() {
		if oerr != nil && !saved {
			putBack()
		}
	}()
	if err := g.stage(paths); err != nil {
		return nil, err
	}
	if out, err := g.run(MaxResultBytes/4, append([]string{"diff", "--cached", "--name-only", "-z", "--no-renames"}, tail...)...); err != nil {
		return nil, err
	} else if len(out) == 0 {
		return nil, &Error{Kind: ErrNothingToSave}
	}
	commit := append(who, "commit", "--quiet", "--only", "--no-edit", "--cleanup=strip", "-m", message)
	_, err = g.run(MaxDetailBytes, append(commit, tail...)...)
	if err != nil {
		d := err.Detail
		switch {
		case noIdentity(d):
			return nil, &Error{Kind: ErrNoIdentity, Detail: d}
		case strings.Contains(d, "nothing to commit") || strings.Contains(d, "no changes added to commit") || strings.Contains(d, "nothing added to commit"):
			return nil, &Error{Kind: ErrNothingToSave}
		}
		return nil, err
	}
	saved = true
	head, err := g.run(4096, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return nil, err
	}
	s := &Saved{ID: strings.TrimSpace(string(head))}
	if b, err := g.run(4096, "symbolic-ref", "-q", "--short", "HEAD"); err == nil {
		s.Branch = strings.TrimSpace(string(b))
	}
	return s, nil
}

// fetch updates the remote-tracking branches from remote: tags and
// submodules are left alone, and branches gone from GitHub are pruned.
// Only refs/remotes/origin/* changes; the user's own branches never do.
func (g *gitRunner) fetch(remote string) (*Branches, *Error) {
	if _, err := g.run(MaxDetailBytes, "-c", "fetch.recurseSubmodules=false", "fetch", "--quiet", "--no-tags",
		"--no-recurse-submodules", "--prune", remote, "+refs/heads/*:refs/remotes/origin/*"); err != nil {
		return nil, err
	}
	return g.branches()
}

// revID is the commit id of ref, or "" when it does not exist.
func (g *gitRunner) revID(ref string) (string, *Error) {
	out, err := g.run(4096, "rev-parse", "--verify", "-q", "--end-of-options", ref+"^{commit}")
	if err != nil {
		if _, e := g.run(4096, "rev-parse", "--git-dir"); e != nil {
			return "", e
		}
		return "", nil
	}
	id := strings.TrimSpace(string(out))
	if !ValidID(id) {
		return "", &Error{Kind: ErrGitFailed, Detail: "unexpected git rev-parse output"}
	}
	return id, nil
}

// push uploads branch to the same name on remote. It is never forced: a
// branch with newer work on GitHub is refused with ErrRejected.
func (g *gitRunner) push(remote, branch, lease string) (*Moved, *Error) {
	local := "refs/heads/" + branch
	id, err := g.revID(local)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, &Error{Kind: ErrBadRevision}
	}
	args := []string{"push", "--porcelain", "--recurse-submodules=no", "--no-signed"}
	if lease != "" {
		// The plan was made against GitHub's branch at lease, as last
		// fetched. If the record moved since, the plan is out of date.
		seen, err := g.revID("refs/remotes/origin/" + branch)
		if err != nil {
			return nil, err
		}
		if seen != lease {
			return nil, &Error{Kind: ErrRejected, Detail: "GitHub's branch changed since the plan"}
		}
		// Keep what is about to leave GitHub's branch, before it leaves.
		if _, err := g.run(4096, "update-ref", ReplacedRef(branch, lease), lease); err != nil {
			return nil, err
		}
		// Git itself refuses if GitHub's branch is not at lease.
		args = append(args, "--force-with-lease="+local+":"+lease)
	}
	out, _, perr := g.runAll(MaxDetailBytes, append(args, remote, local+":"+local)...)
	stderr := ""
	if perr != nil {
		stderr = perr.Detail // git's own message, which names a GitHub rule
	}
	flag, summary, ok := pushLine(out, local)
	switch {
	case !ok && perr != nil:
		if protected(stderr) {
			return nil, &Error{Kind: ErrProtected, Detail: stderr}
		}
		return nil, perr
	case !ok:
		return nil, &Error{Kind: ErrGitFailed, Detail: "unexpected git push output"}
	case flag == '!' && (protected(summary) || protected(stderr)):
		return nil, &Error{Kind: ErrProtected, Detail: cut(summary)}
	case flag == '!' && (strings.Contains(summary, "non-fast-forward") || strings.Contains(summary, "fetch first") ||
		strings.Contains(summary, "stale info") || strings.Contains(summary, "[rejected]")):
		return nil, &Error{Kind: ErrRejected, Detail: cut(summary)}
	case flag == '!':
		return nil, &Error{Kind: ErrGitFailed, Detail: cut("GitHub or Gitbox refused the upload: " + summary)}
	case perr != nil:
		return nil, perr
	}
	m := &Moved{Branch: branch, New: id}
	switch flag {
	case '=':
		m.Old = id
	case '*':
		if lease != "" {
			return nil, &Error{Kind: ErrGitFailed, Detail: "git created a branch it was asked to replace"}
		}
	case '+':
		// A replacing upload; git ran it only because GitHub was at lease.
		if lease == "" {
			return nil, &Error{Kind: ErrGitFailed, Detail: "git replaced a branch without being asked"}
		}
		m.Old = lease
	case ' ':
		// "abc123..def456": the old tip is an ancestor, so it is here.
		if i := strings.Index(summary, ".."); i > 0 {
			old, err := g.revID(summary[:i])
			if err != nil {
				return nil, err
			}
			m.Old = old
		}
	default:
		return nil, &Error{Kind: ErrGitFailed, Detail: "unexpected git push result " + strconv.QuoteRune(flag)}
	}
	if lease != "" && m.Old != lease {
		return nil, &Error{Kind: ErrGitFailed, Detail: "GitHub's branch was not where the plan saw it"}
	}
	if _, err := g.run(4096, "update-ref", "refs/remotes/origin/"+branch, id); err != nil {
		return nil, err
	}
	// A first upload sets where the branch is tracked, as push -u would.
	if err := g.track(branch); err != nil {
		return nil, err
	}
	return m, nil
}

// Protected says whether what GitHub said is its branch protection or a
// repository rule.
func Protected(said string) bool { return protected(said) }

// protected says whether GitHub's refusal is its branch protection or a
// repository rule (GH006, GH013).
func protected(s string) bool {
	l := strings.ToLower(s)
	return strings.Contains(l, "protected branch") || strings.Contains(l, "gh006") ||
		strings.Contains(l, "gh013") || strings.Contains(l, "rule violation")
}

// track makes branch track the same name on origin, unless it tracks
// something already or there is no origin.
func (g *gitRunner) track(branch string) *Error {
	if _, err := g.run(4096, "config", "--get", "branch."+branch+".merge"); err == nil {
		return nil
	}
	if _, err := g.run(4096, "remote", "get-url", "origin"); err != nil {
		return nil
	}
	if _, err := g.run(4096, "config", "branch."+branch+".remote", "origin"); err != nil {
		return err
	}
	_, err := g.run(4096, "config", "branch."+branch+".merge", "refs/heads/"+branch)
	return err
}

// pushLine finds ref's line in git push --porcelain output:
// "<flag>\t<from>:<to>\t<summary>".
func pushLine(out []byte, ref string) (rune, string, bool) {
	want := "\t" + ref + ":" + ref + "\t"
	for _, l := range strings.Split(string(out), "\n") {
		if len(l) > len(want) && strings.HasPrefix(l[1:], want) {
			return rune(l[0]), l[len(want)+1:], true
		}
	}
	return 0, "", false
}

// pull gets the latest of branch from remote, fast-forward only: a branch
// with work of its own is refused with ErrDiverged, and local changes git
// would overwrite with ErrLocalChanges. Nothing is ever merged here.
func (g *gitRunner) pull(remote, branch string) (*Moved, *Error) {
	// From RunNative, remote is "": the network step has already fetched.
	if remote != "" {
		if _, err := g.fetch(remote); err != nil {
			return nil, err
		}
	}
	local := "refs/heads/" + branch
	old, err := g.revID(local)
	if err != nil {
		return nil, err
	}
	if old == "" {
		return nil, &Error{Kind: ErrBadRevision}
	}
	theirs, err := g.revID("refs/remotes/origin/" + branch)
	if err != nil {
		return nil, err
	}
	if theirs == "" {
		return nil, &Error{Kind: ErrNoUpstream}
	}
	m := &Moved{Branch: branch, Old: old, New: old}
	if theirs == old || g.ancestor(theirs, old) {
		return m, nil // nothing new on GitHub
	}
	if !g.ancestor(old, theirs) {
		return nil, &Error{Kind: ErrDiverged}
	}
	cur, _ := g.run(4096, "symbolic-ref", "-q", "HEAD")
	if strings.TrimSpace(string(cur)) == local {
		changes, err := g.writes(old, theirs)
		if err != nil {
			return nil, err
		}
		args := append([]string{"merge", "--ff-only", "--quiet", "--no-edit", "--no-verify-signatures"}, g.keepIgnored()...)
		if _, err := g.run(MaxDetailBytes, append(args, theirs)...); err != nil {
			d := err.Detail
			if strings.Contains(d, "would be overwritten") || strings.Contains(d, "Please commit your changes or stash them") ||
				strings.Contains(d, "untracked working tree files") {
				return nil, &Error{Kind: ErrLocalChanges, Detail: d}
			}
			return nil, g.stopped(changes, err)
		}
		if err := g.settled(changes); err != nil {
			return nil, err
		}
	} else if _, err := g.run(4096, "update-ref", local, theirs, old); err != nil {
		return nil, err
	}
	m.New = theirs
	return m, nil
}

// ancestor says whether a is an ancestor of b.
func (g *gitRunner) ancestor(a, b string) bool {
	_, err := g.run(4096, "merge-base", "--is-ancestor", a, b)
	return err == nil
}

// conflicted says whether the index has unresolved conflicts.
func (g *gitRunner) conflicted() (bool, *Error) {
	out, err := g.run(MaxResultBytes/4, "diff", "--name-only", "-z", "--diff-filter=U")
	if err != nil {
		return false, err
	}
	return len(out) > 0, nil
}

// switchTo switches to branch: a local one, or GitHub's copy as last
// fetched, made local; with create, a new one at start (HEAD when "").
// Unsaved changes come along unless git would overwrite them, when it
// refuses with ErrLocalChanges and nothing changes. Submodules are not
// touched.
func (g *gitRunner) switchTo(branch, start string, create bool) (*Moved, *Error) {
	if c, err := g.conflicted(); err != nil {
		return nil, err
	} else if c {
		return nil, &Error{Kind: ErrConflict}
	}
	old, err := g.revID("HEAD")
	if err != nil {
		return nil, err
	}
	local := "refs/heads/" + branch
	have, err := g.revID(local)
	if err != nil {
		return nil, err
	}
	// checkout rather than switch, which needs git 2.23 (D-049 only warns
	// about old versions); "--" keeps a branch name from being a path.
	args := append([]string{"checkout", "--quiet", "--no-recurse-submodules"}, g.keepIgnored()...)
	from := ""
	switch {
	case create:
		if have != "" {
			return nil, &Error{Kind: ErrExists}
		}
		if start == "" {
			start = "HEAD"
		}
		if from, err = g.revID(start); err != nil {
			return nil, err
		} else if from == "" {
			return nil, &Error{Kind: ErrBadRevision}
		}
		args = append(args, "--no-track", "-b", branch, from, "--")
	case have != "":
		args = append(args, branch, "--")
	default:
		if from, err = g.revID("refs/remotes/origin/" + branch); err != nil {
			return nil, err
		} else if from == "" {
			return nil, &Error{Kind: ErrBadRevision}
		}
		args = append(args, "--no-track", "-b", branch, from, "--")
	}
	to := from
	if to == "" {
		to = have
	}
	changes, err := g.writes(old, to)
	if err != nil {
		return nil, err
	}
	if _, err := g.run(MaxDetailBytes, args...); err != nil {
		if strings.Contains(err.Detail, "would be overwritten") || strings.Contains(err.Detail, "Please commit your changes or stash them") {
			return nil, &Error{Kind: ErrLocalChanges, Detail: err.Detail}
		}
		return nil, g.stopped(changes, err)
	}
	if !create && have == "" {
		if err := g.track(branch); err != nil {
			return nil, err
		}
	}
	if err := g.settled(changes); err != nil {
		return nil, err
	}
	head, err := g.revID("HEAD")
	if err != nil {
		return nil, err
	}
	return &Moved{Branch: branch, Old: old, New: head}, nil
}

// deleteBranch deletes a local branch, never the current one and never
// GitHub's copy. Its last commit is kept at KeptRef, so its work can be
// brought back; without force, a branch with commits no other branch (or
// GitHub's copy of one, as last fetched) has is refused with ErrUnmerged.
// (--exclude takes the name without refs/heads/ before --branches; ref
// names cannot hold glob characters.)
func (g *gitRunner) deleteBranch(branch string, force bool) (*Moved, *Error) {
	local := "refs/heads/" + branch
	if cur, _ := g.run(4096, "symbolic-ref", "-q", "HEAD"); strings.TrimSpace(string(cur)) == local {
		return nil, &Error{Kind: ErrCurrent}
	}
	id, err := g.revID(local)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, &Error{Kind: ErrBadRevision}
	}
	out, err := g.run(4096, "rev-list", "--count", local, "--not", "--exclude="+branch, "--branches", "--remotes")
	if err != nil {
		return nil, err
	}
	n, perr := strconv.Atoi(strings.TrimSpace(string(out)))
	if perr != nil {
		return nil, &Error{Kind: ErrGitFailed, Detail: "unexpected git rev-list output"}
	}
	if n > 0 && !force {
		return nil, &Error{Kind: ErrUnmerged, Detail: strconv.Itoa(n)}
	}
	if _, err := g.run(4096, "update-ref", KeptRef(branch, id), id); err != nil {
		return nil, err
	}
	if _, err := g.run(4096, "update-ref", "-d", local, id); err != nil {
		return nil, err
	}
	// Its settings (what it tracks) go with it; there may be none.
	_, _ = g.run(4096, "config", "--remove-section", "branch."+branch)
	return &Moved{Branch: branch, Old: id}, nil
}

// identity is the -c settings that record id when the repository sets no
// identity of its own; the repository's wins.
func (g *gitRunner) identity(id *Identity) []string {
	if id == nil {
		return nil
	}
	if _, err := g.run(4096, "config", "--get", "user.email"); err == nil {
		return nil
	}
	return []string{"-c", "user.name=" + id.Name, "-c", "user.email=" + id.Email}
}

func noIdentity(d string) bool {
	return strings.Contains(d, "tell me who you are") || strings.Contains(d, "unable to auto-detect email") ||
		strings.Contains(d, "empty ident") || strings.Contains(d, "auto-detection is disabled")
}

// rebasing says whether a rebase is in progress, and the branch it is
// rearranging ("" when that is not a branch).
func (g *gitRunner) rebasing() (bool, string) {
	for _, d := range []string{"rebase-merge", "rebase-apply"} {
		dir := filepath.Join(g.gitDir, d)
		if fi, err := os.Lstat(dir); err == nil && fi.IsDir() {
			b, _ := os.ReadFile(filepath.Join(dir, "head-name"))
			name, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "refs/heads/")
			if !ok {
				name = ""
			}
			return true, name
		}
	}
	return false, ""
}

// ongoing says what is in progress: "merge", "revert", "cherry-pick",
// "rebase" or "".
func (g *gitRunner) ongoing() (string, *Error) {
	if on, _ := g.rebasing(); on {
		return "rebase", nil
	}
	for _, k := range []struct{ ref, kind string }{{"MERGE_HEAD", "merge"}, {"REVERT_HEAD", "revert"}, {"CHERRY_PICK_HEAD", "cherry-pick"}} {
		id, err := g.revID(k.ref)
		if err != nil {
			return "", err
		}
		if id != "" {
			return k.kind, nil
		}
	}
	return "", nil
}

// idle refuses to start an operation while a combination or a revert is
// in progress.
func (g *gitRunner) idle() *Error {
	k, err := g.ongoing()
	if err != nil {
		return err
	}
	switch k {
	case "merge":
		return &Error{Kind: ErrConflict, Detail: "a combination is already in progress"}
	case "revert":
		return &Error{Kind: ErrConflict, Detail: "an undo (revert) is already in progress"}
	case "cherry-pick":
		return &Error{Kind: ErrConflict, Detail: "copying a checkpoint (cherry-pick) is already in progress"}
	case "rebase":
		return &Error{Kind: ErrConflict, Detail: "rearranging checkpoints (rebase) is already in progress"}
	}
	return nil
}

// conflicts lists the files with unresolved conflicts.
func (g *gitRunner) conflicts() ([]string, *Error) {
	out, err := g.run(MaxResultBytes/4, "diff", "--name-only", "-z", "--diff-filter=U")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// merge combines rev into the current branch. When files conflict it
// stops there, with the conflicts listed and nothing recorded; the
// combination is then finished or aborted. message is the checkpoint's; ""
// is Git's own.
func (g *gitRunner) merge(rev, message string, id *Identity) (*Combined, *Error) {
	if err := g.idle(); err != nil {
		return nil, err
	}
	b, err := g.run(4096, "symbolic-ref", "-q", "--short", "HEAD")
	if err != nil {
		return nil, &Error{Kind: ErrBadRequest, Detail: "not on a branch"}
	}
	c := &Combined{Branch: strings.TrimSpace(string(b))}
	if c.Old, err = g.revID("HEAD"); err != nil {
		return nil, err
	}
	theirs, err := g.revID(rev)
	if err != nil {
		return nil, err
	}
	if c.Old == "" || theirs == "" {
		return nil, &Error{Kind: ErrBadRevision}
	}
	changes, err := g.brings(c.Old, theirs)
	if err != nil {
		return nil, err
	}
	args := append(g.identity(id), "-c", "submodule.recurse=false", "merge", "--quiet", "--no-edit", "--no-stat", "--no-verify-signatures")
	if message == "" {
		message = g.mergeMessage(rev, theirs, c.Branch)
	}
	if message != "" {
		args = append(args, "-m", message)
	}
	args = append(args, theirs)
	if _, merr := g.run(MaxDetailBytes, args...); merr != nil {
		conflicts, err := g.conflicts()
		if err != nil {
			return nil, err
		}
		if len(conflicts) > MaxFiles {
			return nil, &Error{Kind: ErrTooLarge}
		}
		switch {
		case len(conflicts) > 0:
			c.Conflicts = conflicts
			return c, nil
		case strings.Contains(merr.Detail, "would be overwritten") || strings.Contains(merr.Detail, "Please commit your changes or stash them"):
			return nil, &Error{Kind: ErrLocalChanges, Detail: merr.Detail}
		case noIdentity(merr.Detail):
			_, _ = g.run(MaxDetailBytes, "merge", "--abort")
			return nil, &Error{Kind: ErrNoIdentity, Detail: merr.Detail}
		}
		return nil, merr
	}
	if c.New, err = g.revID("HEAD"); err != nil {
		return nil, err
	}
	if err := g.settled(changes); err != nil {
		return nil, err
	}
	return c, nil
}

// mergeMessage is Git's usual message for combining the branch rev,
// which git cannot write itself because the helper merges by id (so a
// rev is never read as an option). "" for anything that is not a branch:
// git then names the commit.
func (g *gitRunner) mergeMessage(rev, id, into string) string {
	if !ValidRefName(rev) {
		return ""
	}
	for _, k := range []struct{ prefix, kind string }{{"refs/heads/", "branch"}, {"refs/remotes/", "remote-tracking branch"}} {
		if got, err := g.revID(k.prefix + rev); err == nil && got == id {
			return fmt.Sprintf("Merge %s '%s' into %s", k.kind, rev, into)
		}
	}
	return ""
}

// settledFiles lists the files of a combination that conflicted and are
// settled: Git keeps their versions until the commit.
func (g *gitRunner) settledFiles() ([]string, *Error) {
	out, err := g.run(MaxResultBytes/4, "ls-files", "--resolve-undo", "-z")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, rec := range strings.Split(string(out), "\x00") {
		if _, p, ok := strings.Cut(rec, "\t"); ok && ValidPath(p) && !slices.Contains(paths, p) && len(paths) < MaxFiles {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// stages returns the versions of a path that conflicts, or that did and is
// settled, by stage (1 base, 2 ours, 3 theirs): their object ids.
func (g *gitRunner) stages(path string) (st map[int]string, settled bool, err *Error) {
	if st, err = g.staged(path, "-u"); err != nil || len(st) > 0 {
		return st, false, err
	}
	if st, err = g.staged(path, "--resolve-undo"); err != nil || len(st) > 0 {
		return st, true, err
	}
	return nil, false, &Error{Kind: ErrBadRequest, Detail: "not a conflicted file"}
}

func (g *gitRunner) staged(path, which string) (map[int]string, *Error) {
	out, err := g.run(MaxDetailBytes, "ls-files", which, "-z", "--", path)
	if err != nil {
		return nil, err
	}
	st := map[int]string{}
	for _, rec := range strings.Split(string(out), "\x00") {
		if rec == "" {
			continue
		}
		meta, name, ok := strings.Cut(rec, "\t")
		f := strings.Fields(meta)
		if !ok || name != path || len(f) != 3 || len(f[2]) != 1 || f[2][0] < '1' || f[2][0] > '3' || !ValidID(f[1]) {
			return nil, &Error{Kind: ErrGitFailed, Detail: "unexpected git ls-files output"}
		}
		st[int(f[2][0]-'0')] = f[1]
	}
	return st, nil
}

// conflict returns the versions of a conflicted file.
func (g *gitRunner) conflict(path string) (*Conflict, *Error) {
	st, settled, err := g.stages(path)
	if err != nil {
		return nil, err
	}
	c := &Conflict{Path: path, Settled: settled}
	read := func(stage int, has *bool, text *string) *Error {
		id, ok := st[stage]
		if !ok {
			return nil
		}
		*has = true
		out, over, err := g.runCut(MaxVersionBytes, "cat-file", "blob", id)
		if err != nil {
			return err
		}
		if over {
			c.Truncated = true
			for len(out) > 0 && !utf8.Valid(out) {
				out = out[:len(out)-1]
			}
		}
		if bytes.IndexByte(out, 0) >= 0 || !utf8.Valid(out) {
			c.Binary = true
		}
		*text = string(out)
		return nil
	}
	for stage, f := range map[int]struct {
		has  *bool
		text *string
	}{1: {&c.HasBase, &c.Base}, 2: {&c.HasOurs, &c.Ours}, 3: {&c.HasTheirs, &c.Theirs}} {
		if err := read(stage, f.has, f.text); err != nil {
			return nil, err
		}
	}
	if c.Binary {
		c.Base, c.Ours, c.Theirs = "", "", ""
	}
	if !c.Binary && c.HasOurs && c.HasTheirs {
		out, over, err := g.runCut(MaxConflictPatch, "diff", "--no-color", "--no-ext-diff", "--no-textconv", st[2], st[3])
		if err != nil {
			return nil, err
		}
		if over { // whole lines only
			out, c.Cut = out[:bytes.LastIndexByte(out, '\n')+1], true
		}
		if utf8.Valid(out) {
			c.Patch = string(out)
		}
	}
	if settled {
		if err := g.result(c, st); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// result says how a settled file is now, wherever the versions differed.
func (g *gitRunner) result(c *Conflict, st map[int]string) *Error {
	out, err := g.run(MaxDetailBytes, "ls-files", "-s", "-z", "--", c.Path)
	if err != nil {
		return err
	}
	f := strings.Fields(string(out))
	if len(f) < 3 {
		c.Gone = true
		return nil
	}
	if out, err = g.run(MaxDetailBytes, "diff", "--name-only", "-z", "--", c.Path); err != nil {
		return err
	}
	c.Edited = len(out) > 0
	if c.Binary || st[2] == "" || st[3] == "" {
		return nil
	}
	text, over, err := g.runCut(MaxVersionBytes, "cat-file", "blob", f[1])
	if err != nil {
		return err
	}
	if over || !utf8.Valid(text) || bytes.IndexByte(text, 0) >= 0 {
		c.Cut = c.Cut || over
		return nil
	}
	var from [2]map[int]bool // the lines that are not in ours, and not in theirs
	var at []int             // where a version differs from the result
	for i, id := range []string{st[2], st[3]} {
		from[i] = map[int]bool{}
		out, _, err := g.runCut(MaxConflictPatch, "diff", "--no-color", "--no-ext-diff", "--no-textconv", "-U0", id, f[1])
		if err != nil {
			return err
		}
		for _, l := range strings.Split(string(out), "\n") {
			m := hunkRE.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			first, _ := strconv.Atoi(m[1])
			n := 1
			if m[2] != "" {
				n, _ = strconv.Atoi(m[2])
			}
			at = append(at, first)
			for l := first; l < first+n; l++ {
				from[i][l] = true
				at = append(at, l)
			}
		}
	}
	lines := strings.Split(strings.TrimSuffix(string(text), "\n"), "\n")
	show := map[int]bool{}
	for _, n := range at {
		for l := n - 2; l <= n+2; l++ {
			show[l] = true
		}
	}
	last := 0
	for i, l := range lines {
		n := i + 1
		if !show[n] {
			continue
		}
		if len(c.Result) >= MaxResultLines {
			c.Cut = true
			break
		}
		if n > last+1 && len(c.Result) > 0 {
			c.Result = append(c.Result, ResultLine{From: FromGap})
		}
		last = n
		r := ResultLine{Text: strings.TrimSuffix(l, "\r")}
		switch notOurs, notTheirs := from[0][n], from[1][n]; {
		case notOurs && notTheirs:
			r.From = FromNeither
		case notOurs:
			r.From = FromTheirs
		case notTheirs:
			r.From = FromOurs
		}
		c.Result = append(c.Result, r)
	}
	return nil
}

var hunkRE = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// hasMarkers says whether text still holds conflict markers.
func hasMarkers(text []byte) bool {
	for _, m := range []string{"<<<<<<< ", "=======\n", "=======\r\n", ">>>>>>> "} {
		if bytes.HasPrefix(text, []byte(m)) || bytes.Contains(text, []byte("\n"+m)) {
			return true
		}
	}
	return false
}

// bothSides takes the conflict markers out of a file that Git combined,
// and leaves what is between them: ours, then theirs. It is false for a
// file whose own lines read like markers.
func bothSides(text []byte) ([]byte, bool) {
	var out []byte
	part, places := 0, 0 // 0 outside, 1 in ours, 2 in theirs
	for len(text) > 0 {
		n := bytes.IndexByte(text, '\n') + 1
		if n == 0 {
			n = len(text)
		}
		line := text[:n]
		text = text[n:]
		mark := -1
		switch {
		case bytes.HasPrefix(line, []byte("<<<<<<< ")):
			mark = 0
		case string(bytes.TrimRight(line, "\r\n")) == "=======":
			mark = 1
		case bytes.HasPrefix(line, []byte(">>>>>>> ")):
			mark = 2
		}
		switch {
		case mark < 0:
			out = append(out, line...)
		case mark != part:
			return nil, false
		default:
			if part = (part + 1) % 3; part == 0 {
				places++
			}
		}
	}
	if part != 0 || places == 0 {
		return nil, false
	}
	return out, true
}

// combineBoth writes the file with both sides of every place in it. Git
// combines it again first, so nothing that was typed into the markers is
// left half in.
func (g *gitRunner) combineBoth(path string) *Error {
	if _, err := g.run(MaxDetailBytes, "checkout", "--conflict=merge", "--", path); err != nil {
		return err
	}
	full := filepath.Join(g.dir, filepath.FromSlash(path))
	fi, err := os.Lstat(full)
	if err != nil || !fi.Mode().IsRegular() {
		return &Error{Kind: ErrGitFailed, Detail: cut("reading " + path)}
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return &Error{Kind: ErrGitFailed, Detail: cut("reading " + path)}
	}
	both, ok := bothSides(b)
	if !ok {
		return &Error{Kind: ErrConflict, Detail: cut(path + " has lines that read like conflict markers")}
	}
	if err := os.WriteFile(full, both, fi.Mode().Perm()); err != nil {
		return &Error{Kind: ErrGitFailed, Detail: cut("writing " + path)}
	}
	return nil
}

// resolve settles conflicted paths: with ours or theirs, that side's
// version (a side that deleted the file deletes it); with both, Git's
// combination with both sides of every place; with edited, the file as it
// is, which must no longer hold conflict markers.
func (g *gitRunner) resolve(paths []string, take string) (*Status, *Error) {
	// Check every file first, so a refusal settles none of them.
	gone := make([]bool, len(paths))
	var again []string // settled before, and now in another way
	for i, p := range paths {
		st, settled, err := g.stages(p)
		if err != nil {
			return nil, err
		}
		if settled {
			again = append(again, p)
		}
		switch take {
		case TakeOurs, TakeTheirs:
			_, ok := st[map[string]int{TakeOurs: 2, TakeTheirs: 3}[take]]
			gone[i] = !ok
		case TakeBoth:
			c, err := g.conflict(p)
			if err != nil {
				return nil, err
			}
			if c.Binary || !c.HasOurs || !c.HasTheirs {
				return nil, &Error{Kind: ErrConflict, Detail: cut("cannot hold both: " + p)}
			}
		case TakeEdited:
			full := filepath.Join(g.dir, p)
			fi, lerr := os.Lstat(full)
			switch {
			case lerr != nil:
				gone[i] = true
			case fi.Mode().IsRegular():
				b, rerr := os.ReadFile(full)
				if rerr != nil {
					return nil, &Error{Kind: ErrGitFailed, Detail: "reading " + p}
				}
				if hasMarkers(b) {
					return nil, &Error{Kind: ErrConflict, Detail: cut(p + " still holds conflict markers")}
				}
			}
		}
	}
	if take != TakeEdited {
		if err := g.free(paths); err != nil {
			return nil, err
		}
	}
	if len(again) > 0 {
		if _, err := g.run(MaxDetailBytes, append([]string{"update-index", "--unresolve"}, again...)...); err != nil {
			return nil, err
		}
	}
	for i, p := range paths {
		if (take == TakeOurs || take == TakeTheirs) && !gone[i] {
			if _, err := g.run(MaxDetailBytes, "checkout", "--"+take, "--", p); err != nil {
				return nil, err
			}
		}
		if take == TakeBoth {
			if err := g.combineBoth(p); err != nil {
				return nil, err
			}
		}
		if gone[i] {
			if _, err := g.run(MaxDetailBytes, "rm", "--quiet", "--force", "--ignore-unmatch", "--", p); err != nil {
				return nil, err
			}
		} else if _, err := g.run(MaxDetailBytes, "add", "--", p); err != nil {
			return nil, err
		}
	}
	return g.status()
}

// finish records the combination once no file conflicts, with the
// message git prepared.
func (g *gitRunner) finish(id *Identity) (*Saved, *Error) {
	k, err := g.ongoing()
	if err != nil {
		return nil, err
	}
	if k == "" {
		return nil, &Error{Kind: ErrNothingToSave, Detail: "no combination or undo in progress"}
	}
	if c, err := g.conflicts(); err != nil {
		return nil, err
	} else if len(c) > 0 {
		return nil, &Error{Kind: ErrConflict}
	}
	// Git lists the files it stopped at below the message, as comments.
	args := append(g.identity(id), "commit", "--quiet", "--no-edit", "--cleanup=strip")
	if k == "revert" || k == "cherry-pick" || k == "rebase" {
		args = append(g.identity(id), k, "--continue")
	}
	if _, err := g.run(MaxDetailBytes, args...); err != nil {
		if k == "rebase" {
			if c, cerr := g.conflicts(); cerr == nil && len(c) > 0 {
				// The next checkpoint conflicts too: settle it the same way.
				return nil, &Error{Kind: ErrConflict, Detail: NextConflicts}
			}
		}
		if noIdentity(err.Detail) {
			return nil, &Error{Kind: ErrNoIdentity, Detail: err.Detail}
		}
		if k != "merge" && strings.Contains(err.Detail, "is now empty") {
			// Settled so that nothing changes: end it, recording nothing.
			if _, serr := g.run(MaxDetailBytes, k, "--skip"); serr != nil {
				return nil, serr
			}
			return nil, &Error{Kind: ErrNothingToSave, Detail: EmptyAfterSettling}
		}
		return nil, err
	}
	return g.head()
}

// abort goes back to how things were before combining or reverting.
func (g *gitRunner) abort() (*Saved, *Error) {
	k, err := g.ongoing()
	if err != nil {
		return nil, err
	}
	if k == "" {
		return nil, &Error{Kind: ErrNothingToSave, Detail: "no combination or undo in progress"}
	}
	if err := g.changed(); err != nil {
		return nil, err
	}
	if _, err := g.run(MaxDetailBytes, k, "--abort"); err != nil {
		return nil, err
	}
	return g.head()
}

// discard puts paths back as they are in the last commit: a file the
// commit has is restored, in the index too; one it does not have is
// taken out of the index and deleted. Every path is checked before any
// is changed. A conflicted file is refused (settle or abort instead), and
// so is an ignored one, which no recovery snapshot holds.
func (g *gitRunner) discard(paths []string) (*Status, *Error) {
	conflicted, err := g.conflicts()
	if err != nil {
		return nil, err
	}
	isConflict := map[string]bool{}
	for _, p := range conflicted {
		isConflict[p] = true
	}
	head, err := g.revID("HEAD")
	if err != nil {
		return nil, err
	}
	var restore, remove []string
	for _, p := range paths {
		if isConflict[p] {
			return nil, &Error{Kind: ErrConflict, Detail: p + " has a conflict to settle"}
		}
		link, e := fsafe.LinkOnTheWay(g.dir, p)
		if e != nil {
			return nil, &Error{Kind: ErrGitFailed, Detail: cut(e.Error())}
		}
		if link && gitFollowsLinks {
			return nil, &Error{Kind: ErrBadRequest, Detail: "a folder on the way to " + p + " is a link"}
		}
		if head != "" {
			if _, e := g.run(4096, "cat-file", "-e", head+":"+p); e == nil {
				restore = append(restore, p)
				continue
			}
		}
		// check-ignore takes no literal pathspecs; ls-files does.
		if out, e := g.run(MaxPathBytes+16, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--", p); e != nil {
			return nil, e
		} else if len(out) > 0 {
			return nil, &Error{Kind: ErrIgnored, Detail: cut(p)}
		}
		full := filepath.Join(g.dir, p)
		if link {
			return nil, &Error{Kind: ErrBadRequest, Detail: "a folder on the way to " + p + " is a link"}
		}
		if fi, e := os.Lstat(full); e == nil && fi.IsDir() {
			return nil, &Error{Kind: ErrBadRequest, Detail: p + " is a folder"}
		}
		remove = append(remove, p)
	}
	if err := g.free(paths); err != nil {
		return nil, err
	}
	if len(restore) > 0 {
		if _, err := g.run(MaxDetailBytes, append([]string{"checkout", "--quiet", "--no-recurse-submodules", head, "--"}, restore...)...); err != nil {
			return nil, err
		}
	}
	if len(remove) > 0 {
		if _, err := g.run(MaxDetailBytes, append([]string{"rm", "--cached", "--quiet", "--ignore-unmatch", "--"}, remove...)...); err != nil {
			return nil, err
		}
		for _, p := range remove {
			if e := os.Remove(filepath.Join(g.dir, p)); e != nil && !os.IsNotExist(e) {
				return nil, &Error{Kind: ErrGitFailed, Detail: cut("could not delete " + p + ": " + e.Error())}
			}
		}
	}
	return g.status()
}

// gitFollowsLinks: Git itself never writes through a symbolic link that
// stands where it knows a folder, but Git for Windows takes a junction
// for the folder and writes into what it leads to.
const gitFollowsLinks = runtime.GOOS == "windows"

// revert records a new commit on the current branch that undoes rev.
// A merge commit needs the parent whose side is kept. When files
// conflict it stops, as a combination does, and is finished or aborted.
// apply records a new commit that undoes (revert) or repeats
// (cherry-pick) the changes of rev on the current branch. With a message
// the commit is called so, and conflicts end it as if it had not begun.
func (g *gitRunner) apply(kind, rev, message string, parent int, id *Identity) (*Combined, *Error) {
	if err := g.idle(); err != nil {
		return nil, err
	}
	c, target, err := g.onBranch(rev)
	if err != nil {
		return nil, err
	}
	out, err := g.run(4096, "rev-list", "--parents", "-n", "1", target)
	if err != nil {
		return nil, err
	}
	parents := len(strings.Fields(string(out))) - 1
	switch {
	case parents > 1 && parent == 0:
		return nil, &Error{Kind: ErrIsMerge, Detail: strconv.Itoa(parents)}
	case parent > parents || (parent > 0 && parents < 2):
		return nil, &Error{Kind: ErrBadRequest, Detail: "that commit has no such parent"}
	}
	side := target + "^"
	if parent > 0 {
		side += strconv.Itoa(parent)
	}
	var changes []change
	if parents > 0 {
		from, to := side, target
		if kind == "revert" {
			from, to = target, side
		}
		if changes, err = g.writes(from, to); err != nil {
			return nil, err
		}
	}
	args := append(g.identity(id), "-c", "submodule.recurse=false", kind, "--no-edit")
	if parent > 0 {
		args = append(args, "-m", strconv.Itoa(parent))
	}
	args = append(args, target)
	if stdout, _, rerr := g.runAll(MaxDetailBytes, args...); rerr != nil {
		conflicts, err := g.conflicts()
		if err != nil {
			return nil, err
		}
		if len(conflicts) > MaxFiles {
			return nil, &Error{Kind: ErrTooLarge}
		}
		empty := strings.Contains(string(stdout), "nothing to commit") || strings.Contains(rerr.Detail, "nothing to commit") ||
			strings.Contains(rerr.Detail, "is now empty")
		switch {
		case len(conflicts) > 0 && message != "":
			if _, err := g.run(MaxDetailBytes, kind, "--abort"); err != nil {
				return nil, err
			}
			return nil, &Error{Kind: ErrConflict, Detail: LaterChanges}
		case len(conflicts) > 0:
			c.Conflicts = conflicts
			return c, nil
		case empty:
			// Nothing to record: leave no operation half done.
			if k, _ := g.ongoing(); k == kind {
				_, _ = g.run(MaxDetailBytes, kind, "--abort")
			}
			detail := "its changes are already undone"
			if kind == "cherry-pick" {
				detail = "its changes are already here"
			}
			return nil, &Error{Kind: ErrNothingToSave, Detail: detail}
		case strings.Contains(rerr.Detail, "would be overwritten") || strings.Contains(rerr.Detail, "Please commit your changes or stash them"):
			return nil, &Error{Kind: ErrLocalChanges, Detail: rerr.Detail}
		case noIdentity(rerr.Detail):
			_, _ = g.run(MaxDetailBytes, kind, "--abort")
			return nil, &Error{Kind: ErrNoIdentity, Detail: rerr.Detail}
		}
		return nil, rerr
	}
	if message != "" {
		if _, err := g.run(MaxDetailBytes, append(g.identity(id), "commit", "--quiet", "--amend", "--only", "-m", message)...); err != nil {
			return nil, err
		}
	}
	if c.New, err = g.revID("HEAD"); err != nil {
		return nil, err
	}
	if err := g.settled(changes); err != nil {
		return nil, err
	}
	return c, nil
}

// onBranch is the current branch and commit, and rev's commit id; it
// refuses a detached HEAD, an unborn branch and an unknown rev.
func (g *gitRunner) onBranch(rev string) (*Combined, string, *Error) {
	b, err := g.run(4096, "symbolic-ref", "-q", "--short", "HEAD")
	if err != nil {
		return nil, "", &Error{Kind: ErrBadRequest, Detail: "not on a branch"}
	}
	c := &Combined{Branch: strings.TrimSpace(string(b))}
	if c.Old, err = g.revID("HEAD"); err != nil {
		return nil, "", err
	}
	target, err := g.revID(rev)
	if err != nil {
		return nil, "", err
	}
	if c.Old == "" || target == "" {
		return nil, "", &Error{Kind: ErrBadRevision}
	}
	return c, target, nil
}

// reset moves the current branch to rev. The commit it moves away from
// is first kept at ResetRef, so no commit becomes unreachable. Soft keeps
// every change staged, mixed keeps them in the files, hard puts the
// files back as in rev (untracked files stay), and keep only those in which
// the two commits differ. Refused mid-combination
// or mid-revert (abort those instead) and while files conflict.
func (g *gitRunner) reset(rev, mode string) (*Moved, *Error) {
	if err := g.idle(); err != nil {
		return nil, err
	}
	if c, err := g.conflicts(); err != nil {
		return nil, err
	} else if len(c) > 0 {
		return nil, &Error{Kind: ErrConflict}
	}
	c, target, err := g.onBranch(rev)
	if err != nil {
		return nil, err
	}
	m := &Moved{Branch: c.Branch, Old: c.Old, New: target}
	if target == c.Old && mode != ResetHard {
		return m, nil
	}
	var changes []change
	if mode == ResetHard || mode == ResetKeep {
		if changes, err = g.writes(c.Old, target); err != nil {
			return nil, err
		}
	}
	if mode == ResetHard {
		if err := g.changed(); err != nil {
			return nil, err
		}
	}
	if _, err := g.run(MaxDetailBytes, "update-ref", ResetRef(c.Branch, c.Old), c.Old); err != nil {
		return nil, err
	}
	args := []string{"reset", "--quiet", "--" + mode}
	if mode == ResetHard || mode == ResetKeep {
		args = append(args, "--no-recurse-submodules")
	}
	if _, err := g.run(MaxDetailBytes, append(args, target)...); err != nil {
		if mode == ResetKeep && (strings.Contains(err.Detail, "Cannot merge") || strings.Contains(err.Detail, "would be overwritten")) {
			return nil, &Error{Kind: ErrLocalChanges, Detail: err.Detail}
		}
		return nil, err
	}
	if err := g.settled(changes); err != nil {
		return nil, err
	}
	return m, nil
}

// head is the current commit and branch.
func (g *gitRunner) head() (*Saved, *Error) {
	id, err := g.revID("HEAD")
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, &Error{Kind: ErrBadRevision}
	}
	s := &Saved{ID: id}
	if b, err := g.run(4096, "symbolic-ref", "-q", "--short", "HEAD"); err == nil {
		s.Branch = strings.TrimSpace(string(b))
	}
	return s, nil
}

// rebase rearranges the commits after base on the current branch as
// steps say: steps must name each of them exactly once, base must be on
// the branch, and none may be a merge. The commit the branch was at is
// first kept at RewrittenRef. When a commit conflicts it stops, with the
// conflicts listed; the rest is then finished or aborted.
func (g *gitRunner) rebase(base string, steps []Step, id *Identity) (*Combined, *Error) {
	if err := g.idle(); err != nil {
		return nil, err
	}
	if c, err := g.conflicts(); err != nil {
		return nil, err
	} else if len(c) > 0 {
		return nil, &Error{Kind: ErrConflict}
	}
	c, target, err := g.onBranch(base)
	if err != nil {
		return nil, err
	}
	if !g.ancestor(target, c.Old) || target == c.Old {
		return nil, &Error{Kind: ErrBadRequest, Detail: "the base is not an earlier commit of this branch"}
	}
	out, err := g.run(MaxResultBytes/4, "rev-list", "--reverse", "--parents", target+".."+c.Old)
	if err != nil {
		return nil, err
	}
	var order []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			return nil, &Error{Kind: ErrIsMerge, Detail: "a combination (merge) is among these commits"}
		}
		order = append(order, f[0])
	}
	if len(order) != len(steps) {
		return nil, &Error{Kind: ErrBadRequest, Detail: "the steps must name every commit after the base, once"}
	}
	have := map[string]bool{}
	for _, id := range order {
		have[id] = true
	}
	same := true
	var todo strings.Builder
	for i, st := range steps {
		if !have[st.ID] {
			return nil, &Error{Kind: ErrBadRequest, Detail: "the steps must name every commit after the base, once"}
		}
		same = same && st.Action == StepPick && st.ID == order[i]
		fmt.Fprintf(&todo, "%s %s\n", st.Action, st.ID)
	}
	if same {
		return nil, &Error{Kind: ErrNothingToSave, Detail: "nothing changes"}
	}
	// Commits that are left out or moved go both ways.
	for _, way := range [][2]string{{target, c.Old}, {c.Old, target}} {
		if _, err := g.writes(way[0], way[1]); err != nil {
			return nil, err
		}
	}
	file := filepath.Join(g.gitDir, "gitbox-rebase-todo")
	if e := os.WriteFile(file, []byte(todo.String()), 0o600); e != nil {
		return nil, &Error{Kind: ErrGitFailed, Detail: cut(e.Error())}
	}
	defer os.Remove(file)
	if _, err := g.run(MaxDetailBytes, "update-ref", RewrittenRef(c.Branch, c.Old), c.Old); err != nil {
		return nil, err
	}
	g.env = []string{"GIT_SEQUENCE_EDITOR=cp " + shellQuote(file)}
	args := append(g.identity(id), "-c", "submodule.recurse=false", "-c", "rebase.updateRefs=false", "-c", "rebase.autoSquash=false",
		"-c", "rebase.autoStash=false", "-c", "rebase.missingCommitsCheck=error", "-c", "rebase.abbreviateCommands=false",
		"rebase", "--interactive", "--empty=drop", "--no-rebase-merges", target)
	_, _, rerr := g.runAll(MaxDetailBytes, args...)
	g.env = nil
	if rerr != nil {
		conflicts, err := g.conflicts()
		if err != nil {
			return nil, err
		}
		if len(conflicts) > MaxFiles {
			return nil, &Error{Kind: ErrTooLarge}
		}
		if len(conflicts) > 0 {
			c.Conflicts = conflicts
			return c, nil
		}
		// Stopped for any other reason: leave nothing half done.
		if on, _ := g.rebasing(); on {
			_, _ = g.run(MaxDetailBytes, "rebase", "--abort")
		}
		switch {
		case strings.Contains(rerr.Detail, "would be overwritten") || strings.Contains(rerr.Detail, "unstaged changes") ||
			strings.Contains(rerr.Detail, "uncommitted changes"):
			return nil, &Error{Kind: ErrLocalChanges, Detail: rerr.Detail}
		case noIdentity(rerr.Detail):
			return nil, &Error{Kind: ErrNoIdentity, Detail: rerr.Detail}
		}
		return nil, rerr
	}
	if c.New, err = g.revID("HEAD"); err != nil {
		return nil, err
	}
	if c.New == c.Old {
		return nil, &Error{Kind: ErrNothingToSave, Detail: "nothing changes"}
	}
	return c, nil
}

// shellQuote quotes s for sh, which runs GIT_SEQUENCE_EDITOR.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// kept lists the commits Gitbox kept, newest first (D-064). A ref under
// refs/gitbox/ that Gitbox would not have made, or that does not point
// at a commit, is left out.
func (g *gitRunner) kept() (*Kept, *Error) {
	args := []string{"for-each-ref", "--format=%(refname)%00%(objectname)%00%(objecttype)%00%(committerdate:unix)%00%(contents:subject)"}
	for _, k := range KeptKinds {
		args = append(args, "refs/gitbox/"+k+"/")
	}
	out, cutShort, err := g.runAll(MaxResultBytes/2, args...)
	if err != nil {
		return nil, err
	}
	k := &Kept{Commits: []KeptCommit{}, More: cutShort}
	if cutShort {
		// The last line may be cut part-way.
		if i := strings.LastIndexByte(string(out), '\n'); i >= 0 {
			out = out[:i+1]
		}
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		f := strings.SplitN(line, "\x00", 5)
		if len(f) != 5 || f[2] != "commit" {
			continue
		}
		if _, _, _, ok := ParseKeptRef(f[0]); !ok || !ValidID(f[1]) {
			continue
		}
		t, perr := strconv.ParseInt(f[3], 10, 64)
		if perr != nil || t < 0 {
			t = 0
		}
		if len(k.Commits) == MaxKept {
			k.More = true
			break
		}
		k.Commits = append(k.Commits, KeptCommit{Ref: f[0], ID: f[1], Time: t, Subject: cutText(f[4])})
	}
	sort.SliceStable(k.Commits, func(i, j int) bool { return k.Commits[i].Time > k.Commits[j].Time })
	for i := range k.Commits {
		c := &k.Commits[i]
		out, err := g.run(4096, "rev-list", "--count", c.ID, "--not", "--branches", "--remotes")
		if err != nil {
			return nil, err
		}
		n, perr := strconv.Atoi(strings.TrimSpace(string(out)))
		if perr != nil || n < 0 {
			return nil, &Error{Kind: ErrGitFailed, Detail: "unexpected git rev-list output"}
		}
		c.Only = n
	}
	return k, nil
}

// cutText keeps s within MaxTextBytes, on a UTF-8 boundary.
func cutText(s string) string {
	if len(s) <= MaxTextBytes {
		return s
	}
	s = s[:MaxTextBytes]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// forgetKept deletes the refs of the kept commits named, each only while
// it still points at the commit named. All are checked before any is
// deleted.
func (g *gitRunner) forgetKept(list []KeptCommit) (*Kept, *Error) {
	for _, c := range list {
		id, err := g.revID(c.Ref)
		if err != nil {
			return nil, err
		}
		if id != c.ID {
			return nil, &Error{Kind: ErrBadRevision, Detail: "a kept commit changed or is gone: " + c.Ref}
		}
	}
	done := &Kept{Commits: []KeptCommit{}}
	for _, c := range list {
		if _, err := g.run(4096, "update-ref", "-d", c.Ref, c.ID); err != nil {
			return nil, err
		}
		done.Commits = append(done.Commits, KeptCommit{Ref: c.Ref, ID: c.ID})
	}
	return done, nil
}
