package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
)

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

// activityFailed reports an entry that could not be kept.
func activityFailed(env Env) func(error) {
	return func(err error) {
		sayf(env.Stderr, "gitbox: the change was made, but it could not be added to the activity history: %v\n", err)
	}
}
