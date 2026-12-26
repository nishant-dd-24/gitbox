package managed

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/vstudio"
)

func text(s string) *string { return &s }

// A copy holds what Visual Studio has not saved, says so, and leaves the
// files alone (WINDOWS.md §10, S2).
func TestCopiesHoldUnsavedTyping(t *testing.T) {
	r := newRig(t)
	page := r.write("WebShop/Default.aspx", "saved")
	r.write("WebShop/Style.css", "a {}")
	r.write("WebShop/App_Data/Shop.mdf", "database") // Git ignores it
	var said []string
	s, err := r.p.Start(context.Background(), StartOptions{Self: r.run.Self, Notice: func(m string) { said = append(said, m) }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.End(context.Background())
	answer := &Editors{}
	s.Copies.Ask = func() *Editors { return answer }
	copies := func() []recovery.Info {
		t.Helper()
		if err := s.CopyNow(context.Background()); err != nil {
			t.Fatal(err)
		}
		all, err := s.Copies.Store.List()
		if err != nil {
			t.Fatal(err)
		}
		return all
	}
	before := len(copies())

	answer = &Editors{Unsaved: []Unsaved{
		{Path: "webshop/default.aspx", Kind: vstudio.KindDocument, Text: text("typed")},
		{Path: "WebShop/Style.css", Kind: vstudio.KindDocument, Text: text("a {}")}, // typed and taken back
		{Path: "WebShop/App_Data/Shop.mdf", Kind: vstudio.KindDocument, Text: text("x")},
		{Path: "WebShop/New.aspx", Kind: vstudio.KindDocument, Text: text("not on the disk")},
		{Path: "WebShop/WebShop.csproj", Kind: vstudio.KindProject, Why: "only once it is saved"},
	}}
	all := copies()
	if len(all) != before+1 {
		t.Fatalf("%d copies, want %d", len(all), before+1)
	}
	m := all[len(all)-1].Manifest
	got := map[string]string{}
	for _, e := range m.Files {
		b, _, err := s.Copies.Store.ReadBlob(&e, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if e.Unsaved {
			got[e.Path] = string(b)
		}
	}
	if len(got) != 2 || got["WebShop/Default.aspx"] != "typed" || got["WebShop/New.aspx"] != "\xEF\xBB\xBFnot on the disk" {
		t.Errorf("kept as typed: %q", got)
	}
	if !strings.Contains(m.NoTyping, "WebShop.csproj: only once") || len(said) != 1 {
		t.Errorf("note %q, said %q", m.NoTyping, said)
	}
	if b, _ := os.ReadFile(page); string(b) != "saved" {
		t.Errorf("the file now has %q", b)
	}
	if n := len(copies()); n != len(all) {
		t.Errorf("the same typing was copied twice")
	}

	// No usable answer: the saved files, and a word about it.
	answer = &Editors{Silent: []string{"it is busy or shows a dialog"}}
	all = copies()
	m = all[len(all)-1].Manifest
	if slices.ContainsFunc(m.Files, func(e recovery.Entry) bool { return e.Unsaved }) || !strings.Contains(m.NoTyping, "no usable answer") {
		t.Errorf("%+v %q", m.Files, m.NoTyping)
	}
	if len(said) != 2 || !strings.Contains(said[1], "shows a dialog") {
		t.Errorf("said %q", said)
	}
}

func TestEditors(t *testing.T) {
	r := newRig(t)
	at := func(rel string) string { return filepath.Join(r.p.Folder, rel) }
	open, err := vstudio.Windows()
	if err != nil {
		t.Fatal(err)
	}
	me := uint32(os.Getpid()) // not a Visual Studio: it counts as closed
	e := editorsOf(r.p.Folder, []uint32{me}, []vstudio.Window{{PID: me, Trouble: "busy"}}, "late")
	if len(open) == 0 && (len(e.Silent) != 0 || len(e.Unsaved) != 0) {
		t.Errorf("a closed window: %+v", e)
	}
	e = editorsOf(r.p.Folder, []uint32{1, 2, me}, []vstudio.Window{
		{PID: 1, Unsaved: []vstudio.File{{Path: at("a.cs"), Kind: "document", Text: text("1")}, {Path: `C:\Windows\x.cs`, Kind: "document"}, {Path: "New1.txt", Kind: "document"}}},
		{PID: 2, Unsaved: []vstudio.File{{Path: at("A.CS"), Kind: "document", Text: text("2")}}},
	}, "late")
	if len(e.Unsaved) != 1 || e.Unsaved[0].Path != "a.cs" || !strings.Contains(e.Unsaved[0].Why, "two Visual Studio windows") {
		t.Errorf("%+v", e)
	}
}

func TestNote(t *testing.T) {
	if got := note("a\r\nb"); got != "a  b" {
		t.Errorf("%q", got)
	}
	long := note(strings.Repeat("नमस्ते ", 1000))
	if len(long) > recovery.MaxNote || !strings.HasSuffix(long, "…") {
		t.Errorf("%d bytes", len(long))
	}
}
