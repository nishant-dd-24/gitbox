package tui

import (
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// TestEditKey: e hands the selected file to the editor's session, in the
// list and in a file's changes, not while a read holds the workspace,
// and the workspace is read again when the editor ends (D-070).
func TestEditKey(t *testing.T) {
	ws := diffWorkspace()
	ws.st.Files = append(ws.st.Files, gitop.File{Path: "gone.txt", Index: ".", Worktree: "D", Kind: gitop.KindChanged})
	var asked []string
	notes := &Notes{}
	o := Options{App: ws, LevelChosen: true, Level: config.Beginner, Notes: notes,
		Edit: func(path string) *exec.Cmd {
			asked = append(asked, path)
			return exec.Command("true")
		}}
	hn := newHarness(t, o, 80, 24)

	hn.press("e")
	if strings.Join(asked, "|") != "README.md" {
		t.Fatalf("e in the list opened %q", asked)
	}
	reads := ws.calls
	hn.send(editedMsg{path: "README.md"})
	if ws.calls != reads+1 {
		t.Errorf("the workspace was read %d times after the editor, want once", ws.calls-reads)
	}

	// In a file's changes, e opens that file and the changes close
	// when the editor ends, since they changed.
	hn.press("j", "enter")
	hn.has("both.go")
	hn.press("e")
	if asked[len(asked)-1] != "both.go" {
		t.Errorf("e in the changes opened %q", asked[len(asked)-1])
	}
	hn.send(editedMsg{path: "both.go"})
	if hn.m.diff != nil {
		t.Error("the changes stayed open after the editor")
	}

	// A failed session's status is shown, then what it said last.
	notes.Write([]byte("workspace octo/hello is in use by another Gitbox session\n"))
	hn.send(editedMsg{path: "both.go", err: exitErr(t, 3)})
	hn.has("The editor's session ended with status 3. It said: workspace")
	if !strings.HasSuffix(hn.m.notice, "It said: workspace octo/hello is in use by another Gitbox session") {
		t.Errorf("notice %q", hn.m.notice)
	}
	hn.send(editedMsg{path: "both.go", err: exitErr(t, 3)})
	hn.has("The editor's session ended with status 3.")
	hn.send(editedMsg{err: errors.New("exec: no such file")})
	hn.has("The editor could not be started: exec: no such file")

	// Not while a read holds the workspace.
	n := len(asked)
	hn.m.loading = true
	hn.press("e")
	hn.m.loading = false
	if len(asked) != n {
		t.Error("e opened the editor during a read")
	}
	hn.has("Press e again when it is done.")

	// A deleted file has nothing to open.
	hn.press("j", "j", "j")
	hn.press("e")
	if len(asked) != n {
		t.Errorf("e opened a deleted file: %q", asked[n:])
	}
	hn.has("gone.txt was deleted")

	// No files: e opens the workspace.
	ws.st.Files = nil
	hn.press("r")
	hn.press("e")
	if len(asked) != n+1 || asked[n] != "" {
		t.Errorf("e with no changes opened %q", asked[n:])
	}

	// Elsewhere, or with no sandbox, e does nothing.
	hn.press("2", "e", "1")
	if len(asked) != n+1 {
		t.Error("e acted outside the Workbench")
	}
	hb := newHarness(t, Options{Edit: o.Edit, Blocked: []string{"no sandbox"}, LevelChosen: true}, 80, 24)
	hb.press("e")
	if len(asked) != n+1 {
		t.Error("e acted with no sandbox")
	}
}

func exitErr(t *testing.T, code int) error {
	t.Helper()
	sh, flag := "sh", "-c"
	if runtime.GOOS == "windows" {
		sh, flag = "cmd", "/c"
	}
	err := exec.Command(sh, flag, "exit "+string(rune('0'+code))).Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("want an exit error, got %v", err)
	}
	return err
}
