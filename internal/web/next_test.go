package web

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
)

func managedPage(o *Options) {
	o.Repo, o.EditCommand = "wad-lab/CampusEvents", ""
	o.Trusted = &uiview.Trusted{Path: `C:\Users\a\source\repos\CampusEvents`, Managed: true}
}

func headline(t *testing.T, v any) string {
	t.Helper()
	n, _ := v.(map[string]any)
	s, _ := n["headline"].(string)
	return s
}

// The status says the state in words; the history is read for it once, and
// again after an operation.
func TestAPINext(t *testing.T) {
	r := newAPIRig(t, managedPage)
	_, st := r.call("GET", "/api/status", nil)
	if h := headline(t, st["next"]); h != "You changed 3 files since your last checkpoint" {
		t.Errorf("%q", h)
	}
	r.call("GET", "/api/status", nil)
	if r.ws.around != 1 {
		t.Errorf("the history was read %d times for an unchanged project", r.ws.around)
	}
	r.ws.st.Files, r.ws.st.Ahead, r.ws.st.Behind = nil, 0, 1
	_, st = r.call("GET", "/api/status", nil)
	if h := headline(t, st["next"]); h != "Rohan Iyer uploaded 1 checkpoint" || r.ws.around != 2 {
		t.Errorf("%q, read %d times", h, r.ws.around)
	}
	if s := text(st["next"]); !strings.Contains(s, "Get latest") {
		t.Errorf("%s", s)
	}
	_, p := r.call("POST", "/api/plan", map[string]any{"op": "get"})
	if code, out := r.call("POST", "/api/run", map[string]any{"id": p["id"]}); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	r.ws.st.Behind = 0
	_, st = r.call("GET", "/api/status", nil)
	if s := text(st["next"]); !strings.Contains(s, "Nothing new today at") {
		t.Errorf("GitHub was asked, and the page does not say so: %s", s)
	}
}

// Elsewhere the buttons have Git's own words for those who chose them.
func TestAPINextLevels(t *testing.T) {
	r := newAPIRig(t, func(o *Options) { o.Level = "expert" })
	r.ws.st.Files = nil
	_, st := r.call("GET", "/api/status", nil)
	if s := text(st["next"]); !strings.Contains(s, "Push 2 checkpoints") {
		t.Errorf("%s", s)
	}
}

func TestAPINextUntouched(t *testing.T) {
	var done []activity.Entry
	r := newAPIRig(t, func(o *Options) {
		managedPage(o)
		o.Activity = func(int) ([]activity.Entry, int, error) { return done, 0, nil }
		o.Backup = &app.BackupLink{State: func() app.BackupState {
			return app.BackupState{Repo: o.Repo, Editor: "Visual Studio", Account: "asha", All: true, Time: time.Now()}
		}}
	})
	r.ws.st.Files, r.ws.st.Ahead = nil, 0
	_, st := r.call("GET", "/api/status", nil)
	if h := headline(t, st["next"]); h != "CampusEvents is ready" {
		t.Errorf("%q", h)
	}
	done = []activity.Entry{{Op: "save"}}
	_, st = r.call("GET", "/api/status", nil)
	if h := headline(t, st["next"]); h != "Everything is saved and uploaded" {
		t.Errorf("%q", h)
	}
}

// What the editor holds, and a sign-in put off, change the state without a
// look at the project.
func TestAPINextRestated(t *testing.T) {
	later := 0
	r := newAPIRig(t, func(o *Options) {
		managedPage(o)
		o.Backup = &app.BackupLink{Later: func() { later++ }, State: func() app.BackupState {
			return app.BackupState{Repo: o.Repo, Editor: "Visual Studio", CanSign: true}
		}}
		o.Editor = o.App.(*fakeWS).editor()
	})
	r.ws.unsaved = app.EditorState{Name: "Visual Studio", Unsaved: []app.UnsavedFile{{Path: `Pages\Default.aspx`}}}
	if _, ed := r.call("GET", "/api/editor", nil); ed["next"] != nil {
		t.Errorf("a state before the project was read: %v", ed)
	}
	_, st := r.call("GET", "/api/status", nil)
	if h := headline(t, st["next"]); h != "Sign in to GitHub first" {
		t.Errorf("%q", h)
	}
	ch := make(chan event, 8)
	r.api.mu.Lock()
	r.api.subs[ch] = true
	r.api.mu.Unlock()
	r.call("POST", "/api/backup/later", map[string]any{})
	if ev := <-ch; ev.kind != "next" || ev.data.(*stepJSON).State != uiview.StateChanged || later != 1 {
		t.Errorf("%+v, %d", ev, later)
	}
	_, ed := r.call("GET", "/api/editor", nil)
	// The page can tell which of two is newer, however they arrive.
	nr := func(v any) float64 { n, _ := v.(map[string]any)["nr"].(float64); return n }
	if a, b := nr(st["next"]), nr(ed["next"]); a < 1 || b <= a {
		t.Errorf("the state is number %v, and the one after it %v", a, b)
	}
	if s := text(ed["next"]); !strings.Contains(s, "Default.aspx is not saved in Visual Studio") {
		t.Errorf("%s", s)
	}
}

// A second history in the folder is a state with a way out, not an error;
// any other failure stays one.
func TestAPINextPaused(t *testing.T) {
	second := &app.SecondHistory{Folder: `C:\Users\a\source\repos\CampusEvents\CampusEvents`}
	moved, fails := 0, error(nil)
	r := newAPIRig(t, func(o *Options) {
		managedPage(o)
		o.Repair = &app.RepairLink{Look: func() *app.SecondHistory { return second }, Do: func(context.Context) (string, error) { moved++; return `C:\private\set-aside\1`, fails }}
	})
	r.ws.stErr = errors.New("another repository")
	code, st := r.call("GET", "/api/status", nil)
	if s := text(st["next"]); code != 200 || headline(t, st["next"]) != "Saving is paused" || !strings.Contains(s, "Look again") {
		t.Errorf("%d %s", code, s)
	}
	if code, out := r.call("POST", "/api/repair", map[string]any{}); code != 200 || moved != 1 || !strings.Contains(text(out), "set-aside") {
		t.Errorf("repairing: %d %v", code, out)
	}
	if code, _ := r.call("POST", "/api/repair", map[string]any{"path": `C:\x`}); code != 400 || moved != 1 {
		t.Errorf("a path of the page's: %d", code)
	}
	fails = errors.New("in use")
	if code, _ := r.call("POST", "/api/repair", map[string]any{}); code != 500 {
		t.Errorf("a failure: %d", code)
	}
	second = nil
	if code, st := r.call("GET", "/api/status", nil); code == 200 {
		t.Errorf("a failure without a cause: %v", st)
	}
}

func TestAPINextCombining(t *testing.T) {
	r := newAPIRig(t, managedPage)
	r.ws.st.Merging, r.ws.st.Behind = "feedfeedfeed", 1
	r.ws.st.Files = []gitop.File{{Path: "Site.css", Kind: gitop.KindConflict, Index: "U", Worktree: "U"}}
	_, st := r.call("GET", "/api/status", nil)
	if s := text(st["next"]); !strings.Contains(s, "Choose what to keep in 1 file") || !strings.Contains(s, "You and Rohan Iyer changed the same lines") {
		t.Errorf("%s", s)
	}
}

// Gitbox looks at GitHub by itself: the page hears of news once, and says
// when that was.
func TestAPINews(t *testing.T) {
	b := app.BackupState{Repo: "wad-lab/CampusEvents", Editor: "Visual Studio", CanSign: true, Account: "asha-k", Time: time.Now(), All: true}
	r := newAPIRig(t, func(o *Options) {
		managedPage(o)
		o.Backup = &app.BackupLink{State: func() app.BackupState { return b }}
	})
	r.ws.st.Files, r.ws.st.Ahead = nil, 0
	_, st := r.call("GET", "/api/status", nil)
	if s := text(st["next"]); !strings.Contains(s, "Not looked at since you opened Gitbox") {
		t.Errorf("%s", s)
	}
	ch := make(chan event, 20)
	r.api.mu.Lock()
	r.api.subs[ch] = true
	r.api.mu.Unlock()
	heard := func() string {
		r.api.ShowBackup()
		var kinds []string
		for len(ch) > 0 {
			kinds = append(kinds, (<-ch).kind)
		}
		return strings.Join(kinds, " ")
	}
	b.Checked = time.Now()
	if k := heard(); k != "backup next" {
		t.Errorf("nothing new: %s", k)
	}
	if s := text(r.api.step()); !strings.Contains(s, "Nothing new today at") {
		t.Errorf("%s", s)
	}
	b.News++
	if k := heard(); k != "backup next changed" {
		t.Errorf("news: %s", k)
	}
	if k := heard(); k != "backup next" {
		t.Errorf("told already: %s", k)
	}
}
