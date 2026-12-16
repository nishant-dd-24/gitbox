package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/nishant-dd-24/gitbox/internal/config"
)

type fakeRecovery struct {
	st       *RecoveryState
	err      error
	did      []string
	restErr  error
	details  []string
	discards int
}

func (f *fakeRecovery) State() (*RecoveryState, error) {
	f.did = append(f.did, "state")
	return f.st, f.err
}

func (f *fakeRecovery) Details(id string) ([]string, error) {
	f.did = append(f.did, "details "+id)
	return f.details, nil
}

func (f *fakeRecovery) Restore(id string) (string, error) {
	f.did = append(f.did, "restore "+id)
	return "/home/u/restored/octo-hello-" + id, f.restErr
}

func (f *fakeRecovery) Discard(id string) error {
	f.did = append(f.did, "discard "+id)
	f.discards++
	f.st.Snapshots = f.st.Snapshots[1:]
	return nil
}

func recState() *RecoveryState {
	when := time.Date(2026, 12, 2, 10, 30, 0, 0, time.Local)
	return &RecoveryState{
		Interrupted: []string{"A session that started 2026-12-02 10:00 ended without finishing; its work was kept."},
		Snapshots: []Snapshot{
			{ID: "20261202T103000-a1b2c3d4", When: when, Why: WhyInterrupted, Summary: "3 files, 2 KiB, main", Usable: true},
			{ID: "20261202T090000-e5f6a7b8", When: when.Add(-90 * time.Minute), Why: "taken before a Git operation", Summary: "1 file, 10 B, main", Usable: true},
			{ID: "20261201T090000-deadbeef", Problem: "manifest unreadable"},
		},
	}
}

func TestRecoveryNoticeAndList(t *testing.T) {
	rec := &fakeRecovery{st: recState(), details: []string{"src/a.go  1 KiB", "Left out: .env (looks like a secret)"}}
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status()}, Level: config.Beginner, LevelChosen: true, Explain: true, Recovery: rec}, 80, 24)
	hn.has("Work from an interrupted session is kept. R reviews it.")
	hn.press("R")
	hn.has("Recovery snapshots", "Restoring writes into a new folder", "ended without finishing",
		"2026-12-02 10:30", WhyInterrupted, "3 files, 2 KiB, main", "taken before a Git operation",
		"20261201T090000-deadbeef", "cannot be used: manifest unreadable", "enter look", "x discard")
	hn.press("enter")
	hn.has("src/a.go  1 KiB", "Left out: .env", "esc back")
	if got := rec.did[len(rec.did)-1]; got != "details 20261202T103000-a1b2c3d4" {
		t.Errorf("did %q", got)
	}
	hn.press("esc", "esc")
	hn.has("Changed files")
	// The notice is shown once, not on every reading.
	hn.m.notice = ""
	hn.press("R", "r", "esc")
	if hn.m.notice != "" {
		t.Errorf("notice %q", hn.m.notice)
	}
}

func TestRecoveryRestore(t *testing.T) {
	rec := &fakeRecovery{st: recState()}
	ws := &fakeWorkspace{st: status()}
	hn := newHarness(t, Options{App: ws, Level: config.Beginner, LevelChosen: true, Recovery: rec}, 100, 24)
	hn.press("R", "down", "down", "s")
	for _, d := range rec.did {
		if strings.HasPrefix(d, "restore") {
			t.Fatal("an unreadable snapshot was restored")
		}
	}
	hn.press("up", "s")
	hn.has("Restored 20261202T090000-e5f6a7b8 into", "Nothing in the workspace was changed")
	hn.press("space")
	hn.lacks("Restored")
	rec.restErr = errors.New("destination exists")
	hn.press("s")
	hn.has("That did not work.", "destination exists")
}

func TestRecoveryDiscardAsksForTheID(t *testing.T) {
	rec := &fakeRecovery{st: recState()}
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status()}, Level: config.Beginner, LevelChosen: true, Recovery: rec}, 100, 24)
	hn.press("R", "x")
	hn.has("Discard 20261202T103000-a1b2c3d4? It cannot be brought back.", "Type a1b2c3d4 to discard it")
	hn.press("enter")
	hn.press("e", "5", "enter")
	if rec.discards != 0 {
		t.Fatal("discarded without the right id")
	}
	hn.press("esc")
	hn.has("Not discarded")
	hn.press("x")
	hn.send(tea.PasteMsg{Content: "a1b2c3d4"})
	hn.press("enter")
	if rec.discards != 1 {
		t.Fatalf("discards %d", rec.discards)
	}
	hn.has("Discarded recovery snapshot 20261202T103000-a1b2c3d4.")
	hn.press("enter")
	hn.lacks("20261202T103000-a1b2c3d4")
}

func TestRecoveryFromPaletteAndProblems(t *testing.T) {
	rec := &fakeRecovery{err: errors.New("permission denied")}
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status()}, Level: config.Beginner, LevelChosen: true, Recovery: rec}, 80, 24)
	hn.lacks("interrupted session")
	hn.press(":")
	for _, r := range "restore a snapshot" {
		hn.press(string(r))
	}
	hn.press("enter")
	hn.has("On the workbench the key is R.")
	hn.press("enter")
	hn.has("The recovery snapshots could not be read.", "permission denied")

	rec = &fakeRecovery{st: &RecoveryState{}}
	hn = newHarness(t, Options{App: &fakeWorkspace{st: status()}, Level: config.Beginner, LevelChosen: true, Recovery: rec}, 80, 24)
	hn.press("R")
	hn.has("No recovery snapshots of this workspace.")

	// With no recovery, or with the host check failed, R does nothing.
	hn = newHarness(t, Options{App: &fakeWorkspace{st: status()}, Level: config.Beginner, LevelChosen: true}, 80, 24)
	hn.press("R")
	hn.has("Changed files")
	rec = &fakeRecovery{st: recState()}
	hn = newHarness(t, Options{App: &fakeWorkspace{st: status()}, Level: config.Beginner, LevelChosen: true, Recovery: rec, Blocked: []string{"no bwrap"}}, 80, 24)
	hn.press("R")
	if len(rec.did) != 0 {
		t.Fatalf("did %v", rec.did)
	}
}
