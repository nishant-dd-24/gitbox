package tui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

func TestBackupScreen(t *testing.T) {
	at := time.Date(2026, 12, 23, 9, 5, 0, 0, time.Local)
	st := app.BackupState{Repo: "octo/web", Editor: "Visual Studio", CanSign: true}
	var brought, deleted []string
	later, signs := 0, 0
	gone := func(id string) {
		st.Earlier = slices.DeleteFunc(slices.Clone(st.Earlier), func(e app.EarlierBackup) bool { return e.ID == id })
	}
	var refuse error
	link := &app.BackupLink{State: func() app.BackupState { return st },
		SignIn: func(context.Context) error { signs++; return nil }, Later: func() { later++ },
		SignOut: func(context.Context) error {
			st.Account, st.Why = "", "Gitbox signed out of GitHub at 09:07."
			return nil
		},
		BringBack: func(_ context.Context, id string) (*gitop.Moved, error) {
			if refuse != nil {
				return nil, refuse
			}
			brought = append(brought, id)
			gone(id)
			return &gitop.Moved{Branch: "main"}, nil
		},
		Delete: func(_ context.Context, id string) error { deleted = append(deleted, id); gone(id); return nil }}
	db := app.Database{Path: "App_Data/School.mdf", Copy: "App_Data/School.bak", Here: true}
	var dbCalls []string
	dbs := &app.DatabaseLink{List: func(context.Context) ([]app.Database, error) { return []app.Database{db}, nil },
		Copy: func(_ context.Context, p string) error { dbCalls = append(dbCalls, "copy "+p); return nil },
		Make: func(_ context.Context, p string) error { dbCalls = append(dbCalls, "make "+p); return nil }}
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status(), cpPlan: cpPlan()}, Backup: link, Databases: dbs, Level: config.Beginner, LevelChosen: true, Explain: true}, 100, 40)
	hn.has("Nobody is signed in to GitHub, so nothing is backed up", "s signs in.", "Changed files (2)")

	// The code comes by itself, and can wait.
	hn.m.Update(signInMsg{uri: "https://github.com/login/device", code: "ABCD-1234", expires: at})
	hn.has("Sign in to GitHub on your phone", "ABCD-1234", "Everyone who can see", "octo/web on GitHub can see it", "n not now")
	hn.press("n")
	hn.m.Update(signInMsg{ended: true})
	if later != 1 {
		t.Errorf("put off %d times", later)
	}
	hn.has("Changed files (2)")
	hn.press("c")
	hn.has("A checkpoint saves the chosen files", "Upload it when it is ready")
	hn.lacks("on this computer")
	hn.press("esc")
	hn.press("s")
	if signs != 1 {
		t.Errorf("%d sign-ins", signs)
	}
	st.Account, st.Time, st.Branch = "ada", at, "gitbox/recovery/0011/auto-7"
	st.Earlier = []app.EarlierBackup{{ID: "one", Time: at, Branch: "main", Unsaved: []string{"Site.css"}}, {ID: "two", Time: at, Here: true, Unsaved: []string{"a.cs"}}}
	hn.press("esc")
	hn.has("Backed up to GitHub at 09:05.", "2 earlier backups of your work on GitHub: s shows them.")
	hn.press("s")
	hn.has("The branch is gitbox/recovery/0011/auto-7.", "Earlier backups of yours", "from another PC or folder", "not saved in Visual Studio (Site.css)", "enter bring back")

	refuse = &app.Problem{What: "The project has changes of its own that are in no checkpoint.", Next: "Save a checkpoint of them first, then try again."}
	hn.press("enter")
	hn.has("changes of its own", "Save a checkpoint of them first")
	refuse = nil
	hn.press("enter")
	hn.has("The work is back, on main.")
	hn.press("x")
	hn.has("cannot be brought back. Press y")
	hn.press("esc")
	if len(deleted) != 0 {
		t.Error("deleted without a yes")
	}
	hn.press("x", "y")
	hn.has("The backup is deleted on GitHub.")
	hn.lacks("Earlier backups of yours")
	if !slices.Equal(brought, []string{"one"}) || !slices.Equal(deleted, []string{"two"}) {
		t.Errorf("brought %v, deleted %v", brought, deleted)
	}
	st.Trouble = "Gitbox cannot reach GitHub."
	hn.press("esc")
	hn.has("The backup after that did not", "work: Gitbox cannot reach GitHub.")
	hn.press("?")
	hn.has("sign in to GitHub, and the backup")

	hn.press("esc", "s")
	hn.has("The database School.mdf is only on this PC.", "d copy the database", "o sign out of GitHub")
	hn.press("d")
	hn.has("School.bak has the database as it is now.")
	db.Here = false
	hn.press("esc", "s")
	hn.has("School.mdf is not on this PC", "d make the database")
	hn.press("d")
	hn.has("School.mdf is made from School.bak, in App_Data.")
	if !slices.Equal(dbCalls, []string{"copy App_Data/School.mdf", "make App_Data/School.mdf"}) {
		t.Errorf("databases: %q", dbCalls)
	}
	hn.press("o")
	hn.has("Gitbox signed out of GitHub at 09:07.", "s sign in to GitHub")

	// Typing that was never saved comes back without a sign-in.
	st.Earlier = []app.EarlierBackup{{ID: "new", Time: at, Local: true, Unsaved: []string{"Site.css"}}, {ID: "old", Time: at, Local: true, Unsaved: []string{"b.cs"}}}
	hn.press("esc")
	hn.has("Typing that was never saved in Visual Studio is still here: s shows it.")
	hn.press("s")
	hn.has("typing here that was never saved", "Site.css had typing that", "enter bring back", "x do without")
	signs = 0
	hn.press("enter")
	hn.has("The work is back, on main.")
	hn.press("x")
	hn.has("Gitbox does not offer the text", "y do without it")
	hn.press("y")
	hn.has("The files stay as they were saved.")
	if signs != 0 || !slices.Equal(brought, []string{"one", "new"}) || !slices.Equal(deleted, []string{"two", "old"}) {
		t.Errorf("signed in %d times, brought %v, deleted %v", signs, brought, deleted)
	}

	// Without a backup nothing speaks of one.
	hn = opsHarness(t, &fakeWorkspace{st: status()}, config.Beginner)
	hn.press("s")
	hn.has("Changed files (2)")
	hn.lacks("GitHub at", "only on this PC")
}
