//go:build !windows

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/config"
)

func TestEditPath(t *testing.T) {
	for in, want := range map[string]string{
		"":             ".",
		"a.go":         "a.go",
		"src/../b.go":  "b.go",
		"./x/y.md":     "x/y.md",
		"-rf":          "./-rf",
		"dir/-x":       "dir/-x",
		"Ünïcode.txt":  "Ünïcode.txt",
		"with space.c": "with space.c",
	} {
		if got, err := editPath(in); err != nil || got != want {
			t.Errorf("editPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"..", "../x", "a/../../x", "/etc/passwd", "a\x1b[2J", "a\nb", "a\u0085b", "\xff"} {
		if got, err := editPath(bad); err == nil {
			t.Errorf("editPath(%q) = %q, want an error", bad, got)
		}
	}
}

func TestEditorArgs(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	cfg := config.Default()
	cfg.Editor = []string{"nvim", "-p"}
	got, _ := editorArgs(cfg, "-x.go", env(map[string]string{"EDITOR": "vim"}))
	if want := []string{"nvim", "-p", "./-x.go"}; !reflect.DeepEqual(got, want) {
		t.Errorf("configured: %q, want %q", got, want)
	}
	cfg.Editor = nil
	got, _ = editorArgs(cfg, "a.go", env(map[string]string{"VISUAL": "hx", "EDITOR": "code --wait"}))
	if want := []string{"sh", "-c", findEditor, "gitbox-edit", "a.go", "hx", "nvim", "vim", "vi", "nano"}; !reflect.DeepEqual(got, want) {
		t.Errorf("searched: %q, want %q", got, want)
	}
	got, _ = editorArgs(cfg, "", env(map[string]string{"EDITOR": "-c"}))
	if got[4] != "." || got[5] != "nvim" {
		t.Errorf("an option as EDITOR, or no path: %q", got)
	}
	if _, err := editorArgs(cfg, "../x", env(nil)); err == nil {
		t.Error("a path outside the workspace was accepted")
	}
}

// The search runs the first editor found, with the path as one word,
// and says what to set when there is none.
func TestFindEditorScript(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	bin := t.TempDir()
	out := filepath.Join(t.TempDir(), "out")
	fake := "#!" + sh + "\nprintf '%s|' \"$0\" \"$@\" > " + out + "\n"
	if err := os.WriteFile(filepath.Join(bin, "vim"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	args, _ := editorArgs(cfg, "my file;$(x).go", func(string) string { return "" })
	cmd := exec.Command(sh, args[1:]...)
	cmd.Env = []string{"PATH=" + bin}
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	b, _ := os.ReadFile(out)
	if got := string(b); got != filepath.Join(bin, "vim")+"|my file;$(x).go|" && got != "vim|my file;$(x).go|" {
		t.Errorf("the editor got %q", got)
	}
	cmd = exec.Command(sh, args[1:]...)
	cmd.Env = []string{"PATH=" + t.TempDir()}
	b, err = cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 127 || !strings.Contains(string(b), "no terminal editor in the sandbox (looked for: nvim vim vi nano)") || !strings.Contains(string(b), `"editor": ["nvim"]`) {
		t.Errorf("no editor: %v %q", err, b)
	}
}

// TestEditCommand: the TUI's editor session gets the TUI's own
// configuration, backend, profile and repository, and parses back to
// the same edit.
func TestEditCommand(t *testing.T) {
	tui := &Options{ConfigPath: "/c/g.json", Backend: "podman", Profile: "strict"}
	for _, c := range []struct{ repo, path string }{
		{"octo/hello", "README.md"},
		{"default", ""},
		{"octo/hello", "-dash.txt"},
		{"octo/hello", "dir/with space.go"},
	} {
		args := editCommand(tui, c.repo, c.path)
		o, err := Parse(args)
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		repo := c.repo
		if repo == "default" {
			repo = ""
		}
		if !o.Edit || o.Command != CmdRun || o.Repo != repo || o.EditPath != c.path ||
			o.ConfigPath != tui.ConfigPath || o.Backend != tui.Backend || o.Profile != tui.Profile {
			t.Errorf("%q parsed to %+v", args, o)
		}
	}
	if got := strings.Join(editCommand(&Options{}, "octo/hello", ""), " "); got != "edit octo/hello" {
		t.Errorf("no flags: %q", got)
	}
}
