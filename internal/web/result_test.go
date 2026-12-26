package web

import (
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// A checkpoint with nothing to decide needs no second press; each thing to
// decide is one question with what solves it (W-04).
func TestAPISaveAsks(t *testing.T) {
	r := newAPIRig(t, managedPage)
	ask := func(paths ...string) (bool, string, map[string]any) {
		t.Helper()
		code, rv := r.call("POST", "/api/plan", map[string]any{"op": "save", "paths": paths})
		if code != 200 {
			t.Fatalf("%d %v", code, rv)
		}
		return rv["quick"].(bool), text(rv["ask"]), rv
	}
	if quick, a, _ := ask(); !quick || a != "null" {
		t.Errorf("nothing to decide: %v %s", quick, a)
	}
	r.ws.unsaved = app.EditorState{Name: "Visual Studio", Unsaved: []app.UnsavedFile{{Path: "a.cs"}}}
	if quick, a, _ := ask(); quick || !strings.Contains(a, "What is not saved in Visual Studio would be missing") {
		t.Errorf("typing not saved: %v %s", quick, a)
	}
	// No answer is no question: the facts say that Gitbox cannot tell.
	r.ws.unsaved = app.EditorState{Name: "Visual Studio", Silent: "it is busy"}
	if quick, a, _ := ask(); !quick || a != "null" {
		t.Errorf("no answer from the editor: %v %s", quick, a)
	}
	r.ws.unsaved = app.EditorState{}
	r.ws.apart = []string{"Pages/Register.aspx.designer.cs"}
	if quick, a, rv := ask("a.go"); quick || !strings.Contains(a, "Register.aspx.designer.cs would be left out") || text(rv["whole"]) != `["Pages/Register.aspx.designer.cs"]` {
		t.Errorf("half a page: %v %s", quick, a)
	}
	r.ws.apart = nil
	r.api.o.Size = func(p string) int64 {
		if p == "dir/new.txt" {
			return 240 << 20
		}
		return githubMost
	}
	if quick, a, rv := ask(); quick || !strings.Contains(a, "new.txt has 240 MB. GitHub takes no file over 100 MB") || text(rv["leave"]) != `["dir/new.txt"]` {
		t.Errorf("a file too large for GitHub: %v %s", quick, a)
	}
}

// What loses something is always looked at first; the others are not. On
// Linux those with Git's own words see the command first.
func TestAPIQuick(t *testing.T) {
	for _, c := range []struct {
		name  string
		mod   func(*Options)
		quick string
	}{
		{"a student", managedPage, "save upload get combine"},
		{"Managed Mode, expert", func(o *Options) { managedPage(o); o.Level = "expert" }, "save upload get combine"},
		{"Linux, beginner", func(o *Options) {}, "save upload get"},
		{"Linux, expert", func(o *Options) { o.Level = "expert" }, ""},
	} {
		r := newAPIRig(t, c.mod)
		var got []string
		for _, op := range []string{"save", "upload", "get", "discard", "combine", "abort"} {
			if _, rv := r.call("POST", "/api/plan", map[string]any{"op": op}); rv["quick"] == true {
				got = append(got, op)
			}
		}
		if s := strings.Join(got, " "); s != c.quick {
			t.Errorf("%s: %q without a question, not %q", c.name, s, c.quick)
		}
	}
}

func TestAPIUndo(t *testing.T) {
	r := newAPIRig(t, managedPage)
	_, rv := r.call("POST", "/api/plan", map[string]any{"op": "save"})
	_, res := r.call("POST", "/api/run", map[string]any{"id": rv["id"], "text": "Registration page\n\nWith a photo."})
	if res["said"] != "Saved “Registration page”" || res["undo"] == nil {
		t.Fatalf("%v", res)
	}
	code, out := r.call("POST", "/api/undo", map[string]any{"id": res["undo"]})
	if code != 200 || !strings.HasPrefix(out["text"].(string), "Registration page") || len(r.ws.saved) != 0 {
		t.Errorf("%d %v", code, out)
	}
	if _, st := r.call("GET", "/api/state", nil); st["draft"] != out["text"] {
		t.Errorf("the message is not kept: %v", st["draft"])
	}
	if code, out := r.call("POST", "/api/undo", map[string]any{"id": res["undo"]}); code != 409 || !strings.Contains(text(out), "not the newest one") {
		t.Errorf("taken back twice: %d %v", code, out)
	}
}

// The newest version, some new checkpoints, and more than fit on a line: with
// who made them.
func TestGot(t *testing.T) {
	a, git := newAPIRig(t, managedPage).api, newAPIRig(t, func(o *Options) { managedPage(o); o.Level = "expert" }).api
	some := func(n int, more bool, who ...string) *gitop.Log {
		l := &gitop.Log{More: more}
		for i := range n {
			l.Commits = append(l.Commits, gitop.Commit{ID: "abc", Subject: []string{"Contact page.", "Footer", "Merge branch 'main' of x", "Colours"}[i%4], Author: who[i%len(who)]})
		}
		return l
	}
	moved := gitop.Moved{Old: "a", New: "b"}
	for _, c := range []struct {
		mv   gitop.Moved
		l    *gitop.Log
		said string
		git  string
		n    int
	}{
		{gitop.Moved{Old: "a", New: "a"}, nil, "You have the newest version", "You have the newest version", 0},
		{moved, some(2, false, "Rohan Iyer"), "Got 2 checkpoints from Rohan Iyer: Contact page, Footer", "Got 2 checkpoints from Rohan Iyer", 2},
		{moved, some(1, false, "Asha Kulkarni"), "Got 1 checkpoint of yours from another PC: Contact page", "Got 1 checkpoint of yours from another PC", 1},
		{moved, some(9, false, "Rohan Iyer", "Meera Nair"), "Got 9 checkpoints from Meera Nair and Rohan Iyer: Contact page, Footer, Combined two versions and 6 more", "Got 9 checkpoints from Meera Nair and Rohan Iyer", 6},
		{moved, some(50, true, ""), "Got more than 50 checkpoints from GitHub: Contact page, Footer, Combined two versions and more", "Got more than 50 checkpoints from GitHub", 6},
	} {
		if r := a.got(&c.mv, c.l); r.Said != c.said || len(r.Lines) != 0 {
			t.Errorf("%+v, not %q", r, c.said)
		}
		if r := git.got(&c.mv, c.l); r.Said != c.git || len(r.Lines) != c.n {
			t.Errorf("%+v, not %q with %d lines", r, c.git, c.n)
		}
	}
}

// Uploading never ends in a refusal because somebody else was faster (T-02),
// and neither does getting the latest (T-03).
func TestAPIUploadGoesOn(t *testing.T) {
	behind := &app.Problem{Kind: app.ProblemBehind, What: "Someone uploaded newer changes."}
	press := func(r *apiRig, op string) (int, map[string]any) {
		t.Helper()
		code, rv := r.call("POST", "/api/plan", map[string]any{"op": op})
		if code != 200 || rv["quick"] != true {
			t.Fatalf("%s: %d %v", op, code, rv)
		}
		return r.call("POST", "/api/run", map[string]any{"id": rv["id"]})
	}
	const before = "Rohan Iyer had uploaded 1 checkpoint before you, so nothing is uploaded yet"
	for _, c := range []struct {
		name    string
		op      string
		set     func(ws *fakeWS)
		said    string
		lines   string
		uploads int
		called  string
	}{
		{"nothing new", "upload", func(ws *fakeWS) {}, "Uploaded 2 checkpoints", "", 1, ""},
		{"somebody was faster", "upload", func(ws *fakeWS) { ws.upErr, ws.fetched, ws.clean = []error{behind}, behind, true },
			"Combined: the project here has Rohan Iyer's work and yours now", before + ". Run the project once, then upload.", 0, "Combine Rohan Iyer's work with mine"},
		{"and changed the same lines", "upload", func(ws *fakeWS) { ws.upErr, ws.fetched = []error{behind}, behind }, before, "", 0, "Combine Rohan Iyer's work with mine"},
		{"it only looked so", "upload", func(ws *fakeWS) { ws.upErr = []error{behind} }, "Uploaded 2 checkpoints", "", 1, ""},
		{"get, and both have new work", "get", func(ws *fakeWS) {
			ws.getErr, ws.clean = &app.Problem{Kind: app.ProblemDiverged, What: "Both."}, true
		}, "Combined: the project here has Rohan Iyer's work and yours now", "Run the project once before you upload it.", 0, "Combine Rohan Iyer's work with mine"},
		{"get", "get", func(ws *fakeWS) {}, "Got 1 checkpoint from Rohan Iyer: Theirs", "", 0, ""},
	} {
		r := newAPIRig(t, managedPage)
		c.set(r.ws)
		code, res := press(r, c.op)
		if code != 200 || res["said"] != c.said || !strings.Contains(text(res["lines"]), c.lines) || c.lines == "" && text(res["lines"]) != "[]" ||
			r.ws.uploads != c.uploads || strings.Join(r.ws.called, "|") != c.called {
			t.Errorf("%s: %d %v, %d uploads, combined %q", c.name, code, res, r.ws.uploads, r.ws.called)
		}
	}
	// Changes in the way are the user's to save first.
	r := newAPIRig(t, managedPage)
	r.ws.getErr = &app.Problem{Kind: app.ProblemLocalChanges, What: "Changes in the way."}
	if code, res := press(r, "get"); code != 409 || !strings.Contains(text(res), `"do":"save"`) {
		t.Errorf("changes in the way: %d %v", code, res)
	}
	// Not for ever, should GitHub be changed at every try.
	r = newAPIRig(t, managedPage)
	r.ws.upErr = []error{behind, behind, behind, behind, behind}
	if code, _ := press(r, "upload"); code != 409 || r.ws.uploads != 0 {
		t.Errorf("behind every time: %d", code)
	}
	// Elsewhere it is explained, as before.
	r = newAPIRig(t, nil)
	r.ws.upErr = []error{behind}
	if code, _ := press(r, "upload"); code != 409 {
		t.Errorf("on Linux: %d", code)
	}
}

func TestSides(t *testing.T) {
	for who, want := range map[string]string{
		"":                          "Combine GitHub's work with mine | GitHub's version | GitHub | GitHub's work and yours",
		"You":                       "Combine my work from another PC | the version from another PC | Other PC | your work from here and from another PC",
		"Rohan Iyer":                "Combine Rohan Iyer's work with mine | Rohan Iyer's version | Rohan Iyer's | Rohan Iyer's work and yours",
		"Rohan Iyer and Meera Nair": "Combine the work of Rohan Iyer and Meera Nair with mine | the team's version | Team | the work of Rohan Iyer and Meera Nair and yours",
		"3 people":                  "Combine the work of 3 people with mine | the team's version | Team | the work of 3 people and yours",
	} {
		s := sideOf("x", who)
		if got := strings.Join([]string{s.message(), s.version, s.column, s.both()}, " | "); got != want {
			t.Errorf("%q: %s", who, got)
		}
	}
}

// The page of a first upload has its last view until the student leaves it.
func TestAPIArrived(t *testing.T) {
	r := newAPIRig(t, func(o *Options) {
		managedPage(o)
		o.Arrived = &Arrived{Name: "StudentWeb", Folder: `C:\Users\lab\source\repos\StudentWeb`, Old: `D:\Student` + "\x1b[2J" + `Web`,
			Problem: &app.Problem{What: "GitHub did not take the upload.", Next: "Try again."}, LeftOut: []string{"keys/signing.pfx"}}
	})
	_, st := r.call("GET", "/api/state", nil)
	a, _ := st["arrived"].(map[string]any)
	if a == nil || a["name"] != "StudentWeb" || a["folder"] != `C:\Users\lab\source\repos\StudentWeb` || a["uploaded"] != false {
		t.Fatalf("%v", a)
	}
	if strings.Contains(a["old"].(string), "\x1b") {
		t.Errorf("not clean: %q", a["old"])
	}
	if pr, _ := a["problem"].(map[string]any); pr["what"] != "GitHub did not take the upload." || pr["next"] != "Try again." {
		t.Errorf("%v", a["problem"])
	}
	if out := a["leftOut"].([]any); len(out) != 1 || out[0] != "keys/signing.pfx" {
		t.Errorf("%v", a["leftOut"])
	}
	if out, ok := a["databases"].([]any); !ok || len(out) != 0 {
		t.Errorf("%v", a["databases"])
	}
	if code, _ := r.call("POST", "/api/arrived/done", map[string]any{}); code != 200 {
		t.Fatal(code)
	}
	if _, st := r.call("GET", "/api/state", nil); st["arrived"] != nil {
		t.Errorf("still there: %v", st["arrived"])
	}
	if _, st := newAPIRig(t, managedPage).call("GET", "/api/state", nil); st["arrived"] != nil {
		t.Errorf("nothing arrived: %v", st["arrived"])
	}
}
