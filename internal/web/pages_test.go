package web

import (
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

const twoPlaces = `diff --git a/Events.aspx b/Events.aspx
index 1..2 100644
--- a/Events.aspx
+++ b/Events.aspx
@@ -10,7 +10,8 @@ <asp:Content>
 <h1>Events</h1>
-<p>Soon</p>
+<p>On 12 January</p>
 <hr />
+<asp:GridView runat="server" />
 </asp:Content>
@@ -40,2 +41,1 @@
 a
--- a comment
diff --git a/new.css b/new.css
new file mode 100644
--- /dev/null
+++ b/new.css
@@ -0,0 +1,2 @@
+body {
+}
diff --git a/logo.png b/logo.png
Binary files differ
`

// Before and Now, without the lines around them and without any of the
// patch's own signs.
func TestPlaces(t *testing.T) {
	d := &gitop.Diff{Patch: twoPlaces, Files: []gitop.DiffFile{{Path: "Events.aspx", Added: 2, Deleted: 2}, {Path: "new.css", Added: 2}, {Path: "logo.png", Binary: true}, {Path: "film.mp4", Large: true}}}
	ls, _ := splitPatch(d.Patch)
	got := text(placesOf(ls, d.Files))
	want := text([]placeJSON{
		{Path: "Events.aspx", Line: "10", Before: []string{"<p>Soon</p>", "<hr />"}, Now: []string{"<p>On 12 January</p>", "<hr />", `<asp:GridView runat="server" />`}},
		{Path: "Events.aspx", Line: "41", Before: []string{"-- a comment"}},
		{Path: "new.css", Line: "1", Now: []string{"body {", "}"}},
		{Path: "logo.png", Note: "This file is not text, so there is nothing to show here."},
		{Path: "film.mp4", Note: "This file is too large to show here."},
	})
	if got != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
	if n := countPlaces(d); n["Events.aspx"] != 2 || n["new.css"] != 1 || n["logo.png"] != 0 {
		t.Errorf("%v", n)
	}
}

func TestAPIRows(t *testing.T) {
	r := newAPIRig(t, managedPage)
	r.ws.st.Files = []gitop.File{
		{Path: "a.go", Kind: gitop.KindChanged, Index: ".", Worktree: "M"},
		{Path: "Admin/Register.aspx.cs", Kind: gitop.KindUntracked, Index: "?", Worktree: "?"},
		{Path: "Admin/Register.aspx", Kind: gitop.KindUntracked, Index: "?", Worktree: "?"},
		{Path: "App_Code/Database.cs", Kind: gitop.KindChanged, Index: ".", Worktree: "M"},
	}
	if _, out := r.call("GET", "/api/changes", nil); len(out["what"].(map[string]any)) != 0 {
		t.Errorf("before the project was read: %v", out)
	}
	_, st := r.call("GET", "/api/status", nil)
	if s := text(st["rows"]); !strings.HasPrefix(s, `[{"files":["Admin/Register.aspx","Admin/Register.aspx.cs"],"id":"Admin/Register.aspx","name":"Register page","short":"Register.aspx, Register.aspx.cs","what":"New"}`) || !strings.Contains(s, `"short":"in App_Code"`) {
		t.Errorf("%s", s)
	}
	_, out := r.call("GET", "/api/changes", nil)
	if w := out["what"].(map[string]any); w["a.go"] != "1 place" || w["Admin/Register.aspx"] != "New" {
		t.Errorf("%v", w)
	}
	_, out = r.call("GET", "/api/diff?path=a.go", nil)
	if s := text(out); out["lines"] != nil || !strings.Contains(s, `"before":["old"],"line":"3","now":["new \\x1b[31mred`) || strings.Contains(s, "@@") {
		t.Errorf("%s", s)
	}
}
