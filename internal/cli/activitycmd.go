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
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// runActivity is `gitbox activity` (PLAN 14.4): what Gitbox changed in
// one workspace, newest first, with where it happened and how far it can
// be undone. It only reads; with no history yet it creates nothing.
func runActivity(opts *Options, cfg *config.Config, env Env) int {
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
		var facts []string
		if e.Branch != "" {
			facts = append(facts, "branch "+oneLine(e.Branch))
		}
		if e.Where == activity.GitHub {
			facts = append(facts, "reached GitHub")
		} else {
			facts = append(facts, "on this computer only")
		}
		switch {
		case e.Stopped:
			facts = append(facts, "stopped part-way, still in progress")
		case e.Reversible == activity.Reversible:
			facts = append(facts, "can be undone")
		case e.Reversible == activity.Partly:
			facts = append(facts, "can be partly undone")
		default:
			facts = append(facts, "cannot be fully undone")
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
	l, err := activity.Open(stateDir, key)
	if err == nil {
		err = l.Add(e)
	}
	if err != nil {
		activityFailed(env)(err)
	}
}
