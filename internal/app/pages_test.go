package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// changed makes files from words such as "M a.aspx", "? b.cs", "D c.css" and
// "R old.aspx>new.aspx".
func changed(words ...string) []gitop.File {
	var out []gitop.File
	for _, w := range words {
		code, p, _ := strings.Cut(w, " ")
		f := gitop.File{Path: p, Kind: gitop.KindChanged, Index: ".", Worktree: code}
		switch code {
		case "?":
			f.Kind, f.Index = gitop.KindUntracked, "?"
		case "R":
			f.Orig, f.Path, _ = strings.Cut(p, ">")
			f.Kind, f.Index, f.Worktree = gitop.KindRenamed, "R", "."
		case "U":
			f.Kind, f.Index = gitop.KindConflict, "U"
		}
		out = append(out, f)
	}
	return out
}

func TestPages(t *testing.T) {
	for _, c := range []struct {
		name  string
		files []gitop.File
		want  []string
	}{
		{"Web Forms", changed("M CampusEvents.csproj", "M Events.aspx", "M Events.aspx.cs", "? Register.aspx.designer.cs", "? Register.aspx.cs", "? Register.aspx",
			"M Site.Master", "M Site.Master.cs", "M Controls/Header.ascx", "M Content/Site.css", "M Content/print.css", "? Scripts/check.js", "M Web.config", "M Web.Release.config", "? Images/hall.JPG", "M Global.asax.cs", "M App_Code/Database.cs"),
			[]string{
				"Events page: Events.aspx, Events.aspx.cs = Changed",
				"Register page: Register.aspx, Register.aspx.cs, Register.aspx.designer.cs = New",
				"Master page: Site.Master, Site.Master.cs = Changed",
				"Header, part of a page: Header.ascx = Changed",
				"Global.asax: Global.asax.cs = Changed",
				"Database.cs: Database.cs = Changed",
				"Styles: Site.css, print.css = Changed",
				"Scripts: check.js = New",
				"Pictures: hall.JPG = New",
				"Project file: CampusEvents.csproj = Changed",
				"Settings: Web.config, Web.Release.config = Changed",
			}},
		{"MVC", changed("M Views/Home/Index.cshtml", "M Views/Student/Index.cshtml", "M Views/Shared/_Layout.cshtml", "? Views/Shared/_StudentRow.cshtml", "M Controllers/HomeController.cs", "D Models/Old.cs", "M packages.config"),
			[]string{
				"Index page in Home: Index.cshtml = Changed",
				"Index page in Student: Index.cshtml = Changed",
				"Layout of all pages: _Layout.cshtml = Changed",
				"StudentRow, part of a page: _StudentRow.cshtml = New",
				"HomeController.cs: HomeController.cs = Changed",
				"Old.cs: Old.cs = Deleted",
				"Project file: packages.config = Changed",
			}},
		{"Razor Pages", changed("M Pages/Index.cshtml", "M Pages/Index.cshtml.cs", "M Pages/Index.cshtml.css", "M appsettings.Development.json", "R Pages/Event.cshtml>Pages/Events.cshtml", "R a/x.txt>b/x.txt"),
			[]string{
				"Index page: Index.cshtml, Index.cshtml.cs, Index.cshtml.css = Changed",
				"Events page: Events.cshtml = Renamed from Event.cshtml",
				"x.txt: x.txt = Moved",
				"Settings: appsettings.Development.json = Changed",
			}},
		{"names", changed("? पंजीकरण.aspx", "? صفحہ اول.aspx", "? my page.aspx", "? .gitattributes", "? .aspx", "U Site.css", "? a/Default.aspx", "? x/b/Default.aspx", "? y/b/Default.aspx", "? Default.aspx"),
			[]string{
				"पंजीकरण page: पंजीकरण.aspx = New",
				"صفحہ اول page: صفحہ اول.aspx = New",
				"My page: my page.aspx = New",
				"Default page in a: Default.aspx = New",
				"Default page in x/b: Default.aspx = New",
				"Default page in y/b: Default.aspx = New",
				"Default page: Default.aspx = New",
				".gitattributes: .gitattributes = New",
				".aspx: .aspx = New",
				"Styles: Site.css = Two versions",
			}},
	} {
		var got []string
		n := 0
		for _, p := range Pages(c.files) {
			var names []string
			for _, f := range p.Files {
				names = append(names, f.Path[strings.LastIndexByte(f.Path, '/')+1:])
				n++
			}
			got = append(got, fmt.Sprintf("%s: %s = %s", p.Name, strings.Join(names, ", "), p.Happened(nil)))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s:\n%s\nwant\n%s", c.name, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
		}
		if n != len(c.files) {
			t.Errorf("%s: %d of %d files are in a row", c.name, n, len(c.files))
		}
	}
}

func TestPageHappened(t *testing.T) {
	places := map[string]int{"Events.aspx": 1, "Events.aspx.cs": 1, "Events.aspx.designer.cs": 5}
	for _, c := range []struct {
		files []gitop.File
		want  string
	}{
		{changed("M Events.aspx", "M Events.aspx.cs", "M Events.aspx.designer.cs"), "2 places"},
		{changed("M Events.aspx.designer.cs"), "5 places"},
		{changed("M Events.aspx"), "1 place"},
		{changed("M logo.png"), "Changed"},
		{changed("? a.png", "? b.png"), "2 new files"},
		{changed("D a.js", "D b.js", "D c.js"), "3 files deleted"},
		{changed("M Events.aspx", "? Events.aspx.cs"), "2 places"},
	} {
		if got := Pages(c.files)[0].Happened(places); got != c.want {
			t.Errorf("%v: %q, not %q", c.files, got, c.want)
		}
	}
}

func TestSuggestPages(t *testing.T) {
	for _, c := range []struct {
		files []gitop.File
		want  string
	}{
		{changed("? Register.aspx", "? Register.aspx.cs"), "Add Register page"},
		{changed("D Old.aspx"), "Delete Old page"},
		{changed("M Site.css"), "Styles"},
		{changed("M Site.css", "? Register.aspx", "M Events.aspx"), "Register page, Events page, Styles"},
		{changed("M Site.css", "? Register.aspx", "M Events.aspx", "M a.cs", "M b.cs"), "Register page, Events page, a.cs and 2 more"},
	} {
		if got := (&App{Managed: true}).suggest(c.files); got != c.want {
			t.Errorf("%q, not %q", got, c.want)
		}
	}
	if got := (&App{}).suggest(changed("M Site.css")); got != "Update Site.css" {
		t.Errorf("outside Managed Mode: %q", got)
	}
}

// Half a page may not run; styles without a script are no half.
func TestLeftOut(t *testing.T) {
	all := changed("? Register.aspx", "? Register.aspx.cs", "? Register.aspx.designer.cs", "M Site.css", "M print.css")
	if got := LeftOut(all, all[:2]); !slices.Equal(got, []string{"Register.aspx.designer.cs"}) {
		t.Errorf("%q", got)
	}
	for _, chosen := range [][]gitop.File{all, all[:3], all[3:4], all[3:]} {
		if got := LeftOut(all, chosen); got != nil {
			t.Errorf("%v: %q", chosen, got)
		}
	}
}

func TestPagesQuick(t *testing.T) {
	var many []string
	for i := range 5000 {
		many = append(many, fmt.Sprintf("? Folder%d/Default.aspx", i%700), fmt.Sprintf("? Folder%d/Default.aspx.cs", i%700))
	}
	if n := len(Pages(changed(many...))); n != 700 {
		t.Errorf("%d rows", n)
	}
}
