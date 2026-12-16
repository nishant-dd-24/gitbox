package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

func opsHarness(t *testing.T, ws *fakeWorkspace, level string) *harness {
	t.Helper()
	return newHarness(t, Options{App: ws, Level: level, LevelChosen: true, Explain: true}, 80, 24)
}

func cpPlan() *app.CheckpointPlan {
	return &app.CheckpointPlan{Branch: "main", Files: status().Files, New: []string{"new.txt"},
		Diff:       &gitop.Diff{Files: []gitop.DiffFile{{Path: "README.md", Added: 3, Deleted: 1}}},
		Suggestion: "Update 2 files"}
}

func TestCheckpointFlow(t *testing.T) {
	ws := &fakeWorkspace{st: status(), cpPlan: cpPlan()}
	hn := opsHarness(t, ws, config.Beginner)
	hn.press("c")
	hn.has("Save a checkpoint", "A checkpoint saves the chosen files", "It will save 2 files, on branch main:",
		"README.md", "new.txt", "+3 −1 lines", "1 new file Git does not track yet will be added.",
		"Description: Update 2 files", "enter save", "esc cancel")
	hn.lacks("Git: git commit") // the Git command is for experts
	if got := strings.Join(ws.did, "|"); got != "plan-save " {
		t.Fatalf("did %q, want only the plan of every change", got)
	}
	// Typing edits the suggestion; q is text here, not quit.
	hn.press("ctrl+w", "q", "u", "i", "c", "k")
	hn.has("Description: Update 2 quick")
	if hn.quit {
		t.Fatal("q in the description quit")
	}
	calls := ws.calls
	hn.press("enter")
	if got := ws.did[len(ws.did)-1]; got != "save Update 2 quick" {
		t.Fatalf("saved %q", got)
	}
	hn.has("Saved checkpoint abababababab.", "on this computer only until you upload it", "enter back")
	if ws.calls != calls+1 {
		t.Error("the workspace was not read again after the checkpoint")
	}
	hn.press("enter")
	hn.has("Changed files (2)")
}

func TestCheckpointOfMarkedFilesAndCancel(t *testing.T) {
	ws := &fakeWorkspace{st: status(), cpPlan: cpPlan()}
	hn := opsHarness(t, ws, config.Expert)
	hn.press("down", "space") // marks new.txt; focus stays on the last
	hn.has("1 marked: c saves only those", "✓")
	hn.press("c")
	if got := ws.did[0]; got != "plan-save new.txt" {
		t.Fatalf("planned %q, want only the marked file", got)
	}
	hn.has("Git: git commit")
	hn.press("esc")
	hn.has("Not saved; nothing was changed.", "Changed files (2)")
	for _, d := range ws.did {
		if strings.HasPrefix(d, "save ") {
			t.Fatal("cancelling saved")
		}
	}
	// A mark on a file that no longer has changes is dropped.
	ws.st = &gitop.Status{Branch: "main", Head: strings.Repeat("a", 40), Files: status().Files[:1]}
	hn.press("r")
	hn.lacks("marked")
	// An empty description saves nothing: enter on it is refused by the app.
}

func TestCheckpointProblem(t *testing.T) {
	ws := &fakeWorkspace{st: status(), opErr: &app.Problem{Kind: app.ProblemInput, What: "There are no changes to save."}}
	hn := opsHarness(t, ws, config.Beginner)
	hn.press("c")
	hn.has("There are no changes to save.", "enter back")
	ws.opErr = nil
	ws.cpPlan = cpPlan()
	ws.runErr = &app.Problem{Kind: app.ProblemInput, What: "A checkpoint needs a short description of what changed."}
	hn.press("enter", "c", "ctrl+u", "enter")
	hn.has("A checkpoint needs a short description of what changed.")
}

func upPlan() *app.SyncPlan {
	return &app.SyncPlan{Branch: "main", Unsaved: 1, Commits: []gitop.Commit{
		{ID: strings.Repeat("1", 40), Subject: "Add the parser"},
		{ID: strings.Repeat("2", 40), Subject: "Fix \x1b[31mred\x1b[0m"},
	}}
}

func TestUploadFlowAndSignInGate(t *testing.T) {
	ws := &fakeWorkspace{st: status(), upPlan: upPlan(), moved: &gitop.Moved{Branch: "main", New: strings.Repeat("3", 40)}}
	hn := opsHarness(t, ws, config.Beginner)
	hn.press("u")
	hn.has("Upload to GitHub", "Uploading sends 2 checkpoints on main to GitHub:", "Add the parser",
		"1 changed file not in a checkpoint will stay on this computer.", "Press y to upload", "y upload")
	hn.has("Fix \\x1b[31mred\\x1b[0m") // escaped, never drawn
	if ws.did[0] != "plan-upload fetch=false" {
		t.Fatalf("planned %q; the plan reads GitHub as last fetched, so sign-in happens once", ws.did[0])
	}
	// Enter is not a yes for an upload.
	hn.press("enter")
	if len(ws.did) != 1 {
		t.Fatalf("enter uploaded: %q", ws.did)
	}
	var gate []string
	ws.signInMid = func() {
		hn.send(signInMsg{uri: "https://github.com/login/device", code: "WDJB-MJHT", expires: time.Date(2026, 1, 1, 10, 30, 0, 0, time.Local)})
		gate = hn.screen()
		hn.send(signInMsg{ended: true})
	}
	hn.press("y")
	g := strings.Join(gate, "\n")
	for _, want := range []string{"sign in", "https://github.com/login/device", "WDJB-MJHT", "10:30", "ctrl+c stop and quit"} {
		if !strings.Contains(g, want) {
			t.Errorf("the sign-in gate lacks %q:\n%s", want, g)
		}
	}
	hn.has("Uploaded main; GitHub now has it at 333333333333.")
	hn.lacks("WDJB-MJHT")
}

func TestUploadRefusedWhenBehind(t *testing.T) {
	ws := &fakeWorkspace{st: status(), opErr: &app.Problem{Kind: app.ProblemBehind,
		What: "Someone uploaded newer changes to main on GitHub.", Safe: "Nothing was uploaded, and your work is safe on this computer.",
		Next: "Get the latest first, then upload."}}
	hn := opsHarness(t, ws, config.Beginner)
	hn.press("u")
	hn.has("Someone uploaded newer changes", "Get the latest first, then upload.")
	hn.press("esc", "u", "esc")
	hn.has("Changed files (2)")
}

func TestGetLatest(t *testing.T) {
	ws := &fakeWorkspace{st: status(), moved: &gitop.Moved{Branch: "main", Old: strings.Repeat("1", 40), New: strings.Repeat("2", 40)},
		got: &gitop.Log{Commits: []gitop.Commit{{ID: strings.Repeat("2", 40), Subject: "Their change"}}}}
	hn := opsHarness(t, ws, config.Beginner)
	// While it runs it cannot be left with esc: it may be changing the
	// workspace.
	ws.signInMid = func() {
		hn.send(key("esc"))
		if hn.m.flow == nil {
			t.Error("esc left a running change")
		}
	}
	hn.press("g")
	hn.has("Got 1 new checkpoint on main:", "Their change", "A recovery snapshot")
	hn.press("enter")
	ws.signInMid = nil
	ws.moved = &gitop.Moved{Branch: "main", Old: "x", New: "x"}
	hn.press("g")
	hn.has("main is up to date with GitHub.")
}

func TestBranches(t *testing.T) {
	ws := &fakeWorkspace{st: status(), branches: &gitop.Branches{Branches: []gitop.Branch{
		{Name: "main", Current: true, Upstream: "origin/main", Ahead: 2},
		{Name: "draft"},
		{Name: "origin/main", Remote: true},
		{Name: "origin/HEAD", Remote: true},
		{Name: "origin/review", Remote: true},
	}}, swPlan: &app.SwitchPlan{Branch: "draft"}}
	hn := opsHarness(t, ws, config.Beginner)
	hn.press("b")
	hn.has("Branches", "main (you are here)", "2 checkpoints not uploaded", "draft", "on this computer only",
		"review", "on GitHub; switching makes a copy here", "n new branch")
	hn.lacks("HEAD", "origin/")
	// Enter on the branch you are on does nothing.
	hn.press("enter")
	hn.has("Branches")
	// No unsaved changes: the switch happens at once.
	hn.press("down", "enter")
	if got := strings.Join(ws.did, "|"); got != "branches|plan-switch draft|switch draft" {
		t.Fatalf("did %q", got)
	}
	hn.has("Now on draft at cdcdcdcdcdcd.")
	hn.press("enter")

	// With unsaved changes they are listed and a yes is asked.
	ws.did = nil
	ws.swPlan = &app.SwitchPlan{Branch: "review", FromGitHub: true, Unsaved: status().Files[:1]}
	hn.press("b", "down", "down", "enter")
	hn.has("1 changed file not in a checkpoint will come with you to review:", "README.md", "y switch with them")
	hn.press("esc")
	hn.has("Not switched; nothing was changed.")
	hn.press("b", "down", "down", "enter", "y")
	hn.has("Now on review at cdcdcdcdcdcd, made from GitHub's copy.")
}

func TestNewBranch(t *testing.T) {
	ws := &fakeWorkspace{st: status(), branches: &gitop.Branches{Branches: []gitop.Branch{{Name: "main", Current: true}}}}
	hn := opsHarness(t, ws, config.Beginner)
	hn.press("b", "n")
	hn.has("New branch name: ", "type the name", "have not saved")
	hn.send(tea.PasteMsg{Content: "fix/\nparser"})
	hn.has("New branch name: fix/ parser")
	hn.press("ctrl+u")
	for _, k := range "fix/parser" {
		hn.press(string(k))
	}
	hn.press("enter")
	if got := ws.did[len(ws.did)-1]; got != "new-branch fix/parser from=" {
		t.Fatalf("did %q", got)
	}
	hn.has("Now on the new branch fix/parser at efefefefefef.")
	// A bad name is the app's to refuse, in words.
	ws.runErr = &app.Problem{Kind: app.ProblemInput, What: `"a b" cannot be a branch name.`}
	hn.press("enter", "b", "n", "a", "space", "b", "enter")
	hn.has(`"a b" cannot be a branch name.`)
}

func TestOperationsNeedASandbox(t *testing.T) {
	hn := newHarness(t, Options{Level: config.Beginner, LevelChosen: true, Blocked: []string{"no user namespaces"}}, 80, 24)
	hn.press("c", "u", "g", "b")
	if hn.m.flow != nil || hn.m.overlay != overNone {
		t.Fatal("an operation started with the host check failed")
	}
}

func TestNotesArriveLive(t *testing.T) {
	n := &Notes{}
	got := 0
	n.notify(func() { got++ })
	n.Write([]byte("gitbox: partial"))
	if got != 0 {
		t.Fatal("told before a line ended")
	}
	n.Write([]byte(" line\nsecond\n"))
	if got != 1 {
		t.Fatalf("told %d times for one write", got)
	}
	n.notify(nil)
	n.Write([]byte("third\n"))
	if got != 1 {
		t.Fatal("told after notify(nil)")
	}
	// Past the cap, a new line still tells.
	n.notify(func() { got++ })
	for i := 0; i < maxNotes+5; i++ {
		n.Write([]byte("x\n"))
	}
	if got != 1+maxNotes+5 {
		t.Fatalf("told %d times", got)
	}
}

func TestSignInBeforeTheScreen(t *testing.T) {
	s := &SignIn{}
	s.Show("https://github.com/login/device\x1b[2J", "ABCD-1234", time.Now())
	var sent []tea.Msg
	p := s.attach(func(m tea.Msg) { sent = append(sent, m) })
	if p == nil || p.code != "ABCD-1234" || strings.Contains(p.uri, "\x1b") {
		t.Fatalf("pending %+v", p)
	}
	s.Ended()
	if len(sent) != 1 || !sent[0].(signInMsg).ended {
		t.Fatalf("sent %v", sent)
	}
	var nilSignIn *SignIn
	nilSignIn.Show("u", "c", time.Now()) // no screen to show it on: no panic
}

func TestActionFinderStartsWhatTheScreenRuns(t *testing.T) {
	for id := range runKey {
		if _, ok := app.Lookup(id); !ok {
			t.Errorf("runKey names %q, which the catalogue lacks", id)
		}
	}
	ws := &fakeWorkspace{st: status(), upPlan: upPlan()}
	hn := opsHarness(t, ws, config.Beginner)
	hn.press(":")
	for _, k := range "upload" {
		hn.press(string(k))
	}
	hn.press("enter")
	hn.has("Press enter to start it", "the key is u", "enter start")
	hn.press("enter")
	hn.has("Uploading sends 2 checkpoints")
	hn.press("esc", ":")
	for _, k := range "new branch" {
		if k == ' ' {
			hn.press("space")
		} else {
			hn.press(string(k))
		}
	}
	ws.branches = &gitop.Branches{}
	hn.press("enter", "enter")
	hn.has("New branch name: ")
}

func TestDiscardAsksFirst(t *testing.T) {
	ws := &fakeWorkspace{st: status(), disPlan: &app.DiscardPlan{Files: []gitop.File{
		{Path: "README.md", Index: ".", Worktree: "M", Kind: gitop.KindChanged},
		{Path: "b.go", Orig: "a.go", Kind: gitop.KindRenamed},
	}, Untouched: 1}}
	hn := opsHarness(t, ws, config.Beginner)
	hn.press("x")
	hn.has("Discard changes", "2 files would go back to the last checkpoint:", "put back", "README.md",
		"renamed back", "b.go → a.go", "1 new file that Git does not track yet stay", "R brings the changes back",
		"Press y to discard these changes")
	hn.press("enter", "esc")
	hn.has("Not discarded; nothing was changed.")
	if got := strings.Join(ws.did, "|"); got != "plan-discard " {
		t.Fatalf("did %q", got)
	}
	// The marked files only.
	ws.did = nil
	hn.press("down", "space", "x", "y")
	if got := strings.Join(ws.did, "|"); got != "plan-discard new.txt|discard 2" {
		t.Fatalf("did %q", got)
	}
	hn.has("Discarded the changes to 2 files.", "The recovery snapshot taken first still has them")
	hn.press("enter")
	ws.did, ws.runErr = nil, errors.New("helper failed")
	hn.press("x", "y")
	hn.has("helper failed")
}

func TestDeleteBranchConfirms(t *testing.T) {
	ws := &fakeWorkspace{st: status(), branches: &gitop.Branches{Branches: []gitop.Branch{
		{Name: "main", Current: true}, {Name: "draft"}, {Name: "origin/review", Remote: true},
	}}}
	hn := opsHarness(t, ws, config.Beginner)
	// Not the branch you are on, and not one only on GitHub.
	hn.press("b", "d", "down", "down", "d")
	hn.has("Branches")
	hn.press("up", "d")
	hn.has("Delete the branch draft", "Delete draft on this computer? GitHub's copy is not touched.", "y delete it")
	hn.press("esc")
	hn.has("Not deleted; nothing was changed.")
	hn.press("b", "down", "d", "y")
	hn.has("Deleted draft. Its last checkpoint 9a9a9a9a9a9a is kept.", "gitbox git octo/hello new-branch draft --from 9a9a9a9a9a9a")

	// Unmerged: the name is typed before it is deleted anyway.
	ws.did = nil
	ws.delErr = &app.Problem{Kind: app.ProblemUnmerged, What: "draft has 3 checkpoints that no other branch has."}
	hn.press("enter", "b", "down", "d", "y")
	hn.has("draft has 3 checkpoints that no other branch has.", "Type draft to delete it anyway: ", "enter delete it anyway")
	hn.press("d", "r", "enter")
	if got := strings.Join(ws.did, "|"); got != "branches|delete-branch draft force=false" {
		t.Fatalf("did %q", got)
	}
	hn.send(tea.PasteMsg{Content: "aft"})
	hn.press("enter")
	if got := ws.did[len(ws.did)-1]; got != "delete-branch draft force=true" {
		t.Fatalf("did %q", got)
	}
	hn.has("Deleted draft.")
}
