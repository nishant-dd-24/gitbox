package app

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// A page of a web project is several files, and Visual Studio shows them as
// one. So does Gitbox: what changed is told by page, not by file
// (docs/product-ux/DESIGN_SYSTEM.md, section 6.5).

// Page is a row of what changed: files that belong together.
type Page struct {
	Name  string // "Register page", or a file's own name
	Files []gitop.File
	rank  int
}

const (
	rankPage = iota
	rankShared
	rankOther
	rankLook
	rankProject
)

var pageKinds = map[string]struct {
	name string
	rank int
}{
	".aspx":   {"%s page", rankPage},
	".cshtml": {"%s page", rankPage},
	".vbhtml": {"%s page", rankPage},
	".html":   {"%s page", rankPage},
	".htm":    {"%s page", rankPage},
	".razor":  {"%s page", rankPage},
	".master": {"Master page", rankShared},
	".ascx":   {"%s, part of a page", rankShared},
}

// collected are files of which one more or less makes no difference: a row
// has all of a kind.
func collected(base string) (name string, rank int) {
	ext := path.Ext(base)
	switch {
	case slices.Contains([]string{".csproj", ".vbproj", ".sln", ".slnx"}, ext), base == "packages.config":
		return "Project file", rankProject
	case strings.HasPrefix(base, "web.") && ext == ".config", strings.HasPrefix(base, "appsettings") && ext == ".json", base == "launchsettings.json":
		return "Settings", rankProject
	}
	switch ext {
	case ".css", ".scss", ".less":
		return "Styles", rankLook
	case ".js", ".ts", ".mjs":
		return "Scripts", rankLook
	case ".png", ".jpg", ".jpeg", ".gif", ".svg", ".ico", ".webp", ".bmp":
		return "Pictures", rankLook
	case ".mdf", ".ldf":
		return "Database", rankLook
	}
	return "", 0
}

// Generated is whether Visual Studio writes the file itself.
func Generated(file string) bool {
	f := strings.ToLower(file)
	return strings.HasSuffix(f, ".designer.cs") || strings.HasSuffix(f, ".designer.vb")
}

// owner is the file that p belongs to: Register.aspx for
// Register.aspx.designer.cs. A file that belongs to none is its own.
func owner(p string) string {
	low := strings.ToLower(p)
	for _, code := range []string{".designer.cs", ".designer.vb", ".cs", ".vb", ".css", ".js"} {
		if o, ok := strings.CutSuffix(low, code); ok {
			e := path.Ext(o)
			if _, page := pageKinds[e]; page && e != ".html" && e != ".htm" || e == ".ashx" || e == ".asmx" || e == ".asax" {
				return p[:len(o)]
			}
		}
	}
	return p
}

// Pages groups files as Visual Studio shows them. Every file is in exactly
// one row; one that nothing is known of has a row of its own name.
func Pages(files []gitop.File) []Page {
	var out []Page
	at := map[string]int{}
	dir := map[string][]int{} // rows by name, to tell two "Default page" apart
	for _, f := range files {
		own := owner(f.Path)
		base := strings.ToLower(path.Base(own))
		name, rank := collected(base)
		key := name
		if name == "" {
			key = "/" + strings.ToLower(own)
			name, rank = pageName(own)
		}
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, Page{Name: name, rank: rank})
			if key[0] == '/' {
				dir[strings.ToLower(name)] = append(dir[strings.ToLower(name)], i)
			}
		}
		out[i].Files = append(out[i].Files, f)
	}
	for _, rows := range dir {
		if len(rows) < 2 {
			continue
		}
		last := map[string]int{}
		for _, i := range rows {
			last[path.Base(path.Dir(out[i].Files[0].Path))]++
		}
		for _, i := range rows {
			d := path.Dir(out[i].Files[0].Path)
			switch short := path.Base(d); {
			case d == ".":
			case last[short] == 1:
				out[i].Name += " in " + short
			default:
				out[i].Name += " in " + d
			}
		}
	}
	for _, p := range out { // the page, then its code, then what is generated
		slices.SortStableFunc(p.Files, func(a, b gitop.File) int { return part(a.Path) - part(b.Path) })
	}
	slices.SortStableFunc(out, func(a, b Page) int { return a.rank - b.rank })
	return out
}

func part(file string) int {
	switch {
	case Generated(file):
		return 2
	case owner(file) != file:
		return 1
	}
	return 0
}

func pageName(own string) (string, int) {
	base := path.Base(own)
	ext := path.Ext(base)
	k, ok := pageKinds[strings.ToLower(ext)]
	stem := strings.TrimSuffix(base, ext)
	if !ok || stem == "" {
		return base, rankOther
	}
	if strings.EqualFold(stem, "_layout") {
		return "Layout of all pages", rankShared
	}
	if s := strings.TrimLeft(stem, "_"); s != stem && s != "" { // Razor's sign for a part
		return upperFirst(s) + ", part of a page", rankShared
	}
	if !strings.Contains(k.name, "%s") {
		return k.name, k.rank
	}
	if k.rank == rankPage && strings.HasSuffix(strings.ToLower(stem), "page") {
		return upperFirst(stem), k.rank
	}
	return fmt.Sprintf(k.name, upperFirst(stem)), k.rank
}

func upperFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

func isNew(f gitop.File) bool { return f.Kind == gitop.KindUntracked || f.Index == "A" }

func isGone(f gitop.File) bool { return f.Worktree == "D" || f.Worktree == "." && f.Index == "D" }

// Happened says what happened to the page. places has how many places of
// each file changed, by its path; nil when that is not known yet.
func (p Page) Happened(places map[string]int) string {
	fresh, gone, n, wrote := 0, 0, 0, 0
	for _, f := range p.Files {
		switch {
		case f.Kind == gitop.KindConflict:
			return "Two versions"
		case isNew(f):
			fresh++
		case isGone(f):
			gone++
		}
		if Generated(f.Path) {
			wrote += places[f.Path]
		} else {
			n += places[f.Path]
		}
	}
	first := p.Files[0]
	switch {
	case fresh == len(p.Files):
		if len(p.Files) > 1 && p.many() {
			return plural(fresh, "new file")
		}
		return "New"
	case gone == len(p.Files):
		if len(p.Files) > 1 && p.many() {
			return plural(gone, "file") + " deleted"
		}
		return "Deleted"
	case first.Orig != "" && path.Base(first.Orig) != path.Base(first.Path):
		return "Renamed from " + path.Base(first.Orig)
	case first.Orig != "":
		return "Moved"
	case n > 0:
		return plural(n, "place")
	case wrote > 0:
		return plural(wrote, "place")
	}
	return "Changed"
}

// many is whether the row has files that are no parts of one page.
func (p Page) many() bool {
	for _, f := range p.Files {
		if owner(f.Path) != owner(p.Files[0].Path) {
			return true
		}
	}
	return false
}

// suggestPages proposes a message in the words of the rows.
func suggestPages(files []gitop.File) string {
	ps := Pages(files)
	const most = 3
	if len(ps) == 1 {
		switch p := ps[0]; p.Happened(nil) {
		case "New":
			return "Add " + p.Name
		case "Deleted":
			return "Delete " + p.Name
		}
	}
	names := make([]string, 0, most)
	for _, p := range ps[:min(len(ps), most)] {
		names = append(names, p.Name)
	}
	s := strings.Join(names, ", ")
	if n := len(ps) - most; n > 0 {
		s += fmt.Sprintf(" and %d more", n)
	}
	return s
}

// LeftOut lists files that belong to a page of which another file is among
// chosen, and that are not: half a page may not run.
func LeftOut(all, chosen []gitop.File) []string {
	in := map[string]bool{}
	for _, f := range chosen {
		in[f.Path] = true
	}
	var out []string
	for _, p := range Pages(all) {
		if p.many() {
			continue
		}
		var left []string
		for _, f := range p.Files {
			if !in[f.Path] {
				left = append(left, f.Path)
			}
		}
		if len(left) < len(p.Files) {
			out = append(out, left...)
		}
	}
	return out
}
