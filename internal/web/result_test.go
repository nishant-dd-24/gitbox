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

// The newest version, some new checkpoints, and more than fit on a line.
func TestGot(t *testing.T) {
	a := newAPIRig(t, managedPage).api
	some := func(n int) *gitop.Log {
		l := &gitop.Log{}
		for range n {
			l.Commits = append(l.Commits, gitop.Commit{ID: "abc", Subject: "x"})
		}
		return l
	}
	for _, c := range []struct {
		mv    gitop.Moved
		l     *gitop.Log
		said  string
		lines int
	}{
		{gitop.Moved{Old: "a", New: "a"}, nil, "You have the newest version", 0},
		{gitop.Moved{Old: "a", New: "b"}, some(1), "Got 1 new checkpoint", 1},
		{gitop.Moved{Old: "a", New: "b"}, some(9), "Got 9 new checkpoints", 6},
		{gitop.Moved{Old: "a", New: "b"}, &gitop.Log{Commits: some(50).Commits, More: true}, "Got more than 50 new checkpoints", 6},
	} {
		if r := a.got(&c.mv, c.l); r.Said != c.said || len(r.Lines) != c.lines {
			t.Errorf("%+v, not %q with %d lines", r, c.said, c.lines)
		}
	}
}
