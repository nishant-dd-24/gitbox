package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
)

// The page itself (PLAN 16.3): testdata/pagecheck.mjs runs app.js in a
// small stand-in for a browser's DOM, against this package's real
// server and API, and checks what each view draws. It needs Node; with
// none on the PATH the test is skipped and says so. It is not a
// browser: layout, fonts, colours and focus rings are checked by eye
// only (16.4).
func TestPageDrawsEveryView(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on the PATH; the page's views are not checked here")
	}
	assets, _ := filepath.Abs("assets")
	script, _ := filepath.Abs("testdata/pagecheck.mjs")
	long := strings.Repeat("deeply/nested/", 8) + "file-with-a-long-name.go"
	cases := []struct {
		name  string
		mod   func(*Options)
		ws    func(*fakeWS)
		after func(*testing.T, *apiRig)
	}{
		{name: "workbench", after: func(t *testing.T, r *apiRig) {
			if len(r.ws.saved) != 1 || r.ws.saved[0] != "Update a.go" {
				t.Errorf("checkpoints saved: %q", r.ws.saved)
			}
			if len(r.ws.discard) != 0 {
				t.Errorf("going back from the undo review undid %v", r.ws.discard)
			}
			if len(r.rec.restored) != 1 || len(r.rec.discarded) != 0 {
				t.Errorf("snapshots restored %v, discarded %v", r.rec.restored, r.rec.discarded)
			}
			select {
			case <-r.ended:
			default:
				t.Error("ending from the page did not end the interface")
			}
		}},
		{name: "blocked", mod: func(o *Options) {
			o.App, o.Contract, o.LevelChosen = nil, nil, false
			o.Blocked = []string{"bwrap is missing. Install it, then start Gitbox again."}
		}},
		{name: "choose", mod: func(o *Options) { o.LevelChosen = false }},
		{name: "extremes", ws: func(ws *fakeWS) {
			ws.st.Merging = "abc"
			ws.st.Files = nil
			for i := 0; i < 148; i++ {
				ws.st.Files = append(ws.st.Files, gitop.File{Path: fmt.Sprintf("pkg%d/file%d.go", i%7, i), Kind: gitop.KindChanged, Index: ".", Worktree: "M"})
			}
			ws.st.Files = append(ws.st.Files,
				gitop.File{Path: long, Kind: gitop.KindChanged, Index: ".", Worktree: "M"},
				gitop.File{Path: "both.go", Kind: gitop.KindConflict, Index: "U", Worktree: "U"})
			ws.hist = &gitop.Log{Commits: []gitop.Commit{{ID: "eeeeeeeeeeee", Subject: strings.Repeat("x", 500), Author: "B", When: 1767600000}}}
		}},
		{name: "clean", ws: func(ws *fakeWS) { ws.st.Files = nil }},
		{name: "trusted", mod: func(o *Options) {
			o.Trusted = &uiview.Trusted{Path: "/home/ada/proj", Facts: []string{"First fact.", "Second fact.", "Third fact."}}
			o.EditCommand = ""
		}},
		// A review and a checkpoint fail in the API's words, not with a
		// bare status number (F-17).
		{name: "refused", ws: func(ws *fakeWS) {
			ws.planErr = func(paths []string) error {
				if len(paths) < 2 {
					return nil
				}
				return &app.Problem{What: "A file has a control character in its name.", Safe: "Nothing was saved.", Next: "Rename it, then try again.", Details: "in dir/new.txt"}
			}
			ws.saveErr = errors.New("the disk is full")
		}, after: func(t *testing.T, r *apiRig) {
			if len(r.ws.saved) != 0 {
				t.Errorf("checkpoints saved: %q", r.ws.saved)
			}
		}},
		{name: "signin", after: nil},
		{name: "teardown", after: nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var srv *Server
			r := newAPIRig(t, func(o *Options) {
				if c.mod != nil {
					c.mod(o)
				}
				end := o.End
				o.End = func() {
					end()
					srv.Close()
				}
			})
			if c.ws != nil {
				c.ws(r.ws)
			}
			dir := t.TempDir()
			os.Chmod(dir, 0o700)
			var lerr error
			srv, lerr = Listen(Config{RuntimeDir: dir, API: r.api})
			if lerr != nil {
				t.Fatal(lerr)
			}
			go srv.Serve()
			t.Cleanup(func() { srv.Close() })
			base := "http://127.0.0.1:" + strconv.Itoa(srv.Port())
			if c.name == "signin" {
				r.api.ShowSignIn(&SignInCode{URI: "github.com/login/device", Code: "ABCD-1234", Expires: time.Now().Add(14*time.Minute + 30*time.Second)})
			}
			if c.name == "teardown" {
				r.api.Teardown(uiview.Teardown{What: "save a checkpoint", Ended: time.Now(), Destroyed: true,
					Steps: []uiview.TeardownStep{{Name: "stop processes", State: "done"}}})
				r.api.Teardown(uiview.Teardown{What: "upload", Ended: time.Now(), Destroyed: false,
					Steps: []uiview.TeardownStep{{Name: "stop processes", State: "done"}, {Name: "remove the session directory", State: "FAILED", Err: "device or resource busy", Tries: 3}}})
			}
			cookie := pageSignIn(t, srv, base)
			cmd := exec.Command(node, script)
			cmd.Env = append(os.Environ(), "GITBOX_BASE="+base, "GITBOX_COOKIE="+cookie, "GITBOX_ASSETS="+assets, "SCENARIO="+c.name)
			var out, errb bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &errb
			if err := cmd.Run(); err != nil {
				t.Fatalf("node: %v\n%s", err, errb.String())
			}
			var res struct{ Failures, Seen []string }
			if err := json.Unmarshal(out.Bytes(), &res); err != nil {
				t.Fatalf("pagecheck: %v\n%s\n%s", err, out.String(), errb.String())
			}
			for _, f := range res.Failures {
				t.Error(f)
			}
			if t.Failed() || testing.Verbose() {
				for _, s := range res.Seen {
					t.Log(s)
				}
			}
			if c.after != nil {
				c.after(t, r)
			}
		})
	}
}

// pageSignIn signs in as the browser would, from the launch file, and
// returns the cookie as name=value.
func pageSignIn(t *testing.T, s *Server, base string) string {
	t.Helper()
	b, err := os.ReadFile(s.LaunchPath())
	if err != nil {
		t.Fatal(err)
	}
	m := tokenRE.FindStringSubmatch(string(b))
	if m == nil {
		t.Fatal("no token in the launch file")
	}
	req, _ := http.NewRequest("POST", base+"/auth", strings.NewReader("t="+m[1]))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "null")
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cl.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(resp.Cookies()) != 1 {
		t.Fatalf("sign-in: %d, cookies %v", resp.StatusCode, resp.Cookies())
	}
	c := resp.Cookies()[0]
	return c.Name + "=" + c.Value
}
