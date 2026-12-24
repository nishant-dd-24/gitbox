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
	"strconv"
	"strings"
	"testing"
	"time"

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

// The page in a real browser (F-09): testdata/browsercheck.mjs opens it in
// an installed Chrome or Edge. Without one, or without Node, the test is
// skipped and says so, unless GITBOX_TEST_REQUIRE names "browser", as in CI.
// GITBOX_SHOTS=DIR also writes a picture of every view it looks at.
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
			ws.hist = &gitop.Log{Commits: []gitop.Commit{{ID: "eeeeeeeeeeee", Subject: "Event list with dates", Author: "Rohan Iyer", When: 1767600000}, {ID: "ffffffffffff", Subject: strings.Repeat("a long message ", 33), Author: "Asha Kulkarni", When: 1767500000}}}
			if linux {
				return
			}
			o.Repo = "wad-lab/CampusEvents"
			o.Trusted = &uiview.Trusted{Path: `C:\Users\student\source\repos\CampusEvents`, Facts: []string{"First fact.", "Second fact.", "Third fact."}, Managed: true}
			o.EditCommand, o.Contract, o.Sandbox, o.Diagnose = "", nil, "none: Managed Mode has no sandbox", nil
			o.Backup = &app.BackupLink{State: func() app.BackupState {
				return app.BackupState{Repo: "wad-lab/CampusEvents", Editor: "Visual Studio", CanSign: true, Account: "asha-k", Time: time.Date(2026, 12, 24, 13, 23, 0, 0, time.Local)}
			}, SignOut: func(context.Context) error { return nil }}
			o.Editor = ws.editor()
			if name == "steps" { // nobody is signed in to GitHub
				ws.saveErr = noName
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
	add("break", "breaks", 0, false)

	script, _ := filepath.Abs("testdata/browsercheck.mjs")
	js, _ := json.Marshal(scenes)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, script)
	cmd.Env = append(os.Environ(), "GITBOX_BROWSER="+browser, "GITBOX_SCENES="+string(js), "GITBOX_PROFILE="+t.TempDir())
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
	// Windows starts no browser for a standard user who is signed in over SSH
	// only. That is no fault of the page.
	if n := len(res.Failures); n == 1 && !need && strings.Contains(res.Failures[0].Said, "ProcessSingleton") {
		t.Skipf("the browser cannot run in this Windows session, so how the page looks is not checked here: %s", res.Failures[0].Said)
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
