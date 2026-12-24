package config

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The experience level and the other ui settings decide what Gitbox shows
// and explains, never what it enforces (D-024, PLAN 14.5). These tests
// hold the code to that.

// uiReaders are the only files outside this package that may read the ui
// settings. A new one is a decision: add it here only if it presents,
// and never in a package that builds or checks a sandbox.
var uiReaders = map[string]bool{
	"internal/cli/args.go":              true, // parses `gitbox level`
	"internal/cli/level.go":             true, // shows and saves the level
	"internal/cli/gitsession.go":        true, // ui.explanations: which explanations to print
	"internal/cli/ui.go":                true, // ui.interface
	"internal/cli/uisettings.go":        true, // the level and explanations the interfaces show
	"internal/cli/uimanaged_windows.go": true, // ui.interface and ui.explanations, on Windows
}

// presentation are the packages that may use the level-aware catalogue
// and the remembered screen state.
var presentation = map[string]bool{
	"internal/app": true, "internal/uistate": true, "internal/cli": true,
	"internal/tui": true, "internal/web": true,
	"internal/uiview": true, // the words of a state and its next step, for all interfaces (W-02)
}

var uiNames = map[string]bool{"UI": true, "Experience": true, "Explanations": true}
var levelNames = map[string]bool{
	"ValidLevel": true, "SetExperience": true, "Levels": true,
	"Beginner": true, "Advanced": true, "Expert": true,
}

func TestLevelOnlyPresents(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	files := 0
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || d.Name() == "bin") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") || strings.HasPrefix(rel, "internal/config/") {
			return nil
		}
		files++
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, p := range levelProblems(rel, src) {
			t.Error(p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 50 {
		t.Fatalf("only %d files checked; is the walk rooted right?", files)
	}
}

// The guard itself catches what it is for.
func TestLevelGuardCatches(t *testing.T) {
	for _, c := range []struct{ file, src string }{
		{"internal/session/x.go", "package session\nfunc f(p Params) bool { return p.Config.UI.Experience == \"expert\" }"},
		{"internal/cli/session.go", "package cli\nfunc f(c *config.Config) bool { return c.UI.Level() == config.Expert }"},
		{"internal/profile/x.go", "package profile\nimport \"x/internal/config\"\nvar l = config.Expert"},
		{"internal/backend/x.go", "package backend\nimport \"github.com/nishant-dd-24/gitbox/internal/app\""},
		{"internal/verify/x.go", "package verify\nimport \"github.com/nishant-dd-24/gitbox/internal/uistate\""},
	} {
		if len(levelProblems(c.file, []byte(c.src))) == 0 {
			t.Errorf("%s not caught", c.file)
		}
	}
	if p := levelProblems("internal/app/x.go", []byte("package app\nvar l = config.Expert")); len(p) != 0 {
		t.Errorf("the catalogue's own use refused: %v", p)
	}
}

func levelProblems(rel string, src []byte) []string {
	f, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
	if err != nil {
		return []string{err.Error()}
	}
	var out []string
	pkg := filepath.ToSlash(filepath.Dir(rel))
	for _, im := range f.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		for _, ui := range []string{"/internal/app", "/internal/uistate"} {
			if strings.HasSuffix(p, ui) && !presentation[pkg] {
				out = append(out, rel+" imports "+p+": the level-aware catalogue is for interfaces only")
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		x, _ := sel.X.(*ast.Ident)
		name := sel.Sel.Name
		switch {
		case uiNames[name] && !uiReaders[rel]:
			out = append(out, rel+" reads "+name+": only "+strings.Join(keys(uiReaders), ", ")+" may read the ui settings")
		case levelNames[name] && x != nil && x.Name == "config" && !presentation[pkg]:
			out = append(out, rel+" uses config."+name+": the level belongs to the interfaces")
		}
		return true
	})
	return out
}

func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Whatever the level and the explanations setting, the same file gives
// the same configuration in every other respect.
func TestLevelChangesNoOtherSetting(t *testing.T) {
	dir := t.TempDir()
	load := func(ui string) *Config {
		t.Helper()
		p := filepath.Join(dir, "c.json")
		body := `{"profile":"standard","backend":"bwrap","network":{"allow":["example.com"]},` +
			`"limits":{"memory_mib":2048},"recovery":{"snapshot_interval":"10m"}` + ui + `}`
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(p, true)
		if err != nil {
			t.Fatalf("%s: %v", ui, err)
		}
		return c
	}
	base := load("")
	base.UI = UI{}
	for _, level := range append([]string{""}, Levels...) {
		for _, expl := range []bool{true, false} {
			ui := `,"ui":{"experience":"` + level + `","explanations":` + strconv.FormatBool(expl) + `,"interface":"cli"}`
			if level == "" {
				ui = `,"ui":{"explanations":` + strconv.FormatBool(expl) + `}`
			}
			c := load(ui)
			if c.UI.Level() == "" {
				t.Errorf("%s: no level in force", ui)
			}
			c.UI = UI{}
			if !reflect.DeepEqual(c, base) {
				t.Errorf("%s changed another setting:\n%+v\n%+v", ui, c, base)
			}
		}
	}
}
