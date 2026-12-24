package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// local runs the helper in process against dir, as the sandbox would
// against /workspace. It records what was asked.
type local struct {
	dir    string
	remote string // a bare repository standing in for GitHub
	writes []string
	err    error
	answer []byte
	// native, when set, carries out every step as Trusted Mode does
	// (PLAN 18.6, 18.7): local steps through the gitbox binary's
	// __gitop --native against dir, as the user's Git; fetches and
	// uploads through a transfer repository, with the network step's
	// helper run in process against remote in place of the sandbox.
	native func(context.Context, Call) ([]byte, error)
}

func (l *local) RunGit(ctx context.Context, c Call) ([]byte, error) {
	if l.err != nil {
		return nil, l.err
	}
	if l.answer != nil {
		return l.answer, nil
	}
	if c.Write {
		l.writes = append(l.writes, c.Name)
	}
	if l.native != nil {
		return l.native(ctx, c)
	}
	remote := ""
	if c.Network {
		remote = l.remote
	}
	return json.Marshal(gitop.Run(l.dir, remote, strings.NewReader(string(c.Request))))
}

// gitDirs holds the metadata of the folders that have no .git of their
// own, as in Managed Mode.
var gitDirs = map[string]string{}

// gitCommand is git in dir as the user would run it.
func gitCommand(dir string, args ...string) *exec.Cmd {
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	c.Env = os.Environ()
	if gd := gitDirs[dir]; gd != "" {
		c.Env = append(c.Env, "GIT_DIR="+gd, "GIT_WORK_TREE="+dir)
	}
	return c
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := gitCommand(dir, append([]string{"-c", "user.name=Ada", "-c", "user.email=ada@example.com"}, args...)...)
	c.Env = append(c.Env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func project(t *testing.T) (*App, *local) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("one\n"), 0o644)
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "Start notes")
	l := &local{dir: dir}
	var watch Watch
	if bin := os.Getenv("GITBOX_BIN"); bin != "" {
		watch = runNative(t, l, bin)
	}
	return &App{Repo: "octo/notes", Runner: l, Watch: watch}, l
}

// TestRunsInMode says which runner the journeys used, so that a run with
// GITBOX_BIN shows it covered Trusted Mode's local steps.
func TestRunsInMode(t *testing.T) {
	_, l := project(t)
	if l.native != nil {
		t.Log("journeys run " + nativeMode)
	} else {
		t.Log("journeys run with the helper in process, as the Isolated sandbox runs it")
	}
}

// Journey "See what changed" (addendum §5): the user edits a file and
// adds one, then asks what changed; Gitbox lists both and shows the edit,
// and nothing is written.
func TestJourneySeeWhatChanged(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("one\ntwo\n"), 0o644)
	os.WriteFile(filepath.Join(l.dir, "todo.txt"), []byte("buy milk\n"), 0o644)

	s, err := a.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.Branch != "main" || len(s.Files) != 2 {
		t.Fatalf("status = %+v", s)
	}
	d, err := a.Changes(ctx, false, []string{"notes.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 1 || d.Files[0].Added != 1 || !strings.Contains(d.Patch, "+two") {
		t.Fatalf("changes = %+v", d)
	}
	h, err := a.History(ctx, "", 0)
	if err != nil || len(h.Commits) != 1 || h.Commits[0].Subject != "Start notes" {
		t.Fatalf("history = %+v %v", h, err)
	}
	b, err := a.Branches(ctx)
	if err != nil || len(b.Branches) != 1 || !b.Branches[0].Current {
		t.Fatalf("branches = %+v %v", b, err)
	}
	if len(l.writes) != 0 {
		t.Fatalf("reading wrote: %v", l.writes)
	}
}

func TestProblems(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	kind := func(err error) string {
		var p *Problem
		if !errors.As(err, &p) {
			t.Fatalf("not a problem: %v", err)
		}
		if p.What == "" {
			t.Fatalf("a problem with no words: %+v", p)
		}
		return p.Kind
	}
	if _, err := a.History(ctx, "no-such-branch", 5); kind(err) != ProblemInput {
		t.Errorf("unknown branch: %v", err)
	}
	if _, err := a.History(ctx, "--all", 5); kind(err) != ProblemInput {
		t.Errorf("option as a revision: %v", err)
	}
	if _, err := a.Changes(ctx, false, []string{"/etc/passwd"}); kind(err) != ProblemInput {
		t.Errorf("absolute path: %v", err)
	}
	l.err = workspace.ErrNone
	if _, err := a.Status(ctx); kind(err) != ProblemNoWorkspace || !errors.Is(err, workspace.ErrNone) {
		t.Errorf("no workspace: %v", err)
	}
	l.err = errors.New("sandbox did not pass verification")
	if _, err := a.Status(ctx); kind(err) != ProblemSandbox {
		t.Errorf("sandbox: %v", err)
	}
	var sp *Problem
	if _, err := a.Status(ctx); !errors.As(err, &sp) || sp.Safe != "Gitbox changed none of your files." {
		t.Errorf("sandbox problem says %+v", sp)
	}
	l.err, l.answer = nil, []byte(`{"version":1,"status":{"files":[{"path":"/etc/shadow","kind":"changed","index":".","worktree":"M"}]}}`)
	if _, err := a.Status(ctx); kind(err) != ProblemUntrusted {
		t.Errorf("hostile answer: %v", err)
	}
	// In Trusted Mode the advice names the user's own Git, never a
	// Gitbox session (D-071).
	a.Trusted = true
	var tp *Problem
	if _, err := a.Status(ctx); !errors.As(err, &tp) || strings.Contains(tp.Next, "session") || !strings.Contains(tp.Next, "your own Git") {
		t.Errorf("Trusted advice: %+v", tp)
	}
	a.Trusted = false
	l.answer = nil
	metadata := gitDirs[l.dir]
	if metadata == "" {
		metadata = filepath.Join(l.dir, ".git")
	}
	os.RemoveAll(metadata)
	if _, err := a.Status(ctx); kind(err) != ProblemNotRepository {
		t.Errorf("not a repository: %v", err)
	}
}

// Journey "Save a checkpoint" (addendum §5.1): the user sees the changed
// files, picks some, reviews them with a suggested description, and saves;
// the checkpoint holds exactly those files and runs as a writing
// operation (a recovery snapshot first).
func TestJourneySaveCheckpoint(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	git(t, l.dir, "config", "user.name", "Ada")
	git(t, l.dir, "config", "user.email", "ada@example.com")
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("one\ntwo\n"), 0o644)
	os.WriteFile(filepath.Join(l.dir, "todo.txt"), []byte("buy milk\n"), 0o644)
	os.WriteFile(filepath.Join(l.dir, "scratch.txt"), []byte("not yet\n"), 0o644)

	p, err := a.PlanCheckpoint(ctx, []string{"notes.txt", "todo.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Suggestion != "Update 2 files" || len(p.New) != 1 || p.New[0] != "todo.txt" ||
		p.Diff == nil || len(p.Diff.Files) != 1 || !strings.Contains(p.Diff.Patch, "+two") {
		t.Fatalf("plan = %+v", p)
	}
	if len(l.writes) != 0 {
		t.Fatal("reviewing wrote")
	}
	saved, err := a.Checkpoint(ctx, p, "Add todo and a second note")
	if err != nil {
		t.Fatal(err)
	}
	if saved.Branch != "main" || len(l.writes) != 1 || l.writes[0] != gitop.OpCommit {
		t.Fatalf("saved %+v, writes %v", saved, l.writes)
	}
	h, _ := a.History(ctx, "", 1)
	if h.Commits[0].ID != saved.ID || h.Commits[0].Subject != "Add todo and a second note" {
		t.Fatalf("history = %+v", h.Commits)
	}
	s, _ := a.Status(ctx)
	if len(s.Files) != 1 || s.Files[0].Path != "scratch.txt" {
		t.Fatalf("left over = %+v", s.Files)
	}

	// One renamed file: the suggestion names it, and the old name goes too.
	git(t, l.dir, "mv", "notes.txt", "notes.md")
	p, err = a.PlanCheckpoint(ctx, []string{"notes.md"})
	if err != nil || p.Suggestion != "Rename notes.txt to notes.md" {
		t.Fatalf("rename plan = %+v %v", p, err)
	}
	if _, err := a.Checkpoint(ctx, p, p.Suggestion); err != nil {
		t.Fatal(err)
	}
	if s, _ := a.Status(ctx); len(s.Files) != 1 {
		t.Fatalf("after rename = %+v", s.Files)
	}

	var pr *Problem
	if _, err := a.PlanCheckpoint(ctx, []string{"notes.md"}); !errors.As(err, &pr) || pr.Kind != ProblemInput {
		t.Fatalf("unchanged file: %v", err)
	}
	if _, err := a.Checkpoint(ctx, p, "  "); !errors.As(err, &pr) || pr.Kind != ProblemInput {
		t.Fatalf("empty description: %v", err)
	}
}

// A checkpoint is refused while combined work still has conflicts.
func TestCheckpointRefusedInConflict(t *testing.T) {
	a, l := project(t)
	git(t, l.dir, "checkout", "-q", "-b", "side")
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("side\n"), 0o644)
	git(t, l.dir, "commit", "-q", "-am", "side")
	git(t, l.dir, "checkout", "-q", "main")
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("main\n"), 0o644)
	git(t, l.dir, "commit", "-q", "-am", "main")
	gitCommand(l.dir, "-c", "user.name=a", "-c", "user.email=b", "merge", "-q", "side").Run()
	_, err := a.PlanCheckpoint(context.Background(), nil)
	var pr *Problem
	if !errors.As(err, &pr) || pr.Kind != ProblemConflict || pr.Safe == "" {
		t.Fatalf("conflict: %v", err)
	}
}

// shared gives the project a bare repository standing in for GitHub,
// with main uploaded, and returns a second clone standing for someone
// else.
func shared(t *testing.T, l *local) (other string) {
	l.remote = t.TempDir()
	git(t, l.remote, "init", "-q", "--bare", "-b", "main")
	git(t, l.dir, "push", "-q", l.remote, "main:main")
	other = t.TempDir()
	git(t, other, "clone", "-q", l.remote, ".")
	return other
}

func commitFile(t *testing.T, dir, name, body, msg string) {
	t.Helper()
	os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
	git(t, dir, "add", name)
	git(t, dir, "commit", "-q", "-m", msg)
}

// staleKind is problemKind for a plan reused after it ran, or made by
// hand: with a Watch, as in Trusted Mode, that plan is refused before
// any other check, because the repository changed after its review or
// it had none.
func staleKind(t *testing.T, a *App, err error, want string) bool {
	t.Helper()
	var pr *Problem
	if a.Watch != nil && ((errors.As(err, &pr) && pr.Kind == ProblemChanged) || (err != nil && strings.Contains(err.Error(), "without a review"))) {
		return true
	}
	return problemKind(t, err) == want
}

func problemKind(t *testing.T, err error) string {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || p.What == "" {
		t.Fatalf("not a problem: %v", err)
	}
	return p.Kind
}

// Journeys "Upload my checkpoints" and "Get the latest" (addendum §5.2,
// §5.3): the plan lists what moves; GitHub's newer work is never
// overwritten, and both sides' new work is never combined silently.
func TestJourneyUploadAndGetLatest(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	other := shared(t, l)

	if _, err := a.PlanUpload(ctx, true); problemKind(t, err) != ProblemInput {
		t.Fatalf("upload with nothing new: %v", err)
	}
	commitFile(t, l.dir, "a.txt", "a\n", "Add a")
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("unsaved\n"), 0o644)
	p, err := a.PlanUpload(ctx, true)
	if err != nil || p.Branch != "main" || p.New || len(p.Commits) != 1 || p.Commits[0].Subject != "Add a" || p.Unsaved != 1 {
		t.Fatalf("upload plan: %+v %v", p, err)
	}
	m, err := a.Upload(ctx, p)
	if err != nil || m.New != p.Commits[0].ID {
		t.Fatalf("upload: %+v %v", m, err)
	}
	git(t, l.dir, "checkout", "-q", "--", "notes.txt")

	// Someone else uploads: get latest lists it and fast-forwards.
	git(t, other, "pull", "-q", "origin", "main")
	commitFile(t, other, "b.txt", "b\n", "Add b")
	git(t, other, "push", "-q", "origin", "main")
	if _, err := a.PlanUpload(ctx, true); problemKind(t, err) != ProblemBehind {
		t.Fatalf("upload while behind: %v", err)
	}
	p, err = a.PlanGetLatest(ctx)
	if err != nil || len(p.Commits) != 1 || p.Commits[0].Subject != "Add b" {
		t.Fatalf("get-latest plan: %+v %v", p, err)
	}
	if m, err = a.GetLatest(ctx, p); err != nil || m.New != p.Commits[0].ID {
		t.Fatalf("get latest: %+v %v", m, err)
	}
	if p, err = a.PlanGetLatest(ctx); err != nil || len(p.Commits) != 0 {
		t.Fatalf("up to date: %+v %v", p, err)
	}

	// In one step, with no plan: what arrived is listed.
	commitFile(t, other, "b2.txt", "b2\n", "Add b2")
	git(t, other, "push", "-q", "origin", "main")
	m, got, err := a.GetLatestNow(ctx)
	if err != nil || m.Old == m.New || len(got.Commits) != 1 || got.Commits[0].Subject != "Add b2" {
		t.Fatalf("get latest now: %+v %+v %v", m, got, err)
	}
	if m, got, err = a.GetLatestNow(ctx); err != nil || m.Old != m.New || len(got.Commits) != 0 {
		t.Fatalf("get latest now, up to date: %+v %+v %v", m, got, err)
	}

	// Both sides move: neither upload nor get-latest goes ahead.
	commitFile(t, other, "c.txt", "c\n", "Add c")
	git(t, other, "push", "-q", "origin", "main")
	commitFile(t, l.dir, "d.txt", "d\n", "Add d")
	if _, err := a.PlanGetLatest(ctx); problemKind(t, err) != ProblemDiverged {
		t.Fatalf("get latest diverged: %v", err)
	}
	if _, err := a.PlanUpload(ctx, true); problemKind(t, err) != ProblemBehind {
		t.Fatalf("upload diverged: %v", err)
	}
	// As last fetched it shows the same.
	if _, err := a.PlanUpload(ctx, false); problemKind(t, err) != ProblemBehind {
		t.Fatalf("upload diverged, as last fetched: %v", err)
	}
	// An upload whose plan is out of date is still refused, never forced.
	if _, err := a.Upload(ctx, &SyncPlan{Branch: "main"}); !staleKind(t, a, err, ProblemBehind) {
		t.Fatalf("stale upload: %v", err)
	}

	// A new branch is uploaded as new; getting it before then has nothing to get.
	git(t, l.dir, "checkout", "-q", "-b", "idea")
	if _, err := a.PlanGetLatest(ctx); problemKind(t, err) != ProblemInput {
		t.Fatalf("get latest of a local branch: %v", err)
	}
	if p, err = a.PlanUpload(ctx, true); err != nil || !p.New || len(p.Commits) == 0 {
		t.Fatalf("new branch plan: %+v %v", p, err)
	}
	if _, err := a.Upload(ctx, p); err != nil {
		t.Fatal(err)
	}

	// Every network step was a write, so each had a snapshot first.
	for _, w := range l.writes {
		if w != gitop.OpFetch && w != gitop.OpPush && w != gitop.OpPull && w != gitop.OpCommit {
			t.Fatalf("unexpected write %s", w)
		}
	}
	if _, err := (&App{Runner: l}).PlanUpload(ctx, true); problemKind(t, err) != ProblemInput {
		t.Fatal("upload from the default workspace")
	}
}

func TestGetLatestKeepsLocalChanges(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	other := shared(t, l)
	commitFile(t, other, "notes.txt", "theirs\n", "Edit notes")
	git(t, other, "push", "-q", "origin", "main")
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("mine\n"), 0o644)
	p, err := a.PlanGetLatest(ctx)
	if err != nil || p.Unsaved != 1 {
		t.Fatalf("plan: %+v %v", p, err)
	}
	if _, err := a.GetLatest(ctx, p); problemKind(t, err) != ProblemLocalChanges {
		t.Fatalf("get latest over local changes: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(l.dir, "notes.txt")); string(b) != "mine\n" {
		t.Fatal("local change lost")
	}
}

// Journey "Work in a separate area" (addendum §5.4): create a branch,
// switch with unsaved changes (warned), and delete with safeguards.
func TestJourneyBranches(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	other := shared(t, l)

	m, err := a.NewBranch(ctx, "idea", "")
	if err != nil || m.Branch != "idea" || m.Old != m.New {
		t.Fatalf("new branch: %+v %v", m, err)
	}
	if _, err := a.NewBranch(ctx, "idea", ""); problemKind(t, err) != ProblemExists {
		t.Fatalf("new branch twice: %v", err)
	}
	for _, bad := range []string{"-x", "a b", "x.lock", ""} {
		if _, err := a.NewBranch(ctx, bad, ""); problemKind(t, err) != ProblemInput {
			t.Fatalf("new branch %q: %v", bad, err)
		}
	}
	commitFile(t, l.dir, "idea.txt", "idea\n", "Idea")

	// Unsaved changes are listed before switching, and come along.
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("one\nmore\n"), 0o644)
	p, err := a.PlanSwitch(ctx, "main")
	if err != nil || len(p.Unsaved) != 1 || p.Unsaved[0].Path != "notes.txt" || p.FromGitHub {
		t.Fatalf("plan switch: %+v %v", p, err)
	}
	if _, err := a.Switch(ctx, p); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(l.dir, "notes.txt")); string(b) != "one\nmore\n" {
		t.Fatal("unsaved change lost")
	}
	if _, err := a.PlanSwitch(ctx, "main"); problemKind(t, err) != ProblemInput {
		t.Fatalf("switch to the current branch: %v", err)
	}
	if _, err := a.PlanSwitch(ctx, "nowhere"); problemKind(t, err) != ProblemInput {
		t.Fatalf("switch to nothing: %v", err)
	}
	// A change Git would overwrite stops the switch, and nothing changes.
	git(t, l.dir, "checkout", "-q", "--", "notes.txt")
	os.WriteFile(filepath.Join(l.dir, "idea.txt"), []byte("mine\n"), 0o644)
	p, _ = a.PlanSwitch(ctx, "idea")
	if _, err := a.Switch(ctx, p); problemKind(t, err) != ProblemLocalChanges {
		t.Fatalf("switch over an untracked file: %v", err)
	}
	os.Remove(filepath.Join(l.dir, "idea.txt"))

	// A branch on GitHub only is made here.
	git(t, other, "checkout", "-q", "-b", "theirs")
	commitFile(t, other, "t.txt", "t\n", "Theirs")
	git(t, other, "push", "-q", "origin", "theirs")
	if _, err := a.PlanGetLatest(ctx); err != nil { // fetches
		t.Fatal(err)
	}
	if p, err = a.PlanSwitch(ctx, "theirs"); err != nil || !p.FromGitHub {
		t.Fatalf("plan switch to theirs: %+v %v", p, err)
	}
	if _, err := a.Switch(ctx, p); err != nil {
		t.Fatal(err)
	}

	// Delete: not the current branch; unmerged work needs force and is kept.
	if _, err := a.DeleteBranch(ctx, "theirs", false); problemKind(t, err) != ProblemCurrent {
		t.Fatalf("delete current: %v", err)
	}
	p, _ = a.PlanSwitch(ctx, "main")
	a.Switch(ctx, p)
	_, err = a.DeleteBranch(ctx, "idea", false)
	var pr *Problem
	if !errors.As(err, &pr) || pr.Kind != ProblemUnmerged || !strings.Contains(pr.What, "1 checkpoint") {
		t.Fatalf("delete unmerged: %v", err)
	}
	m, err = a.DeleteBranch(ctx, "idea", true)
	if err != nil || m.Old == "" {
		t.Fatalf("delete: %+v %v", m, err)
	}
	// It can be made a branch again from the kept checkpoint.
	if m2, err := a.NewBranch(ctx, "idea-again", m.Old); err != nil || m2.New != m.Old {
		t.Fatalf("bring back: %+v %v", m2, err)
	}
}

// Journey "Combine work" (addendum §5.5): a clean combination; then a
// conflicting one shown side by side, settled, and finished; and one
// aborted back to where it started.
func TestJourneyCombine(t *testing.T) {
	a, l := project(t)
	a.Identity = &gitop.Identity{Name: "Ada", Email: "ada@example.com"}
	ctx := context.Background()
	git(t, l.dir, "checkout", "-q", "-b", "idea")
	commitFile(t, l.dir, "idea.txt", "idea\n", "Idea")
	git(t, l.dir, "checkout", "-q", "main")
	commitFile(t, l.dir, "main.txt", "main\n", "Main")

	p, err := a.PlanCombine(ctx, "idea")
	if err != nil || p.Into != "main" || len(p.Commits) != 1 || p.Commits[0].Subject != "Idea" {
		t.Fatalf("plan: %+v %v", p, err)
	}
	c, err := a.Combine(ctx, p)
	if err != nil || c.New == "" {
		t.Fatalf("combine: %+v %v", c, err)
	}
	if _, err := a.PlanCombine(ctx, "idea"); problemKind(t, err) != ProblemInput {
		t.Fatalf("combine again: %v", err)
	}

	// Both change notes.txt.
	git(t, l.dir, "checkout", "-q", "idea")
	commitFile(t, l.dir, "notes.txt", "theirs\n", "Their notes")
	git(t, l.dir, "checkout", "-q", "main")
	commitFile(t, l.dir, "notes.txt", "ours\n", "Our notes")
	start := strings.TrimSpace(gitOut(t, l.dir, "rev-parse", "HEAD"))
	p, _ = a.PlanCombine(ctx, "idea")
	if c, err = a.Combine(ctx, p); err != nil || c.New != "" || len(c.Conflicts) != 1 || c.Conflicts[0] != "notes.txt" {
		t.Fatalf("conflicting combine: %+v %v", c, err)
	}
	if _, err := a.PlanCombine(ctx, "idea"); problemKind(t, err) != ProblemConflict {
		t.Fatalf("combine during a combination: %v", err)
	}
	if _, err := a.PlanCheckpoint(ctx, nil); problemKind(t, err) != ProblemConflict {
		t.Fatalf("checkpoint during conflicts: %v", err)
	}
	v, err := a.ConflictVersions(ctx, "notes.txt")
	if err != nil || v.Ours != "ours\n" || v.Theirs != "theirs\n" {
		t.Fatalf("versions: %+v %v", v, err)
	}
	if _, err := a.ConflictVersions(ctx, "main.txt"); problemKind(t, err) != ProblemInput {
		t.Fatalf("versions of a clean file: %v", err)
	}
	if _, err := a.FinishCombine(ctx); problemKind(t, err) != ProblemConflict {
		t.Fatalf("finish with conflicts: %v", err)
	}
	if _, err := a.Resolve(ctx, []string{"notes.txt"}, gitop.TakeEdited); problemKind(t, err) != ProblemConflict {
		t.Fatalf("resolve with markers: %v", err)
	}
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("ours and theirs\n"), 0o644)
	if _, err := a.Resolve(ctx, []string{"notes.txt"}, gitop.TakeEdited); err != nil {
		t.Fatal(err)
	}
	if s, err := a.FinishCombine(ctx); err != nil || s.Branch != "main" {
		t.Fatalf("finish: %+v %v", s, err)
	}

	// Abort goes back to the start.
	git(t, l.dir, "reset", "-q", "--hard", start)
	p, _ = a.PlanCombine(ctx, "idea")
	a.Combine(ctx, p)
	if paths, ongoing, err := a.Conflicts(ctx); err != nil || ongoing != OngoingCombine || len(paths) != 1 {
		t.Fatalf("conflicts: %v %v %v", paths, ongoing, err)
	}
	if s, err := a.AbortCombine(ctx); err != nil || s.ID != start {
		t.Fatalf("abort: %+v %v", s, err)
	}
	if _, err := a.AbortCombine(ctx); problemKind(t, err) != ProblemInput {
		t.Fatalf("abort with nothing: %v", err)
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitCommand(dir, args...).Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// Journey "Undo" (addendum §7): discard unsaved changes, revert a
// checkpoint (and a merge, choosing the side to keep), and reset, soft
// and hard, with the checkpoints that leave the branch listed and kept.
func TestJourneyUndo(t *testing.T) {
	a, l := project(t)
	a.Identity = &gitop.Identity{Name: "Ada", Email: "ada@example.com"}
	ctx := context.Background()
	remote := t.TempDir()
	git(t, remote, "init", "-q", "--bare", "-b", "main")
	git(t, l.dir, "remote", "add", "origin", remote)
	git(t, l.dir, "push", "-q", "-u", "origin", "main")
	start := strings.TrimSpace(gitOut(t, l.dir, "rev-parse", "HEAD"))

	// Discard.
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("oops\n"), 0o644)
	os.WriteFile(filepath.Join(l.dir, "scratch.txt"), []byte("x\n"), 0o644)
	if _, err := a.PlanDiscard(ctx, []string{"clean.txt"}); problemKind(t, err) != ProblemInput {
		t.Fatalf("discard an unchanged file: %v", err)
	}
	d, err := a.PlanDiscard(ctx, nil)
	if err != nil || len(d.Files) != 1 || d.Files[0].Path != "notes.txt" || d.Untouched != 1 {
		t.Fatalf("plan discard: %+v %v", d, err)
	}
	if st, err := a.Discard(ctx, d); err != nil || len(st.Files) != 1 {
		t.Fatalf("discard: %+v %v", st, err)
	}
	if _, err := a.PlanDiscard(ctx, nil); problemKind(t, err) != ProblemInput {
		t.Fatalf("only an untracked file: %v", err)
	}
	if d, err = a.PlanDiscard(ctx, []string{"scratch.txt"}); err != nil {
		t.Fatal(err)
	}
	if st, err := a.Discard(ctx, d); err != nil || len(st.Files) != 0 {
		t.Fatalf("discard a named new file: %+v %v", st, err)
	}

	// Revert.
	commitFile(t, l.dir, "notes.txt", "one\ntwo\n", "Add two")
	p, err := a.PlanRevert(ctx, "HEAD", 0)
	if err != nil || p.Commit.Subject != "Add two" || p.Changes == nil || len(p.Changes.Files) != 1 || p.NeedsParent() {
		t.Fatalf("plan revert: %+v %v", p, err)
	}
	if c, err := a.Revert(ctx, p); err != nil || c.New == "" {
		t.Fatalf("revert: %+v %v", c, err)
	}
	if _, err := a.Revert(ctx, p); !staleKind(t, a, err, ProblemInput) {
		t.Fatalf("revert twice: %v", err)
	}

	// Reverting a merge asks which side to keep.
	git(t, l.dir, "checkout", "-q", "-b", "idea")
	commitFile(t, l.dir, "idea.txt", "idea\n", "Idea")
	git(t, l.dir, "checkout", "-q", "main")
	git(t, l.dir, "merge", "-q", "--no-ff", "--no-edit", "idea")
	p, err = a.PlanRevert(ctx, "HEAD", 0)
	if err != nil || !p.NeedsParent() || len(p.Parents) != 2 || p.Parents[1].Subject != "Idea" {
		t.Fatalf("plan merge revert: %+v %v", p, err)
	}
	if _, err := a.Revert(ctx, p); !staleKind(t, a, err, ProblemInput) {
		t.Fatalf("revert a merge without a side: %v", err)
	}
	if p, err = a.PlanRevert(ctx, "HEAD", 1); err != nil || p.Changes == nil || p.Changes.Files[0].Path != "idea.txt" {
		t.Fatalf("plan merge revert, side 1: %+v %v", p, err)
	}
	if _, err := a.Revert(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(l.dir, "idea.txt")); !os.IsNotExist(err) {
		t.Fatal("idea.txt still there")
	}

	// Reset: what leaves the branch is listed; uploaded work is flagged.
	git(t, l.dir, "push", "-q", "origin", "main")
	commitFile(t, l.dir, "local.txt", "l\n", "Local only")
	r, err := a.PlanReset(ctx, start, gitop.ResetMixed)
	if err != nil || len(r.Leaving) != 6 || !r.OnGitHub || r.Leaving[0].Subject != "Local only" || len(r.Lost) != 0 {
		t.Fatalf("plan reset: leaving %d, on GitHub %v, %v", len(r.Leaving), r.OnGitHub, err)
	}
	r, _ = a.PlanReset(ctx, "HEAD~1", gitop.ResetSoft)
	if r.OnGitHub || len(r.Leaving) != 1 {
		t.Fatalf("plan local reset: %+v", r)
	}
	before := strings.TrimSpace(gitOut(t, l.dir, "rev-parse", "HEAD"))
	if m, err := a.Reset(ctx, r); err != nil || m.Old != before {
		t.Fatalf("reset: %+v %v", m, err)
	}
	if !strings.Contains(gitOut(t, l.dir, "status", "--porcelain"), "A  local.txt") {
		t.Fatal("soft reset did not keep the change staged")
	}
	r, err = a.PlanReset(ctx, "HEAD", gitop.ResetHard)
	if err != nil || len(r.Leaving) != 0 || len(r.Lost) != 1 {
		t.Fatalf("plan hard reset: %+v %v", r, err)
	}
	if _, err := a.Reset(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(l.dir, "local.txt")); !os.IsNotExist(err) {
		t.Fatal("hard reset kept local.txt")
	}
	if _, err := a.PlanReset(ctx, "HEAD", gitop.ResetHard); problemKind(t, err) != ProblemInput {
		t.Fatalf("reset to where it is: %v", err)
	}
	if got := strings.TrimSpace(gitOut(t, l.dir, "rev-parse", gitop.ResetRef("main", before))); got != before {
		t.Fatalf("kept %s, want %s", got, before)
	}
}

// Journey "Replace GitHub's copy" (a force push, addendum §5.3, §10):
// shown in full first, kept on this computer, refused if GitHub moved
// since the review, and refused where GitHub protects the branch.
// The newest checkpoint can be taken back while nobody else has it: its
// changes are among the files again, and nothing else moves.
func TestUndoCheckpoint(t *testing.T) {
	ctx := context.Background()
	a, l := project(t)
	shared(t, l)
	id := func(rev string) string { return strings.TrimSpace(gitOut(t, l.dir, "rev-parse", rev)) }
	if _, err := a.UndoCheckpoint(ctx, id("HEAD")); problemKind(t, err) != ProblemInput {
		t.Fatalf("a checkpoint that is on GitHub: %v", err)
	}
	before := id("HEAD")
	commitFile(t, l.dir, "page.aspx", "<h1>\n", "Registration page")
	saved := id("HEAD")
	if _, err := a.UndoCheckpoint(ctx, before); problemKind(t, err) != ProblemInput {
		t.Fatalf("an older checkpoint: %v", err)
	}
	m, err := a.UndoCheckpoint(ctx, saved)
	if err != nil || m != "Registration page" || id("HEAD") != before {
		t.Fatalf("%q %v, now at %s", m, err, id("HEAD"))
	}
	if b, err := os.ReadFile(filepath.Join(l.dir, "page.aspx")); err != nil || string(b) != "<h1>\n" {
		t.Fatalf("the file: %q %v", b, err)
	}
	if _, err := a.UndoCheckpoint(ctx, saved); problemKind(t, err) != ProblemInput {
		t.Fatalf("twice: %v", err)
	}
	if st, err := a.Status(ctx); err != nil || len(st.Files) != 1 || st.Ahead != 0 {
		t.Fatalf("%+v %v", st, err)
	}
}

// What the state in words needs: the newest checkpoint here, and what
// GitHub has and this PC does not.
func TestAround(t *testing.T) {
	ctx := context.Background()
	a, l := project(t)
	other := shared(t, l)
	st, err := a.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	last, news, err := a.Around(ctx, st)
	if err != nil || last == nil || last.ID != st.Head || len(news) != 0 {
		t.Fatalf("%+v %v %v", last, news, err)
	}
	commitFile(t, other, "theirs.aspx", "x\n", "Their page")
	git(t, other, "push", "-q", "origin", "HEAD")
	git(t, l.dir, "fetch", "-q", l.remote, "+refs/heads/*:refs/remotes/origin/*")
	git(t, l.dir, "config", "remote.origin.url", l.remote)
	git(t, l.dir, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	git(t, l.dir, "branch", "-q", "--set-upstream-to=origin/main")
	if st, err = a.Status(ctx); err != nil || st.Behind != 1 {
		t.Fatalf("%+v %v", st, err)
	}
	if _, news, err = a.Around(ctx, st); err != nil || len(news) != 1 || news[0].Subject != "Their page" {
		t.Fatalf("%v %v", news, err)
	}
	// Combined, mine and the combination wait, wherever they stand in the
	// list; theirs does not.
	if w, err := a.NotUploaded(ctx); err != nil || len(w) != 0 {
		t.Fatalf("nothing waits yet: %v %v", w, err)
	}
	commitFile(t, l.dir, "mine.aspx", "y\n", "My page")
	git(t, l.dir, "merge", "-q", "--no-edit", "origin/main")
	w, err := a.NotUploaded(ctx)
	if err != nil || len(w) != 2 || !slices.ContainsFunc(w, func(c gitop.Commit) bool { return c.Subject == "My page" }) {
		t.Fatalf("what waits: %v %v", w, err)
	}
	if last, news, err := a.Around(ctx, &gitop.Status{}); last != nil || news != nil || err != nil {
		t.Fatalf("before the first checkpoint: %v %v %v", last, news, err)
	}
}

func TestJourneyReplace(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	other := shared(t, l)

	if _, err := a.PlanReplace(ctx); problemKind(t, err) != ProblemInput {
		t.Fatalf("replace with nothing to replace: %v", err)
	}
	commitFile(t, other, "b.txt", "b\n", "Add b")
	git(t, other, "push", "-q", "origin", "main")
	commitFile(t, l.dir, "d.txt", "d\n", "Add d")
	if _, err := a.PlanUpload(ctx, true); problemKind(t, err) != ProblemBehind {
		t.Fatalf("upload diverged: %v", err)
	}
	git(t, l.dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	p, err := a.PlanReplace(ctx)
	if err != nil || p.Branch != "main" || !p.Main || len(p.Leaving) != 1 || p.Leaving[0].Subject != "Add b" ||
		len(p.Uploading) != 1 || p.Uploading[0].Subject != "Add d" || p.OnGitHub != p.Leaving[0].ID || p.Yours != p.Uploading[0].ID {
		t.Fatalf("replace plan: %+v %v", p, err)
	}

	// GitHub moves after the review: nothing is replaced.
	commitFile(t, other, "c.txt", "c\n", "Add c")
	git(t, other, "push", "-q", "origin", "main")
	_, err = a.Replace(ctx, p)
	var pr *Problem
	if problemKind(t, err) != ProblemBehind || !errors.As(err, &pr) || !strings.Contains(pr.What, "changed since") {
		t.Fatalf("replace after GitHub moved: %v", err)
	}
	theirs := strings.TrimSpace(gitOut(t, other, "rev-parse", "HEAD"))
	if strings.TrimSpace(gitOut(t, l.remote, "rev-parse", "main")) != theirs {
		t.Fatal("newer work on GitHub was replaced")
	}

	// Reviewed again, it goes, and what left GitHub is kept here.
	if p, err = a.PlanReplace(ctx); err != nil || len(p.Leaving) != 2 || p.OnGitHub != theirs {
		t.Fatalf("second plan: %+v %v", p, err)
	}
	m, err := a.Replace(ctx, p)
	if err != nil || m.Old != theirs || m.New != p.Yours {
		t.Fatalf("replace: %+v %v", m, err)
	}
	if strings.TrimSpace(gitOut(t, l.remote, "rev-parse", "main")) != p.Yours {
		t.Fatal("GitHub's copy was not replaced")
	}
	if strings.TrimSpace(gitOut(t, l.dir, "rev-parse", p.Kept)) != theirs {
		t.Fatal("the replaced work was not kept")
	}
	if _, err := a.PlanReplace(ctx); problemKind(t, err) != ProblemInput {
		t.Fatalf("replace when up to date: %v", err)
	}

	// GitHub's branch protection is respected, not worked around.
	git(t, other, "fetch", "-q", "origin")
	git(t, other, "reset", "-q", "--hard", "origin/main")
	commitFile(t, other, "e.txt", "e\n", "Add e")
	git(t, other, "push", "-q", "origin", "main")
	hook := filepath.Join(l.remote, "hooks", "pre-receive")
	os.WriteFile(hook, []byte("#!/bin/sh\necho 'error: GH006: Protected branch update failed for refs/heads/main.' >&2\nexit 1\n"), 0o755)
	commitFile(t, l.dir, "f.txt", "f\n", "Add f")
	if p, err = a.PlanReplace(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Replace(ctx, p); problemKind(t, err) != ProblemProtected {
		t.Fatalf("replace a protected branch: %v", err)
	}
	if _, err := a.Replace(ctx, &ReplacePlan{Branch: "main"}); !staleKind(t, a, err, ProblemInput) {
		t.Fatalf("replace without a plan: %v", err)
	}

	// A branch only here has nothing to replace.
	git(t, l.dir, "checkout", "-q", "-b", "idea")
	if _, err := a.PlanReplace(ctx); problemKind(t, err) != ProblemInput {
		t.Fatalf("replace a local branch: %v", err)
	}
	for _, w := range l.writes {
		if w != gitop.OpFetch && w != gitop.OpPush {
			t.Fatalf("unexpected write %s", w)
		}
	}
}

// Journey "Fix the last checkpoint" (PLAN 13.9): a new description and a
// forgotten file, the old checkpoint kept, and a warning when it is
// already on GitHub.
func TestJourneyAmend(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	a.Identity = &gitop.Identity{Name: "Ada", Email: "ada@example.com"}
	if _, err := a.PlanAmend(ctx, "", nil); problemKind(t, err) != ProblemInput {
		t.Fatalf("amend with nothing: %v", err)
	}
	commitFile(t, l.dir, "a.txt", "a\n", "Add a, tpyo")
	old := strings.TrimSpace(gitOut(t, l.dir, "rev-parse", "HEAD"))
	os.WriteFile(filepath.Join(l.dir, "b.txt"), []byte("b\n"), 0o644)
	if _, err := a.PlanAmend(ctx, "", []string{"nope.txt"}); problemKind(t, err) != ProblemInput {
		t.Fatalf("amend an unchanged file: %v", err)
	}
	p, err := a.PlanAmend(ctx, "Add a and b", []string{"b.txt"})
	if err != nil || p.Commit.ID != old || p.Commit.Subject != "Add a, tpyo" || len(p.Files) != 1 || p.OnGitHub {
		t.Fatalf("amend plan: %+v %v", p, err)
	}
	m, err := a.Amend(ctx, p)
	if err != nil || m.Old != old || m.Branch != "main" {
		t.Fatalf("amend: %+v %v", m, err)
	}
	if got := strings.TrimSpace(gitOut(t, l.dir, "log", "-1", "--format=%s")); got != "Add a and b" {
		t.Fatalf("message %q", got)
	}
	if got := strings.TrimSpace(gitOut(t, l.dir, "show", "--name-only", "--format=", "HEAD")); got != "a.txt\nb.txt" {
		t.Fatalf("files %q", got)
	}
	if got := strings.TrimSpace(gitOut(t, l.dir, "rev-parse", gitop.RewrittenRef("main", old))); got != old {
		t.Fatal("old checkpoint not kept")
	}

	// Once uploaded, the plan says so.
	shared(t, l)
	git(t, l.dir, "fetch", "-q", l.remote, "+refs/heads/*:refs/remotes/origin/*")
	git(t, l.dir, "config", "branch.main.remote", "origin")
	git(t, l.dir, "config", "branch.main.merge", "refs/heads/main")
	git(t, l.dir, "remote", "add", "origin", l.remote)
	if p, err = a.PlanAmend(ctx, "Again", nil); err != nil || !p.OnGitHub {
		t.Fatalf("amend an uploaded checkpoint: %+v %v", p, err)
	}
	commitFile(t, l.dir, "c.txt", "c\n", "Add c")
	if p, err = a.PlanAmend(ctx, "Add c, really", nil); err != nil || p.OnGitHub {
		t.Fatalf("amend a local checkpoint: %+v %v", p, err)
	}
}

// Journey "Copy a checkpoint" (cherry-pick, PLAN 13.9): reviewed with its
// changes, recorded by the same author, conflicts settled as in a
// combination, and nothing recorded twice.
func TestJourneyCopy(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	a.Identity = &gitop.Identity{Name: "Ada", Email: "ada@example.com"}
	git(t, l.dir, "checkout", "-q", "-b", "idea")
	commitFile(t, l.dir, "idea.txt", "idea\n", "An idea")
	idea := strings.TrimSpace(gitOut(t, l.dir, "rev-parse", "HEAD"))
	commitFile(t, l.dir, "notes.txt", "idea's notes\n", "Notes on idea")
	clash := strings.TrimSpace(gitOut(t, l.dir, "rev-parse", "HEAD"))
	git(t, l.dir, "checkout", "-q", "main")

	p, err := a.PlanCopy(ctx, idea, 0)
	if err != nil || p.Branch != "main" || p.Commit.Subject != "An idea" || p.Changes == nil || len(p.Changes.Files) != 1 {
		t.Fatalf("copy plan: %+v %v", p, err)
	}
	if c, err := a.Copy(ctx, p); err != nil || c.New == "" {
		t.Fatalf("copy: %+v %v", c, err)
	}
	if _, err := a.Copy(ctx, p); !staleKind(t, a, err, ProblemInput) {
		t.Fatalf("copy twice: %v", err)
	}

	commitFile(t, l.dir, "notes.txt", "main's notes\n", "Notes on main")
	if p, err = a.PlanCopy(ctx, clash, 0); err != nil {
		t.Fatal(err)
	}
	c, err := a.Copy(ctx, p)
	if err != nil || len(c.Conflicts) != 1 {
		t.Fatalf("copy with a conflict: %+v %v", c, err)
	}
	if _, ongoing, err := a.Conflicts(ctx); err != nil || ongoing != OngoingCopy {
		t.Fatalf("ongoing: %q %v", ongoing, err)
	}
	if _, err := a.PlanCopy(ctx, idea, 0); problemKind(t, err) != ProblemConflict {
		t.Fatalf("copy while copying: %v", err)
	}
	// Keeping only this branch's version leaves nothing to copy.
	head := strings.TrimSpace(gitOut(t, l.dir, "rev-parse", "HEAD"))
	if _, err := a.Resolve(ctx, []string{"notes.txt"}, gitop.TakeOurs); err != nil {
		t.Fatal(err)
	}
	if _, err := a.FinishCombine(ctx); problemKind(t, err) != ProblemInput {
		t.Fatalf("finish an empty copy: %v", err)
	}
	if _, ongoing, _ := a.Conflicts(ctx); ongoing != OngoingNone || strings.TrimSpace(gitOut(t, l.dir, "rev-parse", "HEAD")) != head {
		t.Fatalf("an empty copy left %q", ongoing)
	}
	if a.Watch != nil { // the repository changed since that review
		if p, err = a.PlanCopy(ctx, clash, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.Copy(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Resolve(ctx, []string{"notes.txt"}, gitop.TakeTheirs); err != nil {
		t.Fatal(err)
	}
	if _, err := a.FinishCombine(ctx); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(gitOut(t, l.dir, "log", "-1", "--format=%s")); got != "Notes on idea" {
		t.Fatalf("finished copy: %q", got)
	}
}

func TestJourneyRearrange(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	a.Identity = &gitop.Identity{Name: "Ada", Email: "ada@example.com"}
	rev := func(r string) string { return strings.TrimSpace(gitOut(t, l.dir, "rev-parse", r)) }
	base := rev("HEAD")
	commitFile(t, l.dir, "b.txt", "1\n", "Add b")
	c1 := rev("HEAD")
	commitFile(t, l.dir, "c.txt", "c\n", "Add c")
	c2 := rev("HEAD")
	commitFile(t, l.dir, "b.txt", "2\n", "Change b")
	c3 := rev("HEAD")

	if _, err := a.PlanRearrange(ctx, c3); problemKind(t, err) != ProblemInput {
		t.Fatalf("rearrange after the last checkpoint: %v", err)
	}
	p, err := a.PlanRearrange(ctx, base)
	if err != nil || p.Branch != "main" || len(p.Commits) != 3 || p.Commits[0].ID != c1 || p.Commits[2].ID != c3 || p.OnGitHub {
		t.Fatalf("plan: %+v %v", p, err)
	}
	if _, err := a.Rearrange(ctx, p, []gitop.Step{{Action: gitop.StepPick, ID: c1}}); problemKind(t, err) != ProblemInput {
		t.Fatalf("steps leaving one out: %v", err)
	}
	same := []gitop.Step{{Action: gitop.StepPick, ID: c1}, {Action: gitop.StepPick, ID: c2}, {Action: gitop.StepPick, ID: c3}}
	if _, err := a.Rearrange(ctx, p, same); problemKind(t, err) != ProblemInput {
		t.Fatalf("same order: %v", err)
	}

	// Moving "Change b" before "Add b" conflicts; settle and finish.
	c, err := a.Rearrange(ctx, p, []gitop.Step{{Action: gitop.StepPick, ID: c2}, {Action: gitop.StepPick, ID: c3}, {Action: gitop.StepFixup, ID: c1}})
	if err != nil || len(c.Conflicts) != 1 {
		t.Fatalf("rearrange with a conflict: %+v %v", c, err)
	}
	if _, ongoing, err := a.Conflicts(ctx); err != nil || ongoing != OngoingRearrange {
		t.Fatalf("ongoing: %q %v", ongoing, err)
	}
	if _, err := a.PlanRearrange(ctx, base); problemKind(t, err) != ProblemConflict {
		t.Fatalf("rearrange while rearranging: %v", err)
	}
	if _, err := a.Resolve(ctx, []string{"b.txt"}, gitop.TakeTheirs); err != nil {
		t.Fatal(err)
	}
	_, err = a.FinishCombine(ctx)
	if problemKind(t, err) != ProblemConflict {
		t.Fatalf("finish into the next conflict: %v", err)
	}
	if _, err := a.Resolve(ctx, []string{"b.txt"}, gitop.TakeOurs); err != nil {
		t.Fatal(err)
	}
	s, err := a.FinishCombine(ctx)
	if err != nil || s.Branch != "main" {
		t.Fatalf("finish: %+v %v", s, err)
	}
	if got := gitOut(t, l.dir, "log", "--format=%s", base+"..HEAD"); strings.TrimSpace(got) != "Change b\nAdd c" {
		t.Fatalf("after: %q", got)
	}
	if rev(gitop.RewrittenRef("main", c3)) != c3 {
		t.Fatal("the old branch was not kept")
	}

	// Once uploaded, the plan says so.
	shared(t, l)
	git(t, l.dir, "fetch", "-q", l.remote, "+refs/heads/*:refs/remotes/origin/*")
	git(t, l.dir, "config", "branch.main.remote", "origin")
	git(t, l.dir, "config", "branch.main.merge", "refs/heads/main")
	git(t, l.dir, "remote", "add", "origin", l.remote)
	if p, err = a.PlanRearrange(ctx, base); err != nil || !p.OnGitHub {
		t.Fatalf("plan after upload: %+v %v", p, err)
	}
}

// Only a branch that has a copy on GitHub can be up to date.
func TestSyncWords(t *testing.T) {
	for _, c := range []struct {
		s    gitop.Status
		want string
		on   bool
	}{
		{gitop.Status{Branch: "main", Head: "a", Upstream: "origin/main"}, "up to date, as last fetched", true},
		{gitop.Status{Branch: "main", Head: "a", Upstream: "origin/main", Ahead: 2, Behind: 1}, "2 checkpoints not uploaded, 1 checkpoint to get", true},
		{gitop.Status{Branch: "new", Head: "a"}, "not uploaded yet", false},
		{gitop.Status{Branch: "old", Head: "a", Upstream: "origin/old", Missing: true}, "not on GitHub, as last fetched", false},
	} {
		if got := Sync(&c.s); got != c.want || OnGitHub(&c.s) != c.on {
			t.Errorf("%+v: %q, on GitHub: %v", c.s, got, OnGitHub(&c.s))
		}
	}
}
