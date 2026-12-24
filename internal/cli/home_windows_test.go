package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

func TestRepoIn(t *testing.T) {
	for in, want := range map[string]string{
		"octo/StudentWeb": "octo/StudentWeb", "https://github.com/octo/StudentWeb": "octo/StudentWeb", "https://github.com/octo/StudentWeb.git": "octo/StudentWeb",
		"HTTPS://GitHub.com/octo/StudentWeb/tree/main/App_Data": "octo/StudentWeb", "git@github.com:octo/StudentWeb.git": "octo/StudentWeb", "github.com/octo/StudentWeb/": "octo/StudentWeb",
		"https://github.com/octo": "", "https://example.com/octo/StudentWeb": "", `C:\repos\StudentWeb`: "", "StudentWeb": "", "octo/a b": "", "": "",
	} {
		if got := repoIn(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Gitbox from the Start menu: it asks, and opens nothing by itself.
func TestManagedHome(t *testing.T) {
	p := newPC(t)
	_, e := p.run(false, "")
	p.has("no terminal", e, "name a project")
	askAnyway, ownWindow = true, func() bool { return true }
	defer func() { askAnyway, ownWindow = false, winsys.OwnConsole }()
	out, _ := p.run(true, "\n\n")
	p.has("no projects", out, "No projects on this PC yet.", "Nothing was opened.", "Press Enter to close this window.")
	pr := p.project("octo/WebShop", "WebShop")
	write(t, filepath.Join(pr.Folder, "a.txt"), "x")
	out, _ = p.run(true, "7\nWebShop\n\n\n")
	p.has("the list", out, "1. octo/WebShop  "+pr.Folder, "Only on this PC: 1 file with changes in no checkpoint. There is no backup on GitHub.", "Type the number of yours.", "neither a number from the list", "Nothing was opened.")
	if _, e := p.run(false, "\n", "--nonsense"); !strings.Contains(e, "nonsense") {
		t.Errorf("%q", e)
	}
	if _, err := Parse([]string{"--list", "--no-open"}); err == nil {
		t.Error("--no-open with nothing to open")
	}
	if strings.Count(out, "neither a number") != 2 {
		t.Errorf("%q", out)
	}
}
