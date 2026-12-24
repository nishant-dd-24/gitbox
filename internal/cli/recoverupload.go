//go:build !windows

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/broker"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/trusted"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// runRecoverUpload implements `gitbox recover upload ID` (PLAN 12.7,
// D-052): the user reviews what would be uploaded, confirms by typing the
// snapshot id, and an upload session creates the recovery branch. The
// local snapshot is kept whatever happens.
func runRecoverUpload(ctx context.Context, opts *Options, cfg *config.Config, env Env) int {
	failf := func(format string, a ...any) int {
		sayf(env.Stderr, "gitbox: "+format+"\n", a...)
		return ExitFailure
	}
	mgr, err := workspace.NewManager(cfg.WorkspaceRoot)
	if err != nil {
		return failf("%v", err)
	}
	stores, err := recovery.AllStores(mgr.StateDir)
	if err != nil {
		return failf("%v", err)
	}
	key, in, err := findSnapshot(stores, opts.Recover.ID)
	if err != nil {
		return failf("%v", err)
	}
	if in.Status != recovery.StatusOK {
		return failf("snapshot %s is %s (%s); it cannot be uploaded", in.ID, in.Status, in.Problem)
	}
	st := stores[key]
	u, err := recovery.PlanUpload(st, in.Manifest)
	if err == nil {
		err = uploadTarget(mgr.StateDir, key, u)
	}
	if err != nil {
		return failf("cannot upload snapshot %s: %v", in.ID, err)
	}
	// Everything that can refuse, before the user is asked anything.
	so := *opts
	so.Repo = u.Repo
	p, done, code := prepareSession(ctx, &so, cfg, env)
	if p == nil {
		return code
	}
	defer done()
	showUpload(u, env.Stdout)
	if !confirmUpload(u, env) {
		return failf("not confirmed; nothing was uploaded")
	}
	parent := filepath.Join(mgr.StateDir, "uploads")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return failf("%v", err)
	}
	tmp, err := os.MkdirTemp(parent, in.ID+"-")
	if err != nil {
		return failf("%v", err)
	}
	defer os.RemoveAll(tmp)
	stage := filepath.Join(tmp, "upload")
	if err := u.Stage(st, stage); err != nil {
		return failf("preparing the upload: %v; nothing was uploaded", err)
	}
	p.Upload = &session.Upload{Dir: stage, Grant: broker.Grant{Ref: u.Ref, Old: strings.Repeat("0", len(u.Commit)), New: string(u.Commit)}}
	code, err = session.Run(ctx, *p)
	kept := fmt.Sprintf("The snapshot is kept on this computer; see 'gitbox recover show %s'.", in.ID)
	if err != nil {
		code = sessionResult(env, code, err)
		sayf(env.Stderr, "gitbox: the upload did not complete. %s\n", kept)
		return code
	}
	branch := u.Branch()
	switch code {
	case recovery.PushDone:
		sayf(env.Stdout, "Snapshot %s is on GitHub as branch %s of %s (commit %s).\nGitbox never merges it. %s\n", in.ID, branch, u.Repo, u.Commit[:12], kept)
		noteActivity(mgr.StateDir, key, activity.Entry{Op: "recover-upload",
			Summary: fmt.Sprintf("Uploaded recovery snapshot %s to GitHub as the new branch %s.", in.ID, branch),
			Branch:  branch, After: string(u.Commit), Where: activity.GitHub, Reversible: activity.No,
			Undo: "Others may already have it. The branch can be deleted on GitHub; Gitbox never merges it."}, env)
		return ExitOK
	case recovery.PushAlready:
		sayf(env.Stdout, "Snapshot %s was already uploaded as branch %s of %s; nothing changed.\n", in.ID, branch, u.Repo)
		return ExitOK
	case recovery.PushExists:
		return failf("branch %s of %s already exists with other contents; it was left as it is and nothing was uploaded. %s", branch, u.Repo, kept)
	}
	return failf("the upload did not complete (status %d). %s", code, kept)
}

// showUpload is the review: the branch, the commit, every file that
// goes and every file that does not, and why.
func showUpload(u *recovery.Upload, w io.Writer) {
	sayf(w, "Upload snapshot %s to a new branch of %s on GitHub:\n", u.Snapshot, u.Repo)
	sayf(w, "  branch   %s\n", u.Branch())
	if u.Base != "" {
		sayf(w, "  parent   %s (the commit the session started from)\n", u.Base)
	} else {
		sayln(w, "  parent   none (the session had no commit)")
	}
	sayf(w, "  commit   %s\n", u.Commit)
	sayf(w, "Files that will be uploaded (%d):\n", len(u.Files))
	for _, f := range u.Files {
		if f.Type == "symlink" {
			sayf(w, "  link  %s -> %s\n", textsafe.Line(f.Path, 0), textsafe.Line(f.Link, 0))
			continue
		}
		sayf(w, "  %s  %8s  %s\n", f.Mode, humanBytes(f.Size), textsafe.Line(f.Path, 0))
	}
	if len(u.Left) > 0 {
		sayf(w, "Left out (%d); any that the parent commit has will show as deleted on the branch:\n", len(u.Left))
		for _, l := range u.Left {
			sayf(w, "  %s: %s\n", textsafe.Line(l.Path, 0), l.Why)
		}
	}
	sayf(w, "Everyone who can read %s on GitHub can read this branch. Gitbox never merges it.\n", u.Repo)
	sayf(w, "Review it with 'gitbox recover diff %s'.\n", u.Snapshot)
}

// confirmUpload asks for the snapshot id; anything else, or no answer,
// cancels.
func confirmUpload(u *recovery.Upload, env Env) bool {
	sayf(env.Stdout, "Type the snapshot id to upload it: ")
	line, err := bufio.NewReader(env.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	return strings.TrimSpace(line) == u.Snapshot
}

// uploadTarget sets where a snapshot of a Trusted Mode repository goes:
// its manifest names the folder, and the GitHub repository is the one the
// user confirmed when Gitbox first opened it (D-074, D-075). The upload
// itself is the same sandboxed session as for a workspace's snapshot: it
// rebuilds the commit from the snapshot alone and never reads the folder.
func uploadTarget(stateDir, key string, u *recovery.Upload) error {
	if !isTrustedKey(key) {
		return nil
	}
	entries, err := trusted.Registry{StateDir: stateDir}.Entries()
	if err != nil {
		return err
	}
	for _, e := range entries {
		if recovery.TrustedPrefix+recovery.TrustedKey(e.Dev, e.Ino, e.Path) != key {
			continue
		}
		if e.GitHub == "" {
			return fmt.Errorf("it is a copy of %s, which has no GitHub repository (its origin is not on GitHub); restore it with 'gitbox recover restore %s' instead", textsafe.Line(e.Path, 300), u.Snapshot)
		}
		u.Repo = e.GitHub
		return nil
	}
	return fmt.Errorf("it is a copy of a repository on this computer (Trusted Mode) that Gitbox no longer knows; open the folder once with 'gitbox --mode trusted PATH' and try again, or restore it with 'gitbox recover restore %s'", u.Snapshot)
}
