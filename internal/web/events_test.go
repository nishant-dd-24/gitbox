package web

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// One list, by time, in which nothing is said twice, with what can be done
// beside it (T-06).
func TestAPIHistory(t *testing.T) {
	id := func(c string) string { return strings.Repeat(c, 40) }
	at := time.Now().Add(-time.Hour)
	when := func(min int) int64 { return at.Add(time.Duration(min) * time.Minute).Unix() }
	entry := func(min int, op, summary, before, after string, files ...string) activity.Entry {
		e := activity.Entry{Time: at.Add(time.Duration(min) * time.Minute), Op: op, Summary: summary, Files: files, Where: activity.Local, Reversible: activity.Reversible, Undo: "x", Copy: "copy-" + op}
		if before != "" {
			e.Before = id(before)
		}
		if after != "" {
			e.After = id(after)
		}
		return e
	}
	commits := []gitop.Commit{
		{ID: id("7"), Parents: []string{id("6"), id("5")}, Subject: "Combine Rohan Iyer's work with mine", Author: "Asha Kulkarni", When: when(50)},
		{ID: id("6"), Parents: []string{id("4")}, Subject: "Registration page", Author: "Asha Kulkarni", When: when(40)},
		{ID: id("5"), Parents: []string{id("4")}, Subject: "Contact page", Author: "Rohan Iyer", When: when(35)},
		{ID: id("4"), Parents: []string{id("3")}, Subject: "Footer", Author: "Rohan Iyer", When: when(20)},
		{ID: id("3"), Parents: []string{id("2")}, Subject: "Colours", Author: "Rohan Iyer", When: when(15)},
		{ID: id("2"), Parents: []string{id("1")}, Subject: "Start page", Author: "Asha Kulkarni", When: when(5)},
		{ID: id("1"), Subject: "Merge branch 'main' of x", Author: "Asha Kulkarni", When: when(1)},
	}
	entries := []activity.Entry{ // newest first, as the log gives them
		entry(51, "finish", "Finished after settling conflicts.", "", "7"),
		entry(49, "resolve", "Settled 1 file by keeping both.", "", "", "a.aspx"),
		entry(48, "combine", "Combining GitHub's work stopped at conflicts in 1 file.", "6", "", "a.aspx"),
		entry(45, "bring-files", "Brought back 2 files.", "", "", "Register.aspx", "Site.css"),
		entry(44, "discard", "Discarded changes since the last checkpoint.", "", "", "Register.aspx", "Register.aspx.cs", "Site.css"),
		entry(41, "save", "Saved a checkpoint.", "", "6"),
		entry(39, "reset", "Moved main back to 4444444 (mixed).", "9", "4"),
		entry(38, "save", "Saved a checkpoint.", "", "9"),
		entry(30, "get", "Got the latest checkpoints from GitHub.", "2", "4"),
		entry(12, "restore", `Restored recovery snapshot 20261224T092751Z-e099bcfc into a new folder, C:\Users\asha\CampusEvents-2.`, "", ""),
		entry(10, "upload", "Uploaded main to GitHub.", "1", "2"),
		entry(6, "save", "Saved a checkpoint.", "", "2"),
	}
	entries[2].Stopped = true
	r := newAPIRig(t, func(o *Options) {
		managedPage(o)
		o.Activity = func(int) ([]activity.Entry, int, error) { return entries, 0, nil }
	})
	r.ws.hist, r.ws.st.Ahead = &gitop.Log{Commits: commits}, 2
	list := func() string {
		_, h := r.call("GET", "/api/history", nil)
		var out []string
		for _, e := range h["events"].([]any) {
			e := e.(map[string]any)
			l := fmt.Sprintf("%s: %s", e["who"], e["what"])
			for _, k := range []string{"shared", "undo", "new", "bring", "copy"} {
				if v := e[k]; v != nil {
					l += fmt.Sprintf(" %s=%.9v", k, v)
				}
			}
			out = append(out, l)
		}
		return strings.Join(out, "\n")
	}
	want := `You: Combine Rohan Iyer's work with mine shared=no undo=777777777
This PC: Brought back 2 files copy=copy-brin
This PC: Undid the changes to 3 files bring=copy-disc copy=copy-disc
You: Registration page shared=no new=true
This PC: Took back the newest checkpoint copy=copy-rese
Rohan Iyer: Contact page shared=yes new=true
This PC: Got 2 checkpoints from Rohan Iyer copy=copy-get
Rohan Iyer: Footer shared=yes new=true
Rohan Iyer: Colours shared=yes new=true
This PC: Restored a copy into a new folder, C:\Users\asha\CampusEvents-2 copy=copy-rest
This PC: Uploaded 1 checkpoint
You: Start page shared=yes new=true
You: Combined two versions shared=yes`
	if got := list(); got != want {
		t.Errorf("got\n%s\nnot\n%s", got, want)
	}
	// Just after getting the latest that can be undone, and nothing before.
	commits, entries = commits[3:], entries[8:]
	r.ws.hist, r.ws.st.Ahead = &gitop.Log{Commits: commits}, 0
	if got := list(); !strings.Contains(got, "from Rohan Iyer undo=444444444 copy") || strings.Count(got, "undo=") != 1 {
		t.Errorf("after getting the latest:\n%s", got)
	}
	// What was got is not all in the list: it is said without a number.
	r.ws.hist = &gitop.Log{Commits: commits[:1], More: true}
	if got := list(); !strings.Contains(got, "This PC: Got the latest from GitHub") {
		t.Errorf("a part of it:\n%s", got)
	}

	// Many are quick.
	var many []gitop.Commit
	for i := range 500 {
		many = append(many, gitop.Commit{ID: fmt.Sprintf("%040d", 1000-i), Parents: []string{fmt.Sprintf("%040d", 999-i)}, Subject: "x", Author: "Rohan Iyer", When: when(-i)})
	}
	entries = nil
	for i := range 200 {
		entries = append(entries, activity.Entry{Op: "get", Time: time.Now(), Before: many[300].ID, After: many[i].ID})
	}
	r.ws.hist = &gitop.Log{Commits: many}
	start := time.Now()
	if got := strings.Count(list(), "\n"); got != 699 || time.Since(start) > 2*time.Second {
		t.Errorf("%d lines after %v", got+1, time.Since(start))
	}

	// One half fails: the other is shown.
	r.api.o.Activity = func(int) ([]activity.Entry, int, error) { return nil, 0, fmt.Errorf("the log cannot be read") }
	if _, h := r.call("GET", "/api/history", nil); len(h["events"].([]any)) != 500 || !strings.Contains(text(h["failed"]), "the log cannot be read") {
		t.Errorf("without the log: %v", h["failed"])
	}

	if _, e := r.call("GET", "/api/event?id=x", nil); !strings.Contains(text(e["rows"]), "Register page") || len(e["rows"].([]any)) != 2 {
		t.Errorf("an open checkpoint: %v", e)
	}
	if _, e := r.call("GET", "/api/event?id=first", nil); e["first"] != true {
		t.Errorf("the first one: %v", e)
	}
}

// What was undone comes back, with a question where it was changed since.
func TestAPIBring(t *testing.T) {
	r := newAPIRig(t, managedPage)
	r.ws.copy = "copy"
	_, rv := r.call("POST", "/api/plan", map[string]any{"op": "discard"})
	_, res := r.call("POST", "/api/run", map[string]any{"id": rv["id"]})
	if res["said"] != "Undid the changes to 1 file" || res["bring"] != "copy" || res["files"] != 1.0 {
		t.Fatalf("%v", res)
	}
	r.ws.held = []app.CopyFile{{Path: "a.txt", There: true, Had: true}, {Path: "same.txt", Same: true, There: true, Had: true}, {Path: "big.bin", Missing: "it is too large"}}
	bring := func(body map[string]any) (int, string) {
		t.Helper()
		code, out := r.call("POST", "/api/bring", body)
		return code, text(out)
	}
	if code, out := bring(map[string]any{"copy": "copy"}); code != 200 || !strings.Contains(out, `"said":"Brought back 1 file"`) || !strings.Contains(out, "The copy does not have big.bin: it is too large.") {
		t.Errorf("%d %s", code, out)
	}
	r.ws.took = nil
	r.ws.held = []app.CopyFile{{Path: "a.txt", Changed: true, There: true, Had: true}, {Path: "b.txt", Changed: true, Had: true}, {Path: "c.txt", Changed: true, There: true}}
	code, out := bring(map[string]any{"copy": "copy", "over": []string{"a.txt"}})
	if code != 200 || strings.Contains(out, "a.txt") || !strings.Contains(out, `"path":"b.txt","what":"It was deleted after the undo."`) || !strings.Contains(out, "Delete it again") || len(r.ws.took) != 0 {
		t.Errorf("%d %s %q", code, out, r.ws.took)
	}
	if code, out := bring(map[string]any{"copy": "copy", "over": []string{"a.txt"}, "leave": []string{"b.txt", "c.txt"}}); code != 200 || !strings.Contains(out, "Brought back 1 file") || strings.Join(r.ws.took, " ") != "bring:a.txt:b.txt,c.txt" {
		t.Errorf("%d %s %q", code, out, r.ws.took)
	}
	if code, out := bring(map[string]any{"copy": "copy", "leave": []string{"a.txt", "b.txt", "c.txt"}}); code != 200 || !strings.Contains(out, "Kept the files as they are now") {
		t.Errorf("%d %s", code, out)
	}
	if code, out := bring(map[string]any{"copy": "gone"}); code != 409 || !strings.Contains(out, "That copy is not there any more.") {
		t.Errorf("a copy that is gone: %d %s", code, out)
	}
	if code, _ := newAPIRig(t, nil).call("POST", "/api/bring", map[string]any{"copy": "x"}); code != 404 {
		t.Errorf("on Linux: %d", code)
	}
}

// Getting and combining can be undone (T-08), and older checkpoints with a
// new one.
func TestAPIGoBack(t *testing.T) {
	r := newAPIRig(t, managedPage)
	r.ws.clean = true
	for op, want := range map[string]string{"get": "back:b:a", "combine": "back::"} {
		r.ws.took = nil
		_, rv := r.call("POST", "/api/plan", map[string]any{"op": op})
		_, res := r.call("POST", "/api/run", map[string]any{"id": rv["id"]})
		undo, _ := res["undo"].(string)
		if code, out := r.call("POST", "/api/undo", map[string]any{"id": undo}); code != 200 || out["text"] != nil || out["said"] != "Your project is as it was before" || strings.Join(r.ws.took, " ") != want {
			t.Errorf("%s: %d %v, asked for %q", op, code, out, r.ws.took)
		}
	}
	r.ws.took = nil
	if code, out := r.call("POST", "/api/undo", map[string]any{"id": "abc", "new": true}); code != 200 || out["said"] != "Undid “Old work” with a new checkpoint" || strings.Join(r.ws.took, " ") != "new:abc" {
		t.Errorf("%d %v %q", code, out, r.ws.took)
	}
	if code, out := r.call("POST", "/api/undo", map[string]any{"id": "later", "new": true}); code != 409 || !strings.Contains(text(out), "Later checkpoints changed the same lines") {
		t.Errorf("%d %v", code, out)
	}
	// Elsewhere there is no such button.
	r = newAPIRig(t, nil)
	_, rv := r.call("POST", "/api/plan", map[string]any{"op": "get"})
	if _, res := r.call("POST", "/api/run", map[string]any{"id": rv["id"]}); res["undo"] != nil {
		t.Errorf("on Linux: %v", res)
	}
}
