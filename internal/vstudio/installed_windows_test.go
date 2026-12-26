package vstudio

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSolutions(t *testing.T) {
	many := make([]string, MaxSolutions+5)
	for i := range many {
		many[i] = "s" + string(rune('a'+i)) + ".sln"
	}
	for _, c := range []struct {
		name        string
		files, want []string
	}{
		{"none", []string{"Default.aspx", "Web.config", "sln", "notes.sln.txt"}, nil},
		{"one", []string{"CampusEvents.sln", "CampusEvents/Default.aspx"}, []string{"CampusEvents.sln"}},
		{"the new kind", []string{"src/Library App.slnx"}, []string{"src/Library App.slnx"}},
		{"capitals", []string{"LIBRARY.SLN"}, []string{"LIBRARY.SLN"}},
		{"Hindi letters", []string{"पुस्तकालय/पुस्तकालय.sln"}, []string{"पुस्तकालय/पुस्तकालय.sln"}},
		{"those of others", []string{"App.sln", "packages/x/X.sln", "node_modules/y/Y.sln", "App/bin/Z.sln", "App/Obj/Q.sln", "Backup/App.sln", ".vs/App.sln", ".git/w.sln"}, []string{"App.sln"}},
		{"the nearest first", []string{"a/b/Deep.sln", "z/Middle.sln", "b.sln", "A.sln"}, []string{"A.sln", "b.sln", "z/Middle.sln", "a/b/Deep.sln"}},
		{"too deep", []string{"1/2/3/4/5/6/7/In.sln", "1/2/3/4/5/6/7/8/Out.sln"}, []string{"1/2/3/4/5/6/7/In.sln"}},
		{"too many", many, many[:MaxSolutions]},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range c.files {
				put(t, filepath.Join(dir, filepath.FromSlash(f)), "")
			}
			if got := Solutions(dir); !slices.Equal(got, c.want) {
				t.Errorf("found %q, want %q", got, c.want)
			}
			if got := SolutionsAmong(c.files); !slices.Equal(got, c.want) {
				t.Errorf("found %q among them, want %q", got, c.want)
			}
		})
	}
	t.Run("a folder with its name", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "Odd.sln"), 0o700); err != nil {
			t.Fatal(err)
		}
		if got := Solutions(dir); got != nil {
			t.Errorf("found %q", got)
		}
	})
	t.Run("a link leads nowhere", func(t *testing.T) {
		dir, other := t.TempDir(), t.TempDir()
		put(t, filepath.Join(other, "Theirs.sln"), "")
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(dir, "link"), other).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %v: %s", err, out)
		}
		if got := Solutions(dir); got != nil {
			t.Errorf("found %q", got)
		}
	})
	if got := Solutions(filepath.Join(t.TempDir(), "gone")); got != nil {
		t.Errorf("found %q in no folder", got)
	}
}

// record notes a Visual Studio as its installer does, and returns its program.
func record(t *testing.T, records, id, version string, program bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "VS "+id)
	b, _ := json.Marshal(map[string]any{"installationPath": path, "installationVersion": version, "product": map[string]string{"id": "x"}})
	put(t, filepath.Join(records, id, "state.json"), string(b))
	exe := filepath.Join(path, `Common7\IDE`, Program)
	if program {
		put(t, exe, "")
	}
	return exe
}

func TestInstalled(t *testing.T) {
	dir := t.TempDir()
	old := record(t, dir, "a", "17.14.38010.16", true)
	newest := record(t, dir, "b", "18.13.12514.329", true)
	older := record(t, dir, "c", "17.9.1.0", true)
	record(t, dir, "tools", "18.20.0.0", false) // the build tools alone
	record(t, dir, "nonsense", "later", true)
	put(t, filepath.Join(dir, "torn", "state.json"), `{"installationPath": "C:\\`)
	put(t, filepath.Join(dir, "near", "state.json"), `{"installationPath": "Common", "installationVersion": "18.0"}`)
	put(t, filepath.Join(dir, "far", "state.json"), `{"installationPath": "\\\\server\\share\\VS", "installationVersion": "18.0"}`)
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	// One that everybody on this PC may change, and a program like that.
	record(t, dir, "open", "19.0.0.0", true)
	loose := record(t, dir, "loose", "20.0.0.0", true)
	for _, p := range []string{filepath.Join(dir, "open", "state.json"), loose} {
		if out, err := exec.Command("icacls", p, "/grant", "*S-1-5-32-545:(M)").CombinedOutput(); err != nil {
			t.Fatalf("icacls: %v: %s", err, out)
		}
	}
	got := installed(dir)
	var programs []string
	for _, i := range got {
		programs = append(programs, i.Program)
	}
	if want := []string{newest, old, older}; !slices.Equal(programs, want) {
		t.Fatalf("found %q, want %q", programs, want)
	}
	if installed(filepath.Join(dir, "gone")) != nil {
		t.Error("found one where there are no records")
	}

	const head = "\ufeff\r\nMicrosoft Visual Studio Solution File, Format Version 12.00\r\n# Visual Studio Version 17\r\n"
	for text, want := range map[string]string{
		head + "VisualStudioVersion = 17.8.34330.188\r\nMinimumVisualStudioVersion = 10.0.40219.1\r\n": old,
		head + "VisualStudioVersion = 18.0.1.2\r\n":                                                    newest,
		head + "VisualStudioVersion = 16.0.1.2\r\n":                                                    newest, // that one is not here
		head + "MinimumVisualStudioVersion = 17.0\r\n":                                                 newest,
		"<Solution />\r\n": newest,
		"":                 newest,
	} {
		sln := filepath.Join(t.TempDir(), "x.sln")
		put(t, sln, text)
		if i, ok := For(sln, got); !ok || i.Program != want {
			t.Errorf("%q is opened by %q, want %q", text, i.Program, want)
		}
	}
	if _, ok := For("x.sln", nil); ok {
		t.Error("a Visual Studio out of nothing")
	}
}

// Where there is a Visual Studio, it is found.
func TestInstalledHere(t *testing.T) {
	const usual = `C:\Program Files\Microsoft Visual Studio`
	found, _ := filepath.Glob(filepath.Join(usual, "*", "*", "Common7", "IDE", Program))
	got := Installed()
	if len(found) != len(got) {
		t.Errorf("found %+v, and there are %q", got, found)
	}
	for _, i := range got {
		if !strings.HasPrefix(i.Program, usual) || i.Major < 17 {
			t.Errorf("found %+v", i)
		}
	}
}

func TestSame(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "Campus.sln"), "")
	if !Same(filepath.Join(dir, "Campus.sln"), filepath.Join(dir, "x", "..", "CAMPUS.SLN")) {
		t.Error("the same file by another name is another file")
	}
	if Same(filepath.Join(dir, "Campus.sln"), dir) || Same(filepath.Join(dir, "gone"), filepath.Join(dir, "Campus.sln")) {
		t.Error("two different files are the same")
	}
}
