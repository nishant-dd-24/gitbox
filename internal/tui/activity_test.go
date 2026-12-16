package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

func TestActivityTab(t *testing.T) {
	when := time.Date(2026, 12, 1, 9, 5, 0, 0, time.Local)
	ws := &fakeWorkspace{st: status(), log: &gitop.Log{More: true, Commits: []gitop.Commit{
		{ID: strings.Repeat("1", 40), When: when.Unix(), Subject: "Add the parser"},
	}}}
	reads := 0
	entries := []activity.Entry{
		{Time: when, Op: "upload", Summary: "Uploaded main to GitHub", Branch: "main", Where: activity.GitHub, Reversible: activity.No, Undo: "GitHub keeps what was uploaded."},
		{Time: when, Op: "save", Summary: "Saved a checkpoint\x1b]0;x\x07", Where: activity.Local, Reversible: activity.Reversible, Undo: "gitbox git octo/hello revert ID"},
	}
	read := func(limit int) ([]activity.Entry, int, error) {
		reads++
		if limit != activityEntries {
			t.Errorf("asked for %d entries", limit)
		}
		return entries, 2, nil
	}
	hn := newHarness(t, Options{App: ws, Level: config.Beginner, LevelChosen: true, Activity: read}, 80, 24)
	if reads != 0 {
		t.Fatal("the activity was read before it was shown")
	}
	hn.press("2")
	hn.has("Checkpoints on main", "111111111111", "2026-12-01 09:05", "Add the parser", "Older checkpoints are not shown",
		"What Gitbox changed", "Uploaded main to GitHub", "branch main · reached GitHub · cannot be fully undone",
		"Why not: GitHub keeps what was uploaded.", "on this computer only · can be undone", "Undo: gitbox git",
		`Saved a checkpoint\x1b]0;x\x07`, "2 entries in the history could not be read")
	if got := ws.did[len(ws.did)-1]; got != fmt.Sprintf("history HEAD %d", activityCheckpoints) {
		t.Errorf("did %q", got)
	}
	// Moving between tabs reads it again only when something changed.
	hn.press("1", "2")
	if reads != 1 {
		t.Fatalf("read %d times", reads)
	}
	hn.press("r")
	if reads != 2 {
		t.Fatal("r did not read it again")
	}
	ws.cpPlan = cpPlan()
	hn.press("1", "c", "enter", "enter", "2")
	if reads != 3 {
		t.Fatal("not read again after a checkpoint")
	}
	// Scrolling.
	hn.press("down", "down")
	hn.has("… 2 lines above")
	hn.press("up", "up", "up")
	hn.lacks("lines above")
}

func TestActivityProblems(t *testing.T) {
	ws := &fakeWorkspace{st: status(), logErr: errors.New("helper failed")}
	read := func(int) ([]activity.Entry, int, error) { return nil, 0, errors.New("permission denied") }
	hn := newHarness(t, Options{App: ws, Level: config.Beginner, LevelChosen: true, Activity: read}, 80, 24)
	hn.press("2")
	hn.has("Gitbox could not read the workspace.", "helper failed", "The history of changes could not be read: permission denied")

	ws = &fakeWorkspace{st: &gitop.Status{Branch: "main"}}
	hn = newHarness(t, Options{App: ws, Level: config.Beginner, LevelChosen: true}, 80, 24)
	hn.press("2")
	hn.has("No checkpoints yet.", "Nothing recorded yet.")
	for _, d := range ws.did {
		if strings.HasPrefix(d, "history") {
			t.Error("the history of a branch with no checkpoint was read")
		}
	}

	hn = newHarness(t, Options{Level: config.Beginner, LevelChosen: true, Blocked: []string{"x"}}, 80, 24)
	hn.press("2")
	hn.lacks("Reading the activity")
}
