package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/tui/theme"
)

func diffWorkspace() *fakeWorkspace {
	st := &gitop.Status{Branch: "main", Head: "abc", Files: []gitop.File{
		{Path: "README.md", Index: ".", Worktree: "M", Kind: gitop.KindChanged},
		{Path: "both.go", Index: "M", Worktree: "M", Kind: gitop.KindChanged},
		{Path: "new.txt", Kind: gitop.KindUntracked},
		{Path: "logo.png", Index: ".", Worktree: "M", Kind: gitop.KindChanged},
	}}
	return &fakeWorkspace{st: st, diffs: map[string]*gitop.Diff{
		"unstaged:README.md": {Files: []gitop.DiffFile{{Path: "README.md", Added: 1, Deleted: 1}},
			Patch: "diff --git a/README.md b/README.md\nindex 1..2 100644\n--- a/README.md\n+++ b/README.md\n@@ -1 +1 @@\n-Hello\n+Hello, world\n \tindented\n"},
		"staged:both.go":   {Files: []gitop.DiffFile{{Path: "both.go", Added: 1}}, Patch: "@@ -0,0 +1 @@\n+package both\n"},
		"unstaged:both.go": {Files: []gitop.DiffFile{{Path: "both.go", Added: 1}}, Patch: "@@ -1 +1,2 @@\n package both\n+// more\n"},
		"unstaged:logo.png": {Files: []gitop.DiffFile{{Path: "logo.png", Binary: true}},
			Patch: "diff --git a/logo.png b/logo.png\nBinary files a/logo.png and b/logo.png differ\n"},
	}}
}

func TestDiffView(t *testing.T) {
	ws := diffWorkspace()
	hn := newHarness(t, Options{App: ws, LevelChosen: true, Level: config.Beginner}, 80, 24)
	hn.press("enter")
	hn.has("README.md  modified", "Not staged  +1 −1", "@@ -1 +1 @@", "-Hello", "+Hello, world", "    indented", "esc back")
	hn.lacks("diff --git", "index 1..2", "+++ b/README.md", "Staged for the next checkpoint")
	if strings.Join(ws.asked, " ") != "unstaged:README.md" {
		t.Errorf("asked %v", ws.asked)
	}

	// A file with staged and unstaged changes shows both, staged first.
	hn.press("n")
	hn.has("both.go", "Staged for the next checkpoint  +1 −0", "+package both", "Not staged  +1 −0", "+// more")
	txt := hn.text()
	if strings.Index(txt, "Staged for") > strings.Index(txt, "Not staged") {
		t.Error("staged part not first")
	}

	// An untracked file asks for nothing.
	n := len(ws.asked)
	hn.press("n")
	hn.has("new.txt", "Git does not track it yet")
	if len(ws.asked) != n {
		t.Errorf("an untracked file asked %v", ws.asked[n:])
	}
	hn.press("n")
	hn.has("logo.png", "(binary)", "A binary file: its changes cannot be shown as lines.", "Binary files a/logo.png and b/logo.png differ")

	// n wraps round, p goes back.
	hn.press("n")
	hn.has("README.md  modified")
	hn.press("p")
	hn.has("logo.png")

	hn.press("esc")
	hn.has("Changed files (4)")
	hn.lacks("Not staged")
}

func TestDiffScrollAndFailure(t *testing.T) {
	var patch strings.Builder
	patch.WriteString("@@ -1,100 +1,100 @@\n")
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&patch, "+line %d\n", i)
	}
	ws := &fakeWorkspace{st: &gitop.Status{Branch: "main", Head: "abc", Files: []gitop.File{{Path: "long.txt", Index: ".", Worktree: "M", Kind: gitop.KindChanged}}},
		diffs: map[string]*gitop.Diff{"unstaged:long.txt": {Files: []gitop.DiffFile{{Path: "long.txt", Added: 100}}, Patch: patch.String(), Truncated: true}}}
	hn := newHarness(t, Options{App: ws, LevelChosen: true}, 80, 24)
	hn.press("right")
	hn.has("+line 1", "+line 10")
	hn.lacks("+line 30")
	hn.press("space")
	hn.lacks("+line 1\n")
	hn.has("+line 30")
	hn.press("G")
	hn.has("+line 100", fmt.Sprintf("longer than %d MiB", gitop.MaxPatchBytes>>20))
	hn.press("g")
	hn.has("+line 1 ")
	hn.press("j", "j", "k")
	hn.has("+line 1 ")
	hn.lacks("Not staged")
	hn.press("b", "up", "up")
	hn.has("Not staged")

	ws.diffErr = errors.New("the sandbox stopped")
	hn.press("n")
	hn.has("could not read the workspace", "the sandbox stopped")
	hn.press("esc", "q")
	if !hn.quit {
		t.Error("q did not quit")
	}
}

func TestDiffInks(t *testing.T) {
	ws := diffWorkspace()
	hn := newHarness(t, Options{App: ws, LevelChosen: true, Profile: theme.TrueColor}, 80, 24)
	hn.press("enter")
	add := theme.Fg(theme.DiffAddInk).On(theme.DiffAddBg).SGR(theme.TrueColor)
	del := theme.Fg(theme.DiffDelInk).On(theme.DiffDelBg).SGR(theme.TrueColor)
	var sawAdd, sawDel bool
	for _, l := range strings.Split(hn.m.View().Content, "\n") {
		sawAdd = sawAdd || strings.Contains(l, add+"  +Hello, world")
		sawDel = sawDel || strings.Contains(l, del+"  -Hello")
	}
	if !sawAdd || !sawDel {
		t.Errorf("added or deleted lines not in their inks (%v, %v)", sawAdd, sawDel)
	}
}

func TestPreflightGate(t *testing.T) {
	ws := &fakeWorkspace{st: status()}
	hn := newHarness(t, Options{App: ws, Blocked: []string{"cannot start a strict session:", "bwrap: user namespaces are off; see gitbox --check"}}, 80, 24)
	hn.has("cannot start a sandbox on this computer", "user namespaces are off", "does not fall back to a weaker profile", "q quit")
	hn.lacks("How much should Gitbox show?", "Changed files")
	if ws.calls != 0 {
		t.Error("the workspace was read behind the gate")
	}
	hn.press("enter", "r", "1", "2")
	hn.has("cannot start a sandbox")
	if ws.calls != 0 || len(ws.asked) != 0 {
		t.Error("keys reached the workspace behind the gate")
	}
	hn.press("3")
	hn.has("none: the host check failed")
}
