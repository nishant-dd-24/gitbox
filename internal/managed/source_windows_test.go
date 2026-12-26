package managed

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
	"github.com/nishant-dd-24/gitbox/internal/vstudio"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// folderState is what was in a folder: each name with its times and its
// contents.
type folderState struct {
	dir   string
	names map[string]string
}

func stateOf(t *testing.T, dir string) folderState {
	t.Helper()
	s := folderState{dir, map[string]string{}}
	top := `\\?\` + dir // names that Windows would read as others too
	err := filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(path)
		if err != nil {
			return err
		}
		a := fi.Sys().(*syscall.Win32FileAttributeData)
		is := fmt.Sprint(fi.Mode(), a.FileAttributes, a.CreationTime.Nanoseconds(), a.LastWriteTime.Nanoseconds())
		switch {
		case d.Type().IsRegular():
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			h := sha256.New()
			if _, err := io.Copy(h, f); err != nil {
				return err
			}
			is += fmt.Sprintf(" %x", h.Sum(nil))
		case !d.IsDir():
			to, _ := os.Readlink(path)
			is += " to " + to
		}
		s.names[strings.TrimPrefix(path, top)] = is
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// sameFolder is the promise to a student: nothing that Gitbox did changed
// anything in the folder.
func sameFolder(t *testing.T, before folderState) {
	t.Helper()
	after := stateOf(t, before.dir)
	for name, was := range before.names {
		if is, ok := after.names[name]; !ok {
			t.Errorf("%s is gone", name)
		} else if is != was {
			t.Errorf("%s changed:\n%s\n%s", name, was, is)
		}
	}
	for name := range after.names {
		if _, ok := before.names[name]; !ok {
			t.Errorf("%s is new", name)
		}
	}
}

// fill writes files into dir, by their paths with forward slashes.
func fill(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// large makes a file of that size without writing it.
func large(t *testing.T, path string, size int64) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
}

// ownFolder is the root of a Gitbox that has no project yet.
func ownFolder(t *testing.T) string { return filepath.Join(t.TempDir(), "state", "managed") }

func lookIn(t *testing.T, root, folder string) (*Source, error) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return LookIn(context.Background(), root, self, folder)
}

// studentWeb is a Web Forms project as Visual Studio leaves it, with a bit
// of everything that does not go to GitHub.
func studentWeb(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Student Web")
	fill(t, dir, map[string]string{
		"StudentWeb.sln":                    "solution",
		"StudentWeb/StudentWeb.csproj":      "<Project />",
		"StudentWeb/StudentWeb.csproj.user": "mine",
		"StudentWeb/Web.config":             "<configuration />",
		"StudentWeb/Default.aspx":           "<%@ Page %>",
		"StudentWeb/विद्यार्थी.aspx.cs":     "class C { }",
		"StudentWeb/App_Data/Shop.mdf":      "database",
		"StudentWeb/App_Data/Shop_log.ldf":  "log",
		"StudentWeb/bin/StudentWeb.dll":     "MZ",
		"StudentWeb/bin/roslyn/key.pem":     "of a program",
		"StudentWeb/Admin/Bin/Admin.dll":    "MZ",
		"StudentWeb/signing.pfx":            "a key",
		"packages/Some.1.0/lib/Some.dll":    "MZ",
		"packages/Some.1.0/tools/Some.sln":  "not theirs",
		"packages/Some.1.0/.gitattributes":  "* filter=lfs",
		".vs/StudentWeb/v17/.suo":           "state",
		".git/config":                       "[core]",
		".git/HEAD":                         "ref: refs/heads/main",
		".gitignore":                        "*.log",
		".gitattributes":                    "# x filter=lfs\n*.cs text\n",
	})
	large(t, filepath.Join(dir, "demo.mp4"), 101<<20)
	fsafetest.FolderLinks["junction"](t, t.TempDir(), filepath.Join(dir, "elsewhere"))
	return dir
}

func TestLookIn(t *testing.T) {
	dir := studentWeb(t)
	before := stateOf(t, dir)
	s, err := lookIn(t, ownFolder(t), dir)
	if err != nil {
		t.Fatal(err)
	}
	sameFolder(t, before)

	if s.Folder != dir || s.Name != "Student-Web" || !s.Project || !s.History || !s.Ignores || s.Above != "" {
		t.Errorf("%+v", s)
	}
	// StudentWeb.sln, .csproj, Web.config, Default.aspx, the page's code,
	// .gitignore and .gitattributes.
	if s.Files != 7 {
		t.Errorf("%d files", s.Files)
	}
	var bytes int64
	for name := range before.names {
		p := strings.TrimPrefix(filepath.ToSlash(name), "/")
		if strings.HasPrefix(p, ".vs/") || strings.HasPrefix(p, ".git/") {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		} else if fi.Mode().IsRegular() {
			bytes += fi.Size()
		}
	}
	if s.Bytes != bytes {
		t.Errorf("%d bytes, not %d", s.Bytes, bytes)
	}
	for what, l := range map[string][2][]string{
		"solutions": {s.Solutions, {"StudentWeb.sln"}},
		"secrets":   {s.Secrets, {"StudentWeb/signing.pfx"}},
		"large":     {s.Large, {"demo.mp4"}},
		"links":     {s.Links, {"elsewhere"}},
		"databases": {s.Databases, {"StudentWeb/App_Data/Shop.mdf"}},
		"machine":   {s.Machine, {".vs", "bin", "packages"}},
		"unsaved":   {s.Unsaved, nil},
		"held":      {s.Held, nil},
	} {
		if !slices.Equal(l[0], l[1]) {
			t.Errorf("%s: %q, not %q", what, l[0], l[1])
		}
	}
}

// What the look says is what the opened project will offer.
func TestLookInSolutions(t *testing.T) {
	for _, files := range []map[string]string{
		{"notes.txt": "x"},
		{"b/B.slnx": "x", "a/A.sln": "x", "Z.sln": "x", "Backup/Old.sln": "x", ".config/No.sln": "x"},
	} {
		dir := t.TempDir()
		fill(t, dir, files)
		before := stateOf(t, dir)
		s, err := lookIn(t, ownFolder(t), dir)
		if err != nil {
			t.Fatal(err)
		}
		sameFolder(t, before)
		if want := vstudio.Solutions(dir); !slices.Equal(s.Solutions, want) {
			t.Errorf("%q, not %q", s.Solutions, want)
		}
		if n := len(files); n == 1 && (len(s.Solutions) != 0 || s.Project) || n > 1 && (len(s.Solutions) != 3 || !s.Project) {
			t.Errorf("%+v", s)
		}
	}
}

func TestLookInAbove(t *testing.T) {
	shop := filepath.Join(t.TempDir(), "Shop")
	fill(t, shop, map[string]string{"Shop.sln": "x", "Shop/Shop.csproj": "<Project />"})
	before := stateOf(t, shop)
	s, err := lookIn(t, ownFolder(t), filepath.Join(shop, "Shop"))
	if err != nil {
		t.Fatal(err)
	}
	if s.Above != shop || !s.Project || len(s.Solutions) != 0 {
		t.Errorf("%+v", s)
	}
	if s, err = lookIn(t, ownFolder(t), shop); err != nil || s.Above != "" {
		t.Errorf("%+v %v", s, err)
	}
	sameFolder(t, before)
}

func TestLookInHeld(t *testing.T) {
	dir := t.TempDir()
	fill(t, dir, map[string]string{"Shop.sln": "x", "App_Data/Shop.mdf": "x", "Notes.docx": "x"})
	before := stateOf(t, dir)
	t.Run("open", func(t *testing.T) {
		openAlone(t, filepath.Join(dir, "App_Data", "Shop.mdf"))
		s, err := lookIn(t, ownFolder(t), dir)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(s.Held, []string{"App_Data/Shop.mdf"}) {
			t.Errorf("%q", s.Held)
		}
	})
	s, err := lookIn(t, ownFolder(t), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Held) != 0 {
		t.Errorf("%q", s.Held)
	}
	sameFolder(t, before)
}

func TestLookInUnsaved(t *testing.T) {
	text := "typed"
	e := &Editors{
		Unsaved: []Unsaved{{Path: "b.cs", Text: &text}, {Path: "a.sln", Kind: "solution"}, {Path: "b.cs", Kind: "project"}},
	}
	if got := e.names(); !slices.Equal(got, []string{"a.sln", "b.cs"}) {
		t.Errorf("%q", got)
	}
	e = &Editors{Silent: []string{"it did not answer in time"}}
	if got := e.names(); len(got) != 1 || !strings.Contains(got[0], "Visual Studio") {
		t.Errorf("a window that does not answer counts as unsaved: %q", got)
	}
}

func TestLookInRefuses(t *testing.T) {
	home := t.TempDir()
	fill(t, home, map[string]string{"source/repos/Old/Old.sln": "x"})
	t.Setenv("USERPROFILE", home)
	r := newRig(t)
	r.write("WebShop/Default.aspx", "x")
	plain := func(t *testing.T) string {
		dir := filepath.Join(t.TempDir(), "Shop")
		fill(t, dir, map[string]string{"Shop.sln": "x", "a.cs": "xxxx", "bin/a.dll": "xxxx"})
		return dir
	}
	known := func(id syscall.GUID) func(*testing.T) string {
		return func(t *testing.T) string {
			d, err := winsys.KnownFolder(id)
			if err != nil {
				t.Fatal(err)
			}
			return d
		}
	}
	at := func(dir string) func(*testing.T) string { return func(*testing.T) string { return dir } }
	for _, c := range []struct {
		name   string
		folder func(t *testing.T) string
		what   string // in the first sentence
	}{
		{"a drive", at(`C:\`), `C:\ is a whole drive`},
		{"the profile", at(home), "holds more than one project"},
		{"Desktop", known(winsys.FolderDesktop), "holds more than one project"},
		{"Documents", known(winsys.FolderDocuments), "holds more than one project"},
		{"Downloads", known(winsys.FolderDownloads), "holds more than one project"},
		{"above source\\repos", at(filepath.Join(home, "source")), "holds more than one project"},
		{"source\\repos", at(filepath.Join(home, "source", "repos")), "holds more than one project"},
		{"a link to source\\repos", func(t *testing.T) string {
			link := filepath.Join(t.TempDir(), "Shop")
			fsafetest.FolderLinks["junction"](t, filepath.Join(home, "source", "repos"), link)
			return link
		}, "holds more than one project"},
		{"above Gitbox's own", at(filepath.Dir(filepath.Dir(r.root))), "holds more than one project"},
		{"Gitbox's own", at(filepath.Dir(r.root)), "Gitbox's own"},
		{"inside Gitbox's own", at(r.root), "Gitbox's own"},
		{"a project's folder", at(r.p.Folder), "octo/WebShop is in this folder already"},
		{"inside a project", at(filepath.Join(r.p.Folder, "WebShop")), "octo/WebShop is in this folder already"},
		{"above a project", at(filepath.Dir(r.p.Folder)), "octo/WebShop is in this folder already"},
		{"no such drive", at(`Q:\Shop`), "cannot read"},
		{"no such share", at(`\\127.0.0.1\gitbox-none\Shop`), "cannot read"},
		{"not a folder", at(filepath.Join(home, "source", "repos", "Old", "Old.sln")), "cannot read"},
		{"Git LFS", func(t *testing.T) string {
			dir := plain(t)
			fill(t, dir, map[string]string{"art/.gitattributes": "*.psd filter=lfs diff=lfs\n"})
			return dir
		}, "lfs"},
		{"too many files", func(t *testing.T) string {
			replaced(t, &mostFiles, 2)
			return plain(t)
		}, "more than 2 files"},
		{"too much for GitHub", func(t *testing.T) string {
			replaced(t, &mostUpload, 4)
			return plain(t)
		}, "would go to GitHub"},
		{"a full disk", func(t *testing.T) string {
			replaced(t, &freeSpace, func(string) (int64, error) { return 100<<20 + 17, nil })
			return plain(t)
		}, "not enough space"},
		{"a name of a device", func(t *testing.T) string {
			dir := plain(t)
			if err := os.WriteFile(`\\?\`+filepath.Join(dir, "aux.cs"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			return dir
		}, "aux.cs"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := c.folder(t)
			// Of the others there is too much, or nothing.
			var before *folderState
			if fi, err := os.Lstat(dir); err == nil && fi.IsDir() && isUnder(dir, os.TempDir()) {
				b := stateOf(t, dir)
				before = &b
			}
			s, err := lookIn(t, r.root, dir)
			var no *GiveUp
			if !errors.As(err, &no) {
				t.Fatalf("%+v %v", s, err)
			}
			if !strings.Contains(no.What, c.what) || no.Safe == "" || no.Next == "" {
				t.Errorf("%q", *no)
			}
			for _, words := range []string{no.What, no.Safe, no.Next} {
				if strings.ContainsAny(words, "!") || strings.Contains(strings.ToLower(words), "please") || strings.Contains(words, "repository") {
					t.Errorf("%q", words)
				}
				for _, sentence := range strings.SplitAfter(words, ". ") {
					if n := len(strings.Fields(sentence)); n > 20 {
						t.Errorf("%d words: %q", n, sentence)
					}
				}
			}
			if before != nil {
				sameFolder(t, *before)
			}
		})
	}
}

// replaced puts another value into one of the package's variables until the
// test ends.
func replaced[T any](t *testing.T, v *T, to T) {
	was := *v
	*v = to
	t.Cleanup(func() { *v = was })
}

// The room for a copy is just enough: twice its size and 100 MB.
func TestLookInRoom(t *testing.T) {
	dir := t.TempDir()
	fill(t, dir, map[string]string{"a.cs": "xxxx", "bin/a.dll": "xxxx"})
	replaced(t, &freeSpace, func(string) (int64, error) { return 100<<20 + 16, nil })
	if _, err := lookIn(t, ownFolder(t), dir); err != nil {
		t.Error(err)
	}
}

// Windows marks a file that OneDrive keeps online as it marks a link, and
// winsys.IsLink tells them apart. Such a file or folder is an ordinary one.
func TestLookInCloud(t *testing.T) {
	online := t.TempDir()
	fill(t, online, map[string]string{"Shop.sln": "x", "a.cs": "class A { }"})
	dir := t.TempDir()
	fsafetest.FolderLinks["junction"](t, online, filepath.Join(dir, "Shop"))
	files := 2
	if os.Symlink(filepath.Join(online, "a.cs"), filepath.Join(dir, "b.cs")) == nil { // not every account can
		files = 3
	}
	before := stateOf(t, dir)
	asked := map[string]bool{}
	replaced(t, &isLink, func(path string) (bool, error) {
		asked[filepath.Base(path)] = true
		return false, nil
	})
	s, err := lookIn(t, ownFolder(t), dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Files != files || len(s.Links) != 0 || !slices.Equal(s.Solutions, []string{"Shop/Shop.sln"}) || s.Bytes < 12 {
		t.Errorf("%+v", s)
	}
	if !asked["Shop"] || asked["b.cs"] != (files == 3) {
		t.Errorf("asked about %v", asked)
	}
	sameFolder(t, before)
}

func TestLookInStops(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	stop()
	dir := t.TempDir()
	fill(t, dir, map[string]string{"a.cs": "x"})
	if s, err := LookIn(ctx, ownFolder(t), "", dir); !errors.Is(err, context.Canceled) {
		t.Errorf("%+v %v", s, err)
	}
}

func TestRepoName(t *testing.T) {
	long := strings.Repeat("a", 80)
	for _, c := range []struct {
		folder, solution, want string
	}{
		{"Student Web", "", "Student-Web"},
		{"छात्र वेब", "src/StudentWeb.sln", "StudentWeb"},
		{"छात्र वेब", "", "my-project"},
		{"छात्र वेब", "दुकान.sln", "my-project"},
		{"a.git", "", "a"},
		{"a.git.GIT", "", "a"},
		{".git", "Shop.slnx", "Shop"},
		{"--Shop (final) & v2..", "", "Shop-final-v2"},
		{"My_Shop.Web", "", "My_Shop.Web"},
		{long, "", long[:50]},
		{long[:49] + " b", "", long[:49]},
	} {
		var solutions []string
		if c.solution != "" {
			solutions = []string{c.solution}
		}
		if got := RepoName(filepath.Join(`C:\Users\asha`, c.folder), solutions); got != c.want {
			t.Errorf("%q with %q: %q, not %q", c.folder, c.solution, got, c.want)
		}
	}
}
