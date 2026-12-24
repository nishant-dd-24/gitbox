//go:build !windows

package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/trusted"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// runActivity is `gitbox activity` (PLAN 14.4): what Gitbox changed in
// one workspace, newest first, with where it happened and how far it can
// be undone. It only reads; with no history yet it creates nothing.
func runActivity(opts *Options, cfg *config.Config, env Env) int {
	if opts.ModeName() == ModeTrusted {
		return runTrustedActivity(opts, cfg, env)
	}
	key, err := repoKey(opts.Repo)
	if err == nil {
		var entries []activity.Entry
		var bad int
		if entries, bad, err = readActivity(cfg, key, opts.ActivityLimit); err == nil {
			showActivity(env, opts.Repo, entries, bad)
			return ExitOK
		}
	}
	sayf(env.Stderr, "gitbox: %v\n", err)
	return ExitFailure
}

// runTrustedActivity is `gitbox activity --mode trusted PATH`: the
// history of a repository on this computer. Like the rest of activity it
// only reads: the folder is opened with Trusted Mode's checks and never
// locked.
func runTrustedActivity(opts *Options, cfg *config.Config, env Env) int {
	mgr, err := workspace.NewManager(cfg.WorkspaceRoot)
	var r *trusted.Repo
	if err == nil {
		home, _ := os.UserHomeDir()
		r, err = trusted.Open(opts.TrustedPath, trusted.Places{Home: home, WorkspaceRoot: mgr.Root, StateDir: mgr.StateDir})
	}
	if err != nil {
		sayf(env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
		return ExitFailure
	}
	defer r.Close()
	entries, bad, err := readTrustedActivity(mgr.StateDir, recovery.TrustedKey(r.Dev, r.Ino, r.Path), opts.ActivityLimit)
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitFailure
	}
	showActivity(env, r.Path, entries, bad)
	return ExitOK
}

// noteActivity adds e, timed now, to the history of workspace key. Like
// openActivity, it reports a failure and never undoes what was done.
func noteActivity(stateDir, key string, e activity.Entry, env Env) {
	e.Time = time.Now().UTC()
	open := activity.Open
	if isTrustedKey(key) {
		open, key = activity.OpenTrusted, strings.TrimPrefix(key, recovery.TrustedPrefix)
	}
	l, err := open(stateDir, key)
	if err == nil {
		err = l.Add(e)
	}
	if err != nil {
		activityFailed(env)(err)
	}
}

func readActivity(cfg *config.Config, key string, limit int) ([]activity.Entry, int, error) {
	mgr, err := workspace.NewManager(cfg.WorkspaceRoot)
	if err != nil {
		return nil, 0, err
	}
	if _, err := os.Lstat(filepath.Join(mgr.StateDir, "activity")); errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	l, err := activity.Open(mgr.StateDir, key)
	if err != nil {
		return nil, 0, err
	}
	if limit == 0 {
		limit = 30
	}
	return l.List(limit)
}

// openActivity is the history that runGit records changes in. A history
// that cannot be kept is reported, and the change goes ahead without it:
// the recovery snapshot, not this history, is what makes a change safe
// (D-063).
func openActivity(cfg *config.Config, repo string, env Env) *activity.Log {
	key, err := repoKey(repo)
	var mgr *workspace.Manager
	if err == nil {
		mgr, err = workspace.NewManager(cfg.WorkspaceRoot)
	}
	var l *activity.Log
	if err == nil {
		l, err = activity.Open(mgr.StateDir, key)
	}
	if err != nil {
		sayf(env.Stderr, "gitbox: changes will not be added to the activity history: %v\n", err)
		return nil
	}
	return l
}
