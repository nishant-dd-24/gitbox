package uiview

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

var (
	now    = time.Date(2026, 12, 24, 13, 31, 0, 0, time.Local)
	at     = time.Date(2026, 12, 24, 13, 23, 0, 0, time.Local)
	before = time.Date(2026, 12, 21, 16, 40, 0, 0, time.Local)
	last5  = &gitop.Commit{Subject: "Event list with dates", Author: "Asha Kulkarni", When: time.Date(2026, 12, 24, 13, 5, 0, 0, time.Local).Unix()}
	rohan  = []gitop.Commit{{Subject: "Registration page", Author: "Rohan Iyer"}, {Subject: "Check of the email address.", Author: "Rohan Iyer"}}
)

func changed(n int) (out []gitop.File) {
	for i := range n {
		out = append(out, gitop.File{Path: fmt.Sprintf("Page%d.aspx", i), Kind: gitop.KindChanged, Index: ".", Worktree: "M"})
	}
	return out
}

// quiet is a project in which nothing is left to do.
func quiet() Work {
	return Work{Now: now, Project: "CampusEvents", Me: "Asha Kulkarni", Last: last5, Checked: at, Combines: true,
		Status: &gitop.Status{Branch: "main", Head: "abc", Upstream: "origin/main"},
		Backup: &app.BackupState{Repo: "wad-lab/CampusEvents", Editor: "Visual Studio", CanSign: true, Account: "asha-k", Time: at, All: true},
		Editor: &app.EditorState{Name: "Visual Studio"}}
}

func (s Step) said() string {
	out := s.State + " | " + s.Headline + " | " + s.Sentence + " |"
	if s.Main != nil {
		out += " [[" + s.Main.Label + "]]"
	}
	for _, a := range s.Other {
		out += " [" + a.Label + "]"
	}
	return out + " | " + s.Title
}

func (s Step) fact(key string) string {
	for _, f := range s.Facts {
		if f.Key == key {
			out := f.Sign + ": " + f.Text
			if f.Act != nil {
				out += " [" + f.Act.Label + "]"
			}
			return out
		}
	}
	return ""
}

// One case for each row of the table in INFORMATION_ARCHITECTURE.md.
func TestNextStates(t *testing.T) {
	signedOut := func(w *Work) { w.Backup.Account = "" }
	for _, c := range []struct {
		name string
		mod  func(*Work)
		want string
	}{
		{"done", func(w *Work) {}, "done | Everything is saved and uploaded | The last one was \u201cEvent list with dates\u201d, today at 13:05. | | CampusEvents"},
		{"paused", func(w *Work) { w.Paused, w.Second = true, &app.SecondHistory{Steps: 2, Newest: at} }, "paused | Saving is paused | Another program made a history of its own in this folder. Until that is out of the way, Gitbox cannot save or back up. Your files are not affected. | [[Repair the folder]] [Look again] | Saving is paused, CampusEvents"},
		{"choose", func(w *Work) {
			w.Combining, w.Theirs, w.Status.Merging, w.New = true, true, "feed", []gitop.Commit{{Author: "Rohan Iyer"}}
			w.Status.Files = []gitop.File{{Path: "Events.aspx", Kind: gitop.KindConflict}, {Path: "Site.css", Kind: gitop.KindConflict}, {Path: "a.aspx", Kind: gitop.KindChanged}}
		}, "choose | Choose what to keep in 2 files | You and Rohan Iyer changed the same lines. Nothing is final until you finish. | [[Choose]] [Go back to before combining] | 2 choices, CampusEvents"},
		{"chosen", func(w *Work) { w.Combining, w.Status.Merging, w.Status.Files = true, "feed", changed(1) }, "chosen | Everything is chosen | Look at the result, then finish. | [[Finish combining]] [Go back to before combining] | Finish combining, CampusEvents"},
		{"earlier", func(w *Work) { w.Backup.Earlier = []app.EarlierBackup{{ID: "x", Time: before, Branch: "main"}} }, "earlier | You have newer work from another PC | " + app.EarlierBackup{ID: "x", Time: before, Branch: "main"}.Words("Visual Studio") + " | [[Bring it back]] [Delete the backup] | Work to bring back, CampusEvents"},
		{"connect", signedOut, "connect | Sign in to GitHub first | Gitbox then backs up your work by itself, and you can upload it. | [[Sign in to GitHub]] [Not now] | Sign in to GitHub, CampusEvents"},
		{"signed out", func(w *Work) {
			signedOut(w)
			w.Backup.Why, w.Status.Files = "Gitbox signed out of GitHub at 13:25, because nobody used this PC for 15 minutes.", changed(3)
		}, "connect | You are signed out of GitHub | Gitbox signed out of GitHub at 13:25, because nobody used this PC for 15 minutes. What you changed since today at 13:23 is only on this PC. | [[Sign in again]] [Not now] | Signed out, CampusEvents"},
		{"changed", func(w *Work) { w.Status.Files = changed(8) }, "changed | You changed 8 files since your last checkpoint | The last one was \u201cEvent list with dates\u201d, today at 13:05. | [[Save checkpoint]] [Undo changes] | 8 files to save, CampusEvents"},
		{"changed after another's", func(w *Work) { w.Status.Files, w.Me = changed(1), "Meera" }, "changed | You changed 1 file since your last checkpoint | The last one was \u201cEvent list with dates\u201d by Asha Kulkarni, today at 13:05. | [[Save checkpoint]] [Undo changes] | 1 file to save, CampusEvents"},
		{"first files", func(w *Work) { w.Status.Files, w.Last, w.Status.Head = changed(2), nil, "" }, "changed | 2 files are in no checkpoint yet | A checkpoint keeps your project as it is now, so that you can come back to it. | [[Save checkpoint]] [Undo changes] | 2 files to save, CampusEvents"},
		{"no name yet", func(w *Work) { signedOut(w); w.Later, w.Me, w.Status.Files = true, "", changed(1) }, "changed | You changed 1 file since your last checkpoint | Your first checkpoint needs your name. Gitbox takes it from your GitHub account. | [[Sign in and save checkpoint]] [Undo changes] | 1 file to save, CampusEvents"},
		{"both", func(w *Work) { w.Status.Ahead, w.Status.Behind, w.New = 1, 2, rohan }, "both | You and Rohan Iyer both have new work | Gitbox puts it together. Where both changed the same lines, you choose. | [[Combine]] | New work on both sides, CampusEvents"},
		{"behind", func(w *Work) { w.Status.Behind, w.New = 2, rohan }, "behind | Rohan Iyer uploaded 2 checkpoints | Registration page. Check of the email address. | [[Get latest]] | 2 checkpoints to get, CampusEvents"},
		{"behind, my own", func(w *Work) { w.Status.Behind, w.New, w.Me = 2, rohan, "Rohan Iyer" }, "behind | You uploaded 2 checkpoints from another PC | Registration page. Check of the email address. | [[Get latest]] | 2 checkpoints to get, CampusEvents"},
		{"behind, unread", func(w *Work) { w.Status.Behind = 1 }, "behind | 1 new checkpoint is on GitHub |  | [[Get latest]] | 1 checkpoint to get, CampusEvents"},
		{"ahead", func(w *Work) { w.Status.Ahead = 1 }, "ahead | 1 checkpoint is not uploaded yet | Your team and your teacher cannot see it on GitHub yet. | [[Upload 1 checkpoint]] | 1 to upload, CampusEvents"},
		{"fresh", func(w *Work) { w.Status.Upstream = "" }, "ahead | This is not on GitHub yet | Nobody else can see main there until you upload it. | [[Upload it]] | Not uploaded, CampusEvents"},
		{"ready", func(w *Work) { w.Untouched = true }, "ready | CampusEvents is ready | Open it in Visual Studio and start working. Gitbox notices when you save. | | CampusEvents"},
		{"ready, to open", func(w *Work) { w.Untouched, w.Opens = true, OpensEditor }, "ready | CampusEvents is ready | Open it in Visual Studio and start working. Gitbox notices when you save. | [[Open in Visual Studio]] [Show the folder] | CampusEvents"},
		{"ready, without Visual Studio", func(w *Work) { w.Untouched, w.Opens = true, OpensFolder }, "ready | CampusEvents is ready | Open its files and start working. Gitbox notices when you save. | [[Show the folder]] | CampusEvents"},
		{"done, to open", func(w *Work) { w.Opens = OpensEditor }, "done | Everything is saved and uploaded | The last one was \u201cEvent list with dates\u201d, today at 13:05. | [[Open in Visual Studio]] [Show the folder] | CampusEvents"},
		{"work comes before opening", func(w *Work) { w.Opens, w.Status.Ahead = OpensEditor, 1 }, "ahead | 1 checkpoint is not uploaded yet | Your team and your teacher cannot see it on GitHub yet. | [[Upload 1 checkpoint]] | 1 to upload, CampusEvents"},
		{"nothing", func(w *Work) { w.Status.Head, w.Last = "", nil }, "nothing | Nothing has changed yet | Your changes appear here when you save a file. | | CampusEvents"},
		{"stopped", func(w *Work) { w.Status.Reverting = "feed" }, "middle | Stopped part-way through undoing a checkpoint | The terminal interface or 'gitbox git' can finish or stop it. | | Stopped part-way, CampusEvents"},
	} {
		w := quiet()
		c.mod(&w)
		if got := Next(w).said(); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

func TestNextFacts(t *testing.T) {
	for _, c := range []struct {
		name string
		mod  func(*Work)
		want map[string]string
	}{
		{"quiet", func(w *Work) {}, map[string]string{"saved": "ok: Everything is in a checkpoint", "backup": "ok: Today at 13:23, with everything", "shared": "ok: Every checkpoint is on GitHub", "team": "ok: Nothing new today at 13:23 [Get latest]"}},
		{"quiet, and nobody looked for a while", func(w *Work) { w.Now = w.Checked.Add(16 * time.Minute) }, map[string]string{"team": "todo: Not looked at since today at 13:23 [Get latest]"}},
		{"a day of work", func(w *Work) { w.Status.Files, w.Status.Ahead, w.Checked = changed(8), 2, time.Time{} }, map[string]string{"saved": "todo: 8 files are in no checkpoint yet", "shared": "todo: 2 checkpoints to upload [Upload]", "team": "todo: Not looked at since you opened Gitbox [Get latest]"}},
		{"the main button is not there twice", func(w *Work) { w.Status.Ahead = 2 }, map[string]string{"shared": "todo: 2 checkpoints to upload"}},
		{"unsaved", func(w *Work) { w.Editor.Unsaved = []app.UnsavedFile{{Path: `Web\Register.aspx.cs`}} }, map[string]string{"saved": "look: Register.aspx.cs is not saved in Visual Studio [Save it there]"}},
		{"unsaved, two", func(w *Work) {
			w.Editor.Unsaved = []app.UnsavedFile{{Path: "Web/Register.aspx.cs"}, {Path: "b"}}
		}, map[string]string{"saved": "look: Register.aspx.cs and 1 more are not saved in Visual Studio [Save them there]"}},
		{"silent", func(w *Work) { w.Editor.Silent = "a dialog is open" }, map[string]string{"saved": "todo: Gitbox cannot tell whether everything is saved in Visual Studio."}},
		{"offline", func(w *Work) { w.Backup.Trouble = "GitHub cannot be reached." }, map[string]string{"backup": "look: Not since today at 13:23: GitHub cannot be reached. Gitbox keeps trying."}},
		{"offline from the start", func(w *Work) { w.Backup.Trouble, w.Backup.Time = "GitHub cannot be reached", time.Time{} }, map[string]string{"backup": "look: Not yet: GitHub cannot be reached. Gitbox keeps trying."}},
		{"under way", func(w *Work) { w.Backup.Time = time.Time{} }, map[string]string{"backup": "todo: Gitbox is working on it"}},
		{"left out", func(w *Work) { w.Backup.Left = []string{"School.mdf", "b", "c"} }, map[string]string{"backup": "look: Today at 13:23. Only on this PC: School.mdf; b; and 1 more."}},
		{"signed out, all there", func(w *Work) { w.Backup.Account = "" }, map[string]string{"backup": "ok: GitHub has everything that is in a checkpoint"}},
		{"signed out", func(w *Work) {
			w.Backup.Account, w.Later, w.Status.Files, w.Backup.Time, w.Backup.Before = "", true, changed(1), time.Time{}, before
		}, map[string]string{"backup": "look: What was changed since 21 Dec at 16:40 is only on this PC. [Sign in to GitHub]"}},
		{"never", func(w *Work) {
			w.Backup.Account, w.Later, w.Status.Files, w.Backup.Time = "", true, changed(1), time.Time{}
		}, map[string]string{"backup": "look: No. Your work is only on this PC. [Sign in to GitHub]"}},
		{"cannot", func(w *Work) {
			w.Backup.Account, w.Backup.CanSign, w.Status.Files = "", false, changed(1)
		}, map[string]string{"backup": "look: No. Gitbox is not set up here to sign in to GitHub"}},
		{"behind", func(w *Work) { w.Status.Behind, w.Status.Files, w.New = 2, changed(1), rohan }, map[string]string{"team": "look: 2 checkpoints from Rohan Iyer [Get latest]"}},
		{"both", func(w *Work) { w.Status.Behind, w.Status.Ahead, w.New = 2, 1, rohan }, map[string]string{"team": "look: 2 checkpoints from Rohan Iyer", "shared": "todo: 1 checkpoint to upload"}},
		{"no project on GitHub", func(w *Work) { w.Project, w.Backup = "", nil }, map[string]string{"saved": "ok: Everything is in a checkpoint", "backup": "", "shared": "", "team": ""}},
	} {
		w := quiet()
		c.mod(&w)
		s := Next(w)
		for k, want := range c.want {
			if got := s.fact(k); got != want {
				t.Errorf("%s, %s:\n got %s\nwant %s", c.name, k, got, want)
			}
		}
	}
}

// Every combination gives one state, in words that need no Git, and never
// says "backed up" without a time.
func TestNextSaysOneThing(t *testing.T) {
	git := regexp.MustCompile(`(?i)\b(origin/\S*|HEAD|staged|tracked|untracked|diff|hunks?|revert(ed)?|reset|amend(ed)?|commit(s|ted)?|snapshots?|sandbox(es)?|repositor(y|ies)|workspaces?|merg(e|es|ed|ing)|conflicts?|branch(es)?|fetch(ed)?|push(ed)?|pull|rebase|abort)\b`)
	seen, n := map[string]bool{}, 0
	for bits := range 1 << 13 {
		on := func(i int) bool { return bits>>i&1 == 1 }
		w := quiet()
		w.Paused, w.Later, w.Untouched = on(0), on(1), on(2)
		if on(3) {
			w.Status.Files = changed(2)
		}
		if on(4) {
			w.Status.Ahead = 1
		}
		if on(5) {
			w.Status.Behind, w.New = 2, rohan
		}
		if on(6) {
			w.Backup.Account = ""
		}
		if on(7) {
			w.Backup.Time = time.Time{}
		}
		if on(8) {
			w.Backup.Earlier = []app.EarlierBackup{{Time: before, Branch: "main", Here: on(9), Local: on(10), Unsaved: []string{"a.cs"}}}
		} else {
			w.Combining = on(9)
			if on(10) {
				w.Backup.Trouble = "GitHub cannot be reached."
			}
		}
		if on(11) {
			w.Me, w.Checked = "", time.Time{}
		}
		if on(12) {
			w.Backup.Why, w.Editor.Unsaved = "Gitbox signed out of GitHub at 13:25.", []app.UnsavedFile{{Path: "a.cs"}}
		}
		s := Next(w)
		seen[s.State] = true
		n++
		texts := []string{s.Headline, s.Note, s.Title}
		if s.State != StateEarlier { // app's own words, tested there
			texts = append(texts, s.Sentence)
		}
		mains := 0
		for _, f := range s.Facts {
			texts = append(texts, f.Text)
			if f.Act != nil {
				texts = append(texts, f.Act.Label)
				if s.Main != nil && f.Act.Do == s.Main.Do {
					mains++
				}
			}
			if f.Key == "backup" && f.Sign == SignOK && !strings.Contains(f.Text, " at ") && !strings.HasPrefix(f.Text, "GitHub has everything") {
				t.Fatalf("backed up without a time: %q", f.Text)
			}
			if f.Text == "" || f.Name == "" || f.Sign == "" {
				t.Fatalf("an empty fact: %+v", f)
			}
		}
		if s.Headline == "" || s.State == "" || s.Title == "" || len(s.Facts) != map[bool]int{false: 4, true: 2}[w.Paused] || mains != 0 {
			t.Fatalf("%b: %+v", bits, s)
		}
		for _, text := range texts {
			if bad := git.FindString(text); bad != "" {
				t.Fatalf("%q uses %q", text, bad)
			}
			for _, one := range regexp.MustCompile(`[.:] `).Split(text, -1) {
				if len(strings.Fields(one)) > 20 {
					t.Fatalf("more than 20 words: %q", one)
				}
			}
		}
	}
	if len(seen) < 10 {
		t.Errorf("%d combinations reached only %v", n, seen)
	}
}

// Those who chose Git's own words for buttons get them, on the main button
// and on the facts alike.
func TestNextNames(t *testing.T) {
	names := map[string]string{"upload": "Push", "get": "Pull"}
	s := Next(Work{Now: time.Now(), Project: "hello", Names: names,
		Status: &gitop.Status{Branch: "main", Head: "a", Upstream: "origin/main", Ahead: 2}})
	if s.Main.Label != "Push 2 checkpoints" || s.Facts[2].Act == nil || s.Facts[2].Act.Label != "Pull" {
		t.Errorf("%+v %+v", s.Main, s.Facts)
	}
}

func TestClock(t *testing.T) {
	for in, want := range map[time.Time]string{at: "today at 13:23", at.AddDate(0, 0, -1): "yesterday at 13:23", before: "21 Dec at 16:40", before.AddDate(-1, 0, 0): "21 Dec 2025 at 16:40", {}: "at an unknown time"} {
		if got := Clock(now, in); got != want {
			t.Errorf("%v: %q, want %q", in, got, want)
		}
	}
}

func TestLongNames(t *testing.T) {
	if got := clip("कार्यक्रमपंजीकरणपृष्ठकानियंत्रणसंग्रहऔरसूची"); strings.Contains(got, "\u2026\u093e") || !strings.Contains(got, "\u2026") {
		t.Errorf("%q", got)
	}
	if got := short(strings.Repeat("a long message ", 40), 80); len([]rune(got)) > 80 {
		t.Errorf("%q", got)
	}
}
