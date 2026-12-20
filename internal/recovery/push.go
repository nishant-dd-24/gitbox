package recovery

import (
	"bytes"
	"encoding/json"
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

	"github.com/nishant-dd-24/gitbox/internal/gitobj"
)

// Exit statuses of __recoverpush.
const (
	PushDone    = 0   // the branch was created
	PushAlready = 3   // the branch already holds this commit
	PushExists  = 4   // the branch exists with something else; nothing was pushed
	PushFailed  = 125 // anything else; nothing is known to have been pushed
)

var pushRemoteRE = regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]{1,5}/[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}\.git$`)

// maxPlanBytes bounds plan.json.
const maxPlanBytes = 64 << 20

// PushMain is `__recoverpush REMOTE DIR`, run in the sandbox of an upload
// session: it rebuilds the planned commit from DIR in a new repository
// and pushes it to its recovery branch.
func PushMain(args []string) int {
	if len(args) != 2 || !pushRemoteRE.MatchString(args[0]) {
		fmt.Fprintln(os.Stderr, "gitbox: __recoverpush: bad arguments")
		return PushFailed
	}
	work, err := os.MkdirTemp("", "gitbox-upload-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "gitbox: %v\n", err)
		return PushFailed
	}
	defer os.RemoveAll(work)
	code, err := push(args[0], args[1], work, os.Stdout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gitbox: %v\n", err)
	}
	return code
}

func readPlan(dir string) (*uploadPlan, error) {
	f, err := os.Open(filepath.Join(dir, "plan.json"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxPlanBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxPlanBytes {
		return nil, errors.New("plan.json is too large")
	}
	var p uploadPlan
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("plan.json: %w", err)
	}
	ok := p.Version == 1 && recoveryRefRe.MatchString(p.Ref) && gitobj.Valid(p.Tree) && gitobj.Valid(p.Commit) &&
		(p.Base == "" || gitobj.Valid(p.Base)) && len(p.Files) > 0 && strings.HasSuffix(p.Message, "\n")
	for _, f := range p.Files {
		ok = ok && gitobj.Valid(f.ID) && f.Path != "" && !strings.ContainsAny(string(f.Path), "\x00\n") &&
			(f.Mode == gitobj.ModeFile || f.Mode == gitobj.ModeExec || f.Mode == gitobj.ModeSymlink)
	}
	if !ok {
		return nil, errors.New("plan.json is not a valid upload plan")
	}
	return &p, nil
}

// push does the work of PushMain in the empty directory work.
func push(remote, dir, work string, out io.Writer) (int, error) {
	p, err := readPlan(dir)
	if err != nil {
		return PushFailed, err
	}
	home := filepath.Join(work, "home")
	repo := filepath.Join(work, "repo")
	if err := os.Mkdir(home, 0o700); err != nil {
		return PushFailed, err
	}
	date := "@" + strconv.FormatInt(p.Time, 10) + " +0000"
	// No configuration but our own: the sandbox's git config files,
	// hooks and templates play no part.
	env := []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0", "GIT_DIR=" + repo, "GIT_INDEX_FILE=" + filepath.Join(work, "index"),
		"GIT_AUTHOR_NAME=" + Identity.Name, "GIT_AUTHOR_EMAIL=" + Identity.Email, "GIT_AUTHOR_DATE=" + date,
		"GIT_COMMITTER_NAME=" + Identity.Name, "GIT_COMMITTER_EMAIL=" + Identity.Email, "GIT_COMMITTER_DATE=" + date,
	}
	git := func(stdin []byte, args ...string) (string, error) {
		args = append([]string{"-c", "core.hooksPath=/dev/null", "-c", "init.templateDir="}, args...)
		c := exec.Command("git", args...)
		c.Dir, c.Env = work, env
		c.Stdin = bytes.NewReader(stdin)
		var stdout, stderr bytes.Buffer
		c.Stdout, c.Stderr = &stdout, &stderr
		if err := c.Run(); err != nil {
			return "", fmt.Errorf("git %s: %v: %s", args[4], err, strings.TrimSpace(stderr.String()))
		}
		return strings.TrimSpace(stdout.String()), nil
	}
	if _, err := git(nil, "init", "-q", "--bare", "--object-format=sha1", repo); err != nil {
		return PushFailed, err
	}
	if _, err := git(nil, "remote", "add", "origin", remote); err != nil {
		return PushFailed, err
	}
	// Has the branch been uploaded already?
	have, err := git(nil, "ls-remote", "origin", p.Ref)
	if err != nil {
		return PushFailed, err
	}
	if have != "" {
		if strings.HasPrefix(have, p.Commit+"\t") {
			fmt.Fprintf(out, "already uploaded: %s\n", strings.TrimPrefix(p.Ref, "refs/heads/"))
			return PushAlready, nil
		}
		return PushExists, errors.New("the recovery branch already exists with other contents; nothing was pushed")
	}
	// The blobs, each checked against the plan.
	var paths, info bytes.Buffer
	for _, f := range p.Files {
		paths.WriteString(filepath.Join(dir, "blobs", f.ID) + "\n")
		fmt.Fprintf(&info, "%s %s\t%s\x00", f.Mode, f.ID, f.Path)
	}
	ids, err := git(paths.Bytes(), "hash-object", "-w", "--no-filters", "--stdin-paths")
	if err != nil {
		return PushFailed, err
	}
	got := strings.Split(ids, "\n")
	for i, f := range p.Files {
		if i >= len(got) || got[i] != f.ID {
			return PushFailed, fmt.Errorf("file %d of the plan does not match its contents", i+1)
		}
	}
	if _, err := git(info.Bytes(), "update-index", "-z", "--add", "--index-info"); err != nil {
		return PushFailed, err
	}
	tree, err := git(nil, "write-tree")
	if err != nil {
		return PushFailed, err
	}
	if tree != p.Tree {
		return PushFailed, fmt.Errorf("git built tree %s, not the planned %s", tree, p.Tree)
	}
	args := []string{"commit-tree", tree}
	if p.Base != "" {
		// The parent must be here for commit-tree and for the push to
		// know what GitHub already has. A shallow fetch of one commit
		// is enough; fall back to the branches if GitHub refuses it.
		if _, err := git(nil, "fetch", "-q", "--no-tags", "--depth=1", "origin", p.Base); err != nil {
			if _, err2 := git(nil, "fetch", "-q", "--no-tags", "origin", "+refs/heads/*:refs/remotes/origin/*"); err2 != nil {
				return PushFailed, fmt.Errorf("fetching the base commit: %v", err)
			}
		}
		if _, err := git(nil, "cat-file", "-e", p.Base+"^{commit}"); err != nil {
			return PushFailed, fmt.Errorf("the base commit %s is not on GitHub (it was never uploaded, or it is gone)", p.Base)
		}
		args = append(args, "-p", p.Base)
	}
	commit, err := git([]byte(p.Message), args...)
	if err != nil {
		return PushFailed, err
	}
	if commit != p.Commit {
		return PushFailed, fmt.Errorf("git built commit %s, not the planned %s", commit, p.Commit)
	}
	if _, err := git(nil, "push", "-q", "--no-verify", "origin", commit+":"+p.Ref); err != nil {
		return PushFailed, err
	}
	u, _ := url.Parse(remote)
	fmt.Fprintf(out, "uploaded %s to %s\n", strings.TrimPrefix(p.Ref, "refs/heads/"), strings.TrimSuffix(u.Path[1:], ".git"))
	return PushDone, nil
}
