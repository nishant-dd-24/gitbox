package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
)

// openIssues are defects of docs/product-ux/UX_AUDIT.md that the browser
// check sees and that are not repaired yet, each with the task that will.
// One that is gone must be taken off, so that it cannot come back unseen.
var openIssues = map[string]string{}

// findBrowser is an installed Chrome, Edge or Chromium. GITBOX_BROWSER
// names another one.
func findBrowser() string {
	if b := os.Getenv("GITBOX_BROWSER"); b != "" {
		return b
	}
	names := []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge"}
	switch runtime.GOOS {
	case "windows":
		names = nil
		for _, dir := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
			names = append(names, filepath.Join(dir, `Google\Chrome\Application\chrome.exe`), filepath.Join(dir, `Microsoft\Edge\Application\msedge.exe`))
		}
	case "darwin":
		names = []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"}
	}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

// studentFiles are n changed files of a student's Web Forms project.
func studentFiles(n int) []gitop.File {
	names := []string{"CampusEvents/Register.aspx", "CampusEvents/Register.aspx.cs", "CampusEvents/Register.aspx.designer.cs", "CampusEvents/Events.aspx",
		"CampusEvents/Events.aspx.cs", "CampusEvents/Site.Master", "CampusEvents/Content/Site.css", "CampusEvents/CampusEvents.csproj"}
	var out []gitop.File
	for i := 0; i < n; i++ {
		f := gitop.File{Path: fmt.Sprintf("CampusEvents/Pages/छात्र पंजीकरण/A rather long name for page number %d of the students' project.aspx.designer.cs", i), Kind: gitop.KindChanged, Index: ".", Worktree: "M"}
		if i < len(names) {
			f.Path = names[i]
		}
		if i < 3 {
			f.Kind, f.Index, f.Worktree = gitop.KindUntracked, "?", "?"
		}
		out = append(out, f)
	}
	return out
}

// datedRecovery has a copy that was made at a known time, just before what
// the history says.
type datedRecovery struct {
	uiview.Recovery
	at time.Time
}

func (d datedRecovery) State() (*uiview.RecoveryState, error) {
	return &uiview.RecoveryState{Snapshots: []uiview.Snapshot{{ID: "20270105-abc", When: d.at, Why: "before you undid changes to 2 files", Summary: "2 files", Usable: true}}}, nil
}

// browserProfile is a folder for the browser's own files. On Windows the
// browser's last processes hold some of them for a moment after its end,
// where t.TempDir would fail the test.
func browserProfile(t *testing.T) string {
	dir, err := os.MkdirTemp("", "gitbox-browser-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for end := time.Now().Add(15 * time.Second); ; time.Sleep(200 * time.Millisecond) {
			err := os.RemoveAll(dir)
			if err == nil {
				return
			}
			if time.Now().After(end) {
				t.Logf("the browser's folder stays: %v", err)
				return
			}
		}
	})
	return dir
}

// The page in a real browser (F-09): testdata/browsercheck.mjs opens it in
// an installed Chrome or Edge. Without one, or without Node, the test is
// skipped and says so, unless GITBOX_TEST_REQUIRE names "browser", as in CI.
// GITBOX_SHOTS=DIR also writes a picture of every view it looks at, and
// GITBOX_SCENE=NAME runs only the scenes whose names begin so.
func TestPageInABrowser(t *testing.T) {
	need := strings.Contains(","+os.Getenv("GITBOX_TEST_REQUIRE")+",", ",browser,")
	missing := func(what string) {
		t.Helper()
		if need {
			t.Fatalf("%s is required here (GITBOX_TEST_REQUIRE) but not installed", what)
		}
		t.Skipf("no %s: how the page looks and behaves in a browser is not checked here", what)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		missing("node")
	}
	browser := findBrowser()
	if browser == "" {
		missing("Chrome, Edge or Chromium")
	}

	type scene struct {
		Name    string `json:"name"`
		Check   string `json:"check"`
		Base    string `json:"base"`
		Cookie  string `json:"cookie"`
		Control string `json:"control"`
	}
	var scenes []scene
	control := http.NewServeMux()
	ctl := httptest.NewServer(control)
	defer ctl.Close()
	add := func(name, check string, files int, linux bool) {
		var srv *Server
		r := newAPIRig(t, func(o *Options) {
			ws := o.App.(*fakeWS)
			ws.st.Files = studentFiles(files)
			ago := func(d time.Duration) int64 { return time.Now().Add(-d).Unix() }
			ws.head = "eeeeeeeeeeee"
			ws.hist = &gitop.Log{Commits: []gitop.Commit{
				{ID: "eeeeeeeeeeee", Parents: []string{"dddddddddddd"}, Subject: "Registration page with a check of the email address", Author: "Asha Kulkarni", When: ago(10 * time.Minute)},
				{ID: "dddddddddddd", Parents: []string{"cccccccccccc"}, Subject: "छात्र पंजीकरण का पन्ना", Author: "Asha Kulkarni", When: ago(50 * time.Minute)},
				{ID: "cccccccccccc", Parents: []string{"bbbbbbbbbbbb"}, Subject: "Contact page", Author: "Rohan Iyer", When: ago(100 * time.Minute)},
				{ID: "bbbbbbbbbbbb", Parents: []string{"aaaaaaaaaaaa"}, Subject: "Event list with dates", Author: "Asha Kulkarni", When: ago(25 * time.Hour)},
				{ID: "aaaaaaaaaaaa", Parents: []string{"ffffffffffff"}, Subject: "Colours and logo", Author: "Padmanabhan Venkataraghavan", When: ago(26 * time.Hour)},
				{ID: "ffffffffffff", Subject: strings.TrimSpace(strings.Repeat("a long message ", 33)), Author: "Asha Kulkarni", When: 1766500000}}}
			r := o.Recovery
			o.Recovery = datedRecovery{r, time.Now().Add(-31 * time.Minute)}
			o.Activity = func(int) ([]activity.Entry, int, error) {
				return []activity.Entry{
					{Op: "save", Summary: "Saved a checkpoint.", Branch: "main", Files: []string{"CampusEvents/Register.aspx"}, Where: activity.Local, Reversible: activity.Reversible, Undo: "Undo its changes with revert, or, before uploading, go back with reset.", Time: time.Now().Add(-10*time.Minute + 2*time.Second)},
					{Op: "discard", Summary: "Discarded changes since the last checkpoint.", Copy: "20270105-abc", Files: []string{"CampusEvents/Site.Master", "CampusEvents/Content/Site.css"}, Where: activity.Local, Reversible: activity.Partly, Undo: "A recovery snapshot of them is kept.", Time: time.Now().Add(-31*time.Minute + 3*time.Second)},
					{Op: "get", Summary: "Got the latest checkpoints from GitHub.", Before: "bbbbbbbbbbbb", After: "cccccccccccc", Copy: "20270105-old", Branch: "main", Where: activity.Local, Reversible: activity.Reversible, Time: time.Now().Add(-90 * time.Minute)},
				}, 0, nil
			}
			if linux {
				return
			}
			o.Repo = "wad-lab/CampusEvents"
			o.Trusted = &uiview.Trusted{Path: `C:\Users\student\source\repos\CampusEvents`, Facts: []string{"First fact.", "Second fact.", "Third fact."}, Managed: true}
			o.EditCommand, o.Contract, o.Sandbox, o.Diagnose = "", nil, "none: Managed Mode has no sandbox", nil
			o.Backup = &app.BackupLink{State: func() app.BackupState {
				return app.BackupState{Repo: "wad-lab/CampusEvents", Editor: "Visual Studio", CanSign: true, Account: "asha-k", Time: time.Date(2026, 12, 24, 13, 23, 0, 0, time.Local)}
			}, SignOut: func(context.Context) error { return nil }, Later: func() {}}
			o.Editor = ws.editor()
			o.Browse = func() error { return nil }
			o.Open = (&opener{solutions: []string{"CampusEvents.sln"}}).link("Visual Studio")
			if name == "opens" {
				ws.st.Ahead = 0
				o.Open = (&opener{solutions: []string{"CampusEvents.sln", "tools/Import & Export.sln", "archive/" + strings.Repeat("Hostel-Management-System-", 5) + ".slnx"}}).link("Visual Studio")
			}
			if name == "combining" {
				ws.st.Files, ws.st.Ahead = nil, 1
				ws.getErr = &app.Problem{Kind: app.ProblemDiverged, What: "Both you and GitHub have new checkpoints on main.", Safe: "Nothing was changed.", Next: "Combine the two first."}
				o.Before = func(context.Context) Ending { return Ending{Title: "GitHub has your work", Safe: true} }
				o.Last = func(context.Context) ([]string, bool) {
					return []string{"GitHub has all your work.", "You are signed out of GitHub."}, true
				}
				end := o.End
				o.End = func() { end(); go srv.Close() }
			}
			if name == "steps" { // nobody is signed in to GitHub
				ws.saveErr = noName
				ws.copy = "20270105-abc"
				ws.held = []app.CopyFile{{Path: "CampusEvents/Site.Master", Changed: true, There: true, Had: true}, {Path: "CampusEvents/Content/Site.css", There: true, Had: true},
					{Path: "CampusEvents/Pages/छात्र पंजीकरण/A rather long name for page number 9 of the students' project.aspx.designer.cs", Changed: true, Had: true}}
				o.Backup.State = func() app.BackupState {
					return app.BackupState{Repo: "wad-lab/CampusEvents", Editor: "Visual Studio", CanSign: true}
				}
				o.Before = func(context.Context) Ending {
					return Ending{Title: "Your work is only on this PC", Connect: true, Words: []string{
						`NOT on GitHub: 8 files with changes in no checkpoint and 2 checkpoints. It is only on this PC, in C:\Users\student\source\repos\CampusEvents.`,
						"There is no backup, because nobody was signed in to GitHub."}}
				}
				o.Removal = &app.RemovalLink{}
			}
		})
		dir := t.TempDir()
		os.Chmod(dir, 0o700)
		conf := Config{RuntimeDir: dir, API: r.api}
		if name == "break" {
			conf.Reopen = func(string) error { return nil }
		}
		srv, err := Listen(conf)
		if err != nil {
			t.Fatal(err)
		}
		go srv.Serve()
		t.Cleanup(func() { srv.Close() })
		base := "http://127.0.0.1:" + strconv.Itoa(srv.Port())
		control.HandleFunc("/"+name+"/changed", func(http.ResponseWriter, *http.Request) { r.api.publish("changed", true) })
		control.HandleFunc("/"+name+"/add", func(http.ResponseWriter, *http.Request) {
			r.ws.mu.Lock()
			r.ws.st.Files = append([]gitop.File{{Path: "CampusEvents/About.aspx", Kind: gitop.KindUntracked, Index: "?", Worktree: "?"}}, r.ws.st.Files...)
			r.ws.mu.Unlock()
			r.api.publish("changed", true)
		})
		control.HandleFunc("/"+name+"/code", func(http.ResponseWriter, *http.Request) {
			r.api.ShowSignIn(&SignInCode{URI: "https://github.com/login/device", Code: "WDJB-MJHT", Expires: time.Now().Add(15 * time.Minute)})
		})
		control.HandleFunc("/"+name+"/nocode", func(http.ResponseWriter, *http.Request) { r.api.ShowSignIn(nil) })
		control.HandleFunc("/"+name+"/stop", func(http.ResponseWriter, *http.Request) { srv.Close() })
		scenes = append(scenes, scene{name, check, base, pageSignIn(t, srv, base), ctl.URL + "/" + name})
	}
	add("0-files", "place", 0, false)
	add("8-files", "place", 8, false)
	add("100-files", "place", 100, false)
	add("student", "fits", 8, false)
	add("linux", "fits", 8, true)
	add("sizes", "measures", 8, false)
	add("sizes-linux", "measures", 8, true)
	add("login", "login", 0, false)
	add("keyboard", "focus", 8, false)
	add("typing", "typing", 8, false)
	add("closed", "closed", 8, false)
	add("steps", "steps", 8, false)
	add("history", "history", 8, false)
	add("combining", "combining", 0, false)
	add("break", "breaks", 0, false)
	add("opens", "opens", 0, false)
	for _, name := range []string{"home-first", "home"} {
		rows := []HomeRow(nil)
		if name == "home" {
			rows = append(homeRows(), HomeRow{ID: "long", Repo: "padmanabhan-venkataraghavan/" + strings.Repeat("Hostel-Management-System-", 4), Name: strings.Repeat("Hostel-Management-System-", 4),
				Where: `C:\Users\student\source\repos\` + strings.Repeat("Hostel-Management-System-", 4), State: HomeReady,
				Words: "Last used yesterday at 16:40 by padmanabhan-venkataraghavan, and cut off without finishing. Not uploaded: 128 files with changes in no checkpoint and 12 checkpoints not uploaded. GitHub has a backup from yesterday at 16:35."})
		}
		h := newHomeRig(t, rows, signsInHome)
		h.mu.Lock()
		h.repos = hubNames("wad-lab/CampusEvents")
		if name == "home" {
			h.repos = manyRepos()
		}
		h.mu.Unlock()
		scenes = append(scenes, scene{name, "home", h.base, pageSignIn(t, h.srv, h.base), ""})
	}

	// The way of a folder to GitHub: a good one through every stage, and
	// those that are not ready.
	long, not := studentWeb(), troubled()
	long.History = true
	not = append(not[:1], not[2:]...)
	for name, mod := range map[string]func(*homeRig, *HomeOptions){
		"place":     placesHome([]HomeFolder{long}, emptyOnes(true, "asha-k/"+strings.Repeat("Hostel-Management-System-", 4)), HomeRepos{}, HomeRepos{}, HomeRepos{All: true}, manyRepos()),
		"place-not": placesHome(not, HomeRepos{}),
	} {
		h := newHomeRig(t, nil, mod)
		scenes = append(scenes, scene{name, "toGitHub", h.base, pageSignIn(t, h.srv, h.base), ""})
	}
	for _, name := range []string{"arrived", "arrived-not"} {
		r := newAPIRig(t, func(o *Options) {
			arrives(o)
			if name == "arrived-not" {
				o.Arrived.Uploaded = false
				o.Arrived.Problem = &app.Problem{What: "GitHub did not take the upload.", Safe: "Your files are in the new folder on this PC.", Next: "Open the project and upload it from there."}
			}
		})
		dir := t.TempDir()
		os.Chmod(dir, 0o700)
		srv, err := Listen(Config{RuntimeDir: dir, API: r.api})
		if err != nil {
			t.Fatal(err)
		}
		go srv.Serve()
		t.Cleanup(func() { srv.Close() })
		base := "http://127.0.0.1:" + strconv.Itoa(srv.Port())
		scenes = append(scenes, scene{name, "arrived", base, pageSignIn(t, srv, base), ""})
	}

	if only := os.Getenv("GITBOX_SCENE"); only != "" { // while working on one
		scenes = slices.DeleteFunc(scenes, func(s scene) bool { return !strings.HasPrefix(s.Name, only) })
	}
	script, _ := filepath.Abs("testdata/browsercheck.mjs")
	js, _ := json.Marshal(scenes)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, script)
	cmd.Env = append(os.Environ(), "GITBOX_BROWSER="+browser, "GITBOX_SCENES="+string(js), "GITBOX_PROFILE="+browserProfile(t))
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	runErr := cmd.Run()
	var res struct {
		Failures []struct{ Issue, Said string }
		Seen     []string
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("browsercheck: %v, %v\n%s\n%s", runErr, err, out.String(), errb.String())
	}
	found := map[string]bool{}
	for _, f := range res.Failures {
		found[f.Issue] = true
		if task, ok := openIssues[f.Issue]; ok {
			t.Logf("%s, known, until %s: %s", f.Issue, task, f.Said)
			continue
		}
		t.Errorf("%s %s", f.Issue, f.Said)
	}
	for issue, task := range openIssues {
		if !found[issue] {
			t.Errorf("%s is no longer seen: take it off openIssues (%s)", issue, task)
		}
	}
	for _, s := range res.Seen {
		t.Log(s)
	}
}
