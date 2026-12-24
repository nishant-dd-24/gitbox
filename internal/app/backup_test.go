package app

import (
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

func TestBackupWords(t *testing.T) {
	at := time.Date(2026, 12, 24, 14, 32, 0, 0, time.Local)
	in := func(s BackupState) BackupState {
		s.Repo, s.Editor = "octo/StudentWeb", "Visual Studio"
		return s
	}
	for name, c := range map[string]struct {
		s    BackupState
		safe bool
		want string
	}{
		"not set up":   {in(BackupState{}), false, "not set up here to sign in"},
		"nobody":       {in(BackupState{CanSign: true}), false, "Nobody is signed in to GitHub, so nothing is backed up"},
		"ran out":      {in(BackupState{CanSign: true, Time: at}), false, "any more. It has your work as it was at 14:32"},
		"locked":       {in(BackupState{CanSign: true, Time: at, Why: "Gitbox signed out of GitHub at 14:33, because Windows was locked."}), false, "was locked. GitHub has your work as it was at 14:32; what came later is only on this PC."},
		"locked first": {in(BackupState{CanSign: true, Why: "Gitbox signed out of GitHub at 14:33."}), false, "at 14:33. What you do here is only on this PC."},
		"back again":   {in(BackupState{Account: "a", Time: at, Why: "Gitbox signed out of GitHub at 14:33."}), true, "Backed up to GitHub at 14:32."},
		"first":        {in(BackupState{Account: "a"}), false, "is backing up your work"},
		"all":          {in(BackupState{Account: "a", Time: at, All: true}), true, "Everything you had at 14:32 is on GitHub."},
		"backup":       {in(BackupState{Account: "a", Time: at}), true, "Backed up to GitHub at 14:32."},
		"typing":       {in(BackupState{Account: "a", Time: at, Unsaved: []string{"a", "b", "c", "d", "e"}}), true, "at 14:32, with what is not saved in Visual Studio (a, b, c and 2 more)."},
		"left":         {in(BackupState{Account: "a", Time: at, Left: []string{".env: it looks like it holds a secret"}}), true, "Only on this PC: .env: it looks like it holds a secret."},
		"yesterday's":  {in(BackupState{CanSign: true, Before: at}), false, "Nobody is signed in to GitHub, so there is no new backup. GitHub had the work in this folder as it was on 24 Dec 2026, 14:32; what came later is only on this PC."},
		"no new one":   {in(BackupState{Account: "a", Before: at, Trouble: "it is full"}), false, "no new backup of your work on GitHub yet: it is full. GitHub had"},
		"a new one":    {in(BackupState{Account: "a", Before: at.AddDate(0, 0, -1), Time: at}), true, "Backed up to GitHub at 14:32."},
		"never worked": {in(BackupState{Account: "a", Trouble: "Gitbox cannot reach GitHub."}), false, "no backup of your work on GitHub yet: Gitbox cannot reach GitHub. Gitbox tries again"},
		"no more":      {in(BackupState{Account: "a", Time: at, Trouble: "it is full"}), false, "as it was at 14:32. The backup after that did not work: it is full. Gitbox tries again"},
	} {
		if got := strings.Join(c.s.Words(), " "); !strings.Contains(got, c.want) || c.s.Safe() != c.safe {
			t.Errorf("%s: safe %v, %q", name, c.s.Safe(), got)
		}
	}
	e := EarlierBackup{Time: at, Branch: "main", Unsaved: []string{"Site.css"}}
	if got := e.Words("Visual Studio"); !strings.Contains(got, "from 24 Dec 2026, 14:32 that is not in this folder") || !strings.Contains(got, "on main, and has what was not saved in Visual Studio (Site.css).") {
		t.Errorf("an earlier one: %q", got)
	}
	e.Here = true
	if got := e.Words("Visual Studio"); !strings.HasPrefix(got, "Gitbox was cut off here after 24 Dec 2026, 14:32, while Site.css had typing") {
		t.Errorf("one from here: %q", got)
	}
	if got := Brought(&gitop.Moved{Branch: "main-2"}); !strings.Contains(got, "on main-2") {
		t.Errorf("%q", got)
	}
}

// What is not uploaded is on GitHub all the same once there is a backup:
// no explanation says otherwise.
func TestWordsWithABackup(t *testing.T) {
	var none *BackupLink
	b := &BackupLink{}
	for _, o := range catalog {
		if got := none.Explain(o.ID, true); got != Explain(o.ID, true) {
			t.Errorf("%s, no backup: %q", o.ID, got)
		}
		if got := b.Explain(o.ID, false); got != Explain(o.ID, false) {
			t.Errorf("%s, no explanations: %q", o.ID, got)
		}
		if got := b.Explain(o.ID, true); strings.Contains(got, "computer until") || strings.Contains(got, "stay on this") {
			t.Errorf("%s: %q", o.ID, got)
		}
	}
	for _, s := range []string{b.Explain("save", true), b.NotUploaded(), b.LeftOut("2 changed files")} {
		if s == "" || strings.Contains(s, "computer") {
			t.Errorf("%q", s)
		}
	}
	if !strings.Contains(none.NotUploaded(), "on this computer only") || !strings.Contains(none.LeftOut("1 changed file"), "will stay on this computer") {
		t.Errorf("%q %q", none.NotUploaded(), none.LeftOut("1 changed file"))
	}
}

// What the page says when Gitbox no longer answers names the last backup,
// and never claims one that was not made (F-03).
func TestBackupAfterStop(t *testing.T) {
	at := time.Date(2026, 12, 24, 13, 23, 0, 0, time.Local)
	for want, s := range map[string]BackupState{
		"The last backup to GitHub was at 13:23.":                                           {Time: at, Before: at.Add(-time.Hour)},
		"The last backup to GitHub was on 24 Dec 2026, 13:23.":                              {Before: at},
		"Nothing was backed up to GitHub in this session, so your work is only on this PC.": {},
	} {
		if got := s.AfterStop(); !strings.HasPrefix(got, want) || !strings.Contains(got, "only on this PC") {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
