package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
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

// readTrustedActivity reads a Trusted repository's history; with none
// yet it creates nothing.
func readTrustedActivity(stateDir, key string, limit int) ([]activity.Entry, int, error) {
	if _, err := os.Lstat(filepath.Join(stateDir, activity.TrustedDir)); errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	l, err := activity.OpenTrusted(stateDir, key)
	if err != nil {
		return nil, 0, err
	}
	if limit == 0 {
		limit = 30
	}
	return l.List(limit)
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

func showActivity(env Env, repo string, entries []activity.Entry, bad int) {
	w := env.Stdout
	if len(entries) == 0 {
		sayf(w, "Nothing recorded yet for %s. Gitbox records each change it makes from now on.\n", oneLine(repo))
	} else {
		sayf(w, "What Gitbox changed in %s, newest first:\n", oneLine(repo))
	}
	for _, e := range entries {
		sayln(w, "")
		sayf(w, "%s  %s\n", e.Time.Local().Format("2006-01-02 15:04"), oneLine(e.Summary))
		facts := app.ActivityFacts(e)
		for i, f := range facts {
			facts[i] = oneLine(f)
		}
		sayln(w, wrap(strings.Join(facts, " · "), "    ", 78))
		if len(e.Files) > 0 {
			files := make([]string, len(e.Files))
			for i, f := range e.Files {
				files[i] = oneLine(f)
			}
			line := "Files: " + strings.Join(files, ", ")
			if e.MoreFiles > 0 {
				line += ", and " + count(e.MoreFiles, "more file")
			}
			sayln(w, wrap(line, "    ", 78))
		}
		if e.Undo != "" {
			label := "Undo: "
			if e.Reversible == activity.No {
				label = "Why not: "
			}
			sayln(w, wrap(label+oneLine(e.Undo), "    ", 78))
		}
	}
	if bad > 0 {
		if bad == 1 {
			sayln(env.Stderr, "gitbox: 1 entry in the history could not be read and was left out.")
		} else {
			sayf(env.Stderr, "gitbox: %d entries in the history could not be read and were left out.\n", bad)
		}
	}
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

// activityFailed reports an entry that could not be kept.
func activityFailed(env Env) func(error) {
	return func(err error) {
		sayf(env.Stderr, "gitbox: the change was made, but it could not be added to the activity history: %v\n", err)
	}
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
