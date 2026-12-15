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
	"strconv"
	"strings"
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
func Main(args []string) int {
	if len(args) != 0 {
		fmt.Fprintln(os.Stderr, "gitbox __gitop: no arguments are taken")
		return 125
	}
	res := Run("/workspace", os.Stdin)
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
func Run(dir string, in io.Reader) *Result {
	req, err := ParseRequest(in)
	if err != nil {
		return fail(ErrBadRequest, err.Error())
	}
	g, res := open(dir)
	if res != nil {
		return res
	}
	r := &Result{Version: Version}
	var oerr *Error
	switch req.Op {
	case OpStatus:
		r.Status, oerr = g.status()
	case OpLog:
		r.Log, oerr = g.log(req.Rev, req.Limit)
	case OpBranches:
		r.Branches, oerr = g.branches()
	case OpDiff:
		r.Diff, oerr = g.diff(req.Staged, req.Rev, req.Paths)
	case OpCommit:
		r.Commit, oerr = g.commit(req.Message, req.Paths, req.Identity)
	}
	if oerr != nil {
		return &Result{Version: Version, Error: oerr}
	}
	return r
}

func fail(kind, detail string) *Result {
	if len(detail) > MaxDetailBytes {
		detail = detail[:MaxDetailBytes]
	}
	return &Result{Version: Version, Error: &Error{Kind: kind, Detail: detail}}
}

type gitRunner struct {
	bin, dir string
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
	return &gitRunner{bin: bin, dir: dir}, nil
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
	c := exec.Command(g.bin, append(append(append([]string(nil), gitConfig...), "-C", g.dir), args...)...)
	c.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "GIT_PAGER=cat",
		// A path is a name, never pathspec magic such as ":(glob)" or ":!".
		"GIT_LITERAL_PATHSPECS=1", "GIT_EDITOR=true")
	var out bytes.Buffer
	var errb strings.Builder
	lim := &limited{w: &out, n: max}
	c.Stdout, c.Stderr = lim, &limited{w: &errb, n: MaxDetailBytes}
	if err := c.Run(); err != nil {
		detail := strings.TrimSpace(errb.String())
		if detail == "" {
			detail = err.Error()
		}
		return nil, false, &Error{Kind: ErrGitFailed, Detail: "git " + opName(args) + ": " + detail}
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
				s.Upstream = f[2]
			case "branch.ab":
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
	return s, nil
}

func (g *gitRunner) log(rev string, limit int) (*Log, *Error) {
	if rev == "" {
		rev = "HEAD"
	}
	if _, err := g.run(4096, "rev-parse", "--verify", "-q", "--end-of-options", rev+"^{commit}"); err != nil {
		if rev == "HEAD" {
			return &Log{Commits: []Commit{}}, nil // no commit yet
		}
		return nil, &Error{Kind: ErrBadRevision}
	}
	out, err := g.run(MaxResultBytes/2, "log", "-z", "--no-color", "--max-count="+strconv.Itoa(limit+1),
		"--format=%H%x00%P%x00%an%x00%ae%x00%at%x00%s", "--end-of-options", rev, "--")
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
		c := Commit{ID: f[i], Parents: []string{}, Author: f[i+2], Email: f[i+3], When: when, Subject: f[i+5]}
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

func (g *gitRunner) diff(staged bool, rev string, paths []string) (*Diff, *Error) {
	args := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames"}
	if staged {
		args = append(args, "--cached")
	}
	if rev != "" {
		if _, err := g.run(4096, "rev-parse", "--verify", "-q", "--end-of-options", rev+"^{commit}"); err != nil {
			return nil, &Error{Kind: ErrBadRevision}
		}
	}
	var revArgs []string
	if rev != "" {
		revArgs = []string{"--end-of-options", rev}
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

// commit records exactly paths, as they are in the working tree, with
// message. Anything else already staged stays staged and is not
// recorded. Hooks run: they are the project's own and run in the sandbox.
func (g *gitRunner) commit(message string, paths []string, id *Identity) (*Saved, *Error) {
	if out, err := g.run(MaxResultBytes/4, "diff", "--name-only", "-z", "--diff-filter=U"); err != nil {
		return nil, err
	} else if len(out) > 0 {
		return nil, &Error{Kind: ErrConflict}
	}
	tail := append([]string{"--"}, paths...)
	// Stage each path as it is in the working tree, so commit --only can
	// take new files, and deletions whose name is already gone from the
	// index (a rename's old path) are recorded too.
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
			return nil, err
		}
	}
	if len(gone) > 0 {
		if _, err := g.run(4096, append([]string{"rm", "--cached", "--quiet", "--ignore-unmatch", "--"}, gone...)...); err != nil {
			return nil, err
		}
	}
	if out, err := g.run(MaxResultBytes/4, append([]string{"diff", "--cached", "--name-only", "-z", "--no-renames"}, tail...)...); err != nil {
		return nil, err
	} else if len(out) == 0 {
		return nil, &Error{Kind: ErrNothingToSave}
	}
	commit := []string{"commit", "--quiet", "--only", "--no-edit", "--cleanup=strip", "-m", message}
	// The repository's own identity wins; the user's is the fallback.
	if id != nil {
		if _, err := g.run(4096, "config", "--get", "user.email"); err != nil {
			commit = append([]string{"-c", "user.name=" + id.Name, "-c", "user.email=" + id.Email}, commit...)
		}
	}
	_, err := g.run(MaxDetailBytes, append(commit, tail...)...)
	if err != nil {
		d := err.Detail
		switch {
		case strings.Contains(d, "tell me who you are") || strings.Contains(d, "unable to auto-detect email") || strings.Contains(d, "empty ident") || strings.Contains(d, "auto-detection is disabled"):
			return nil, &Error{Kind: ErrNoIdentity, Detail: d}
		case strings.Contains(d, "nothing to commit") || strings.Contains(d, "no changes added to commit") || strings.Contains(d, "nothing added to commit"):
			return nil, &Error{Kind: ErrNothingToSave}
		}
		return nil, err
	}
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
