package web

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
)

// fakeWS stands in for internal/app; it records what was run.
type fakeWS struct {
	head    string // of main, as the list of branches has it
	mu      sync.Mutex
	st      gitop.Status
	saved   []string // messages
	uploads int
	gets    int
	discard [][]string
	block   chan struct{} // when set, Checkpoint waits on it
	hist    *gitop.Log    // when set, History returns it
	ctxs    []context.Context
	planErr func(paths []string) error // when set, PlanCheckpoint asks it
	saveErr error                      // when set, Checkpoint fails with it
	saveBut []error                    // the first tries of Checkpoint fail with these
	unsaved app.EditorState            // what the editor holds
	took    []string                   // conflicted files settled, and how
	backup  backupRig
	around  int      // how often the history was read for the state in words
	apart   []string // files of a chosen page that are left out
	stErr   error    // when set, Status fails with it
	getErr  error    // when set, GetLatestNow fails with it
	upErr   []error  // the first tries of Upload fail with these
	fetched error    // PlanUpload after looking at GitHub fails with it
	called  []string // the messages of combinations
	clean   bool     // Combine finds nothing to choose
	copy    string   // the copy made before a change
	held    []app.CopyFile
}

// What stands in for a combination: st.Files has the conflicts.
func (f *fakeWS) PlanCombine(ctx context.Context, from string) (*app.CombinePlan, error) {
	return &app.CombinePlan{Into: "main", From: from, Commits: []gitop.Commit{{ID: "feedfeedfeed", Subject: "Teammate's page", Author: "Rohan Iyer"}}, Unsaved: 1}, nil
}

func (f *fakeWS) Combine(ctx context.Context, p *app.CombinePlan) (*gitop.Combined, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.called = append(f.called, p.Message)
	c := &gitop.Combined{Branch: "main"}
	if f.clean {
		f.st.Ahead, f.st.Behind = 3, 0
		return c, nil
	}
	f.st.Merging, f.st.Files = "feedfeedfeed", nil
	for _, n := range []string{"StudentWeb/StudentWeb.csproj", "StudentWeb/Site.css", "logo.png", "Old.aspx"} {
		c.Conflicts = append(c.Conflicts, n)
		f.st.Files = append(f.st.Files, gitop.File{Path: n, Kind: gitop.KindConflict, Index: "U", Worktree: "U"})
	}
	return c, nil
}

func (f *fakeWS) ConflictVersions(ctx context.Context, path string) (*gitop.Conflict, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if slices.Contains(f.st.Settled, path) {
		return &gitop.Conflict{Path: path, Settled: true, HasOurs: true, HasTheirs: true, Patch: "@@ -3 +3 @@\n-mine\n+theirs\n", Edited: path == "logo.png",
			Result: []gitop.ResultLine{{Text: "<ItemGroup>"}, {From: gitop.FromOurs, Text: "\t<Content Include=\"About.aspx\" />"}, {From: gitop.FromTheirs, Text: "\t<Content Include=\"Contact.aspx\" />"}, {From: gitop.FromGap}, {From: gitop.FromNeither, Text: "by hand"}}}, nil
	}
	switch path {
	case "logo.png":
		return &gitop.Conflict{Path: path, Binary: true, HasOurs: true, HasTheirs: true}, nil
	case "Old.aspx":
		return &gitop.Conflict{Path: path, HasTheirs: true}, nil
	}
	return &gitop.Conflict{Path: path, HasOurs: true, HasTheirs: true,
		Patch: "diff --git a/1 b/2\nindex 1..2 100644\n--- a/1\n+++ b/2\n@@ -3,3 +3,3 @@ x\n <ItemGroup>\n-  <Content Include=\"About.aspx\" />\n+  <Content Include=\"Contact.aspx\" />\n </ItemGroup>\n@@ -9 +9 @@\n--- mine\n+-- theirs \x1b[31m\n"}, nil
}

func (f *fakeWS) Resolve(ctx context.Context, paths []string, take string) (*gitop.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if take == gitop.TakeEdited {
		return nil, &app.Problem{Kind: app.ProblemConflict, What: "A file still holds the conflict markers (<<<<<<<, ======= and >>>>>>>).", Safe: "Nothing was settled.", Next: "Edit it."}
	}
	f.took = append(f.took, paths[0]+":"+take)
	if !slices.Contains(f.st.Settled, paths[0]) {
		f.st.Settled = append(f.st.Settled, paths[0])
	}
	for i := range f.st.Files {
		if f.st.Files[i].Path == paths[0] {
			f.st.Files[i] = gitop.File{Path: paths[0], Kind: gitop.KindChanged, Index: "M", Worktree: "."}
		}
	}
	return &f.st, nil
}

// finished is the checkpoint that finishing a combination makes.
const finished = "fedcba9876543210fedcba9876543210fedcba98"

func (f *fakeWS) FinishCombine(ctx context.Context) (*gitop.Saved, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.st.Merging, f.st.Files, f.st.Ahead, f.st.Behind, f.st.Settled = "", nil, 2, 0, nil
	f.took = append(f.took, "finish")
	return &gitop.Saved{ID: finished, Branch: "main"}, nil
}

func (f *fakeWS) AbortCombine(ctx context.Context) (*gitop.Saved, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.st.Merging, f.st.Files, f.st.Settled = "", nil, nil
	f.took = append(f.took, "abort")
	return &gitop.Saved{ID: "0123456789abcdef0123456789abcdef01234567", Branch: "main"}, nil
}

func (f *fakeWS) Around(ctx context.Context, st *gitop.Status) (*gitop.Commit, []gitop.Commit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.around++
	var news []gitop.Commit
	if st.Behind > 0 {
		news = []gitop.Commit{{ID: "eeeeeeeeee", Subject: "Teammate's page", Author: "Rohan Iyer"}}
	}
	return &gitop.Commit{ID: "dddddddddddd", Subject: "Old work", Author: "Asha Kulkarni", When: time.Now().Unix()}, news, nil
}

func (f *fakeWS) UndoCheckpoint(ctx context.Context, id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.saved) == 0 {
		return "", &app.Problem{Kind: app.ProblemInput, What: "That checkpoint is not the newest one any more, so it stays."}
	}
	m := f.saved[len(f.saved)-1]
	f.saved = f.saved[:len(f.saved)-1]
	return m, nil
}

func (f *fakeWS) Coming(ctx context.Context, rev string) ([]gitop.Commit, error) {
	return []gitop.Commit{{ID: "eeeeeeeeee", Subject: "Teammate's page", Author: "Rohan Iyer"}}, nil
}

func (f *fakeWS) NotUploaded(ctx context.Context) ([]gitop.Commit, error) {
	var out []gitop.Commit
	if f.hist != nil {
		out = f.hist.Commits[:min(f.st.Ahead, len(f.hist.Commits))]
	}
	return out, nil
}

func (f *fakeWS) GoBack(ctx context.Context, now, to string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.took = append(f.took, "back:"+now+":"+to)
	return nil
}

func (f *fakeWS) UndoWithNew(ctx context.Context, id string) (*gitop.Commit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.HasPrefix(id, "later") {
		return nil, &app.Problem{Kind: app.ProblemInput, What: "Later checkpoints changed the same lines, so Gitbox cannot undo this one by itself.", Safe: "Nothing was changed."}
	}
	f.took = append(f.took, "new:"+id)
	return &gitop.Commit{ID: id, Subject: "Old work"}, nil
}

func (f *fakeWS) ChangedBy(ctx context.Context, id string) ([]gitop.DiffFile, bool, error) {
	if id == "first" {
		return nil, true, nil
	}
	return []gitop.DiffFile{{Path: "Register.aspx", Added: 2}, {Path: "Register.aspx.cs", Added: 1}, {Path: "Site.css", Deleted: 1}}, false, nil
}

func (f *fakeWS) CopyBefore() string { return f.copy }

func (f *fakeWS) FilesFrom(ctx context.Context, id string) ([]app.CopyFile, error) {
	if id != f.copy {
		return nil, &app.Problem{Kind: app.ProblemInput, What: "That copy is not there any more.", Safe: "Nothing was changed."}
	}
	return f.held, nil
}

func (f *fakeWS) BringFiles(ctx context.Context, id string, over, leave []string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.took = append(f.took, "bring:"+strings.Join(over, ",")+":"+strings.Join(leave, ","))
	var out []string
	for _, h := range f.held {
		if !h.Same && h.Missing == "" && !slices.Contains(leave, h.Path) {
			out = append(out, h.Path)
		}
	}
	return out, nil
}

func (f *fakeWS) Me() string { return "Asha Kulkarni" }

func (f *fakeWS) editor() *app.EditorLink {
	return &app.EditorLink{Name: "Visual Studio",
		State: func(context.Context) app.EditorState { f.mu.Lock(); defer f.mu.Unlock(); return f.unsaved },
		Save: func(context.Context) (app.EditorState, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.unsaved = app.EditorState{Name: "Visual Studio"}
			f.st.Files = append(f.st.Files, gitop.File{Path: "Default.aspx.cs", Kind: gitop.KindChanged, Index: ".", Worktree: "M"})
			return f.unsaved, nil
		}}
}

func (f *fakeWS) Status(ctx context.Context) (*gitop.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stErr != nil {
		return nil, f.stErr
	}
	s := f.st
	return &s, nil
}

func (f *fakeWS) AllChanges(ctx context.Context, paths []string) (*gitop.Diff, error) {
	return &gitop.Diff{Files: []gitop.DiffFile{{Path: "a.go", Added: 1, Deleted: 1}},
		Patch: "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -3,2 +3,2 @@ func\n keep\n-old\n+new \x1b[31mred‮\n"}, nil
}

func (f *fakeWS) PlanCheckpoint(ctx context.Context, paths []string) (*app.CheckpointPlan, error) {
	if len(paths) == 1 && paths[0] == "nope" {
		return nil, &app.Problem{Kind: app.ProblemInput, What: "nope has no changes to save.", Next: "Choose from the changed files."}
	}
	if f.planErr != nil {
		if err := f.planErr(paths); err != nil {
			return nil, err
		}
	}
	return &app.CheckpointPlan{Branch: "main", Files: f.st.Files, New: []string{"n.txt"}, Suggestion: "Update a.go", Editor: f.unsaved, Apart: f.apart}, nil
}

func (f *fakeWS) Checkpoint(ctx context.Context, p *app.CheckpointPlan, message string) (*gitop.Saved, error) {
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.saveErr != nil {
		return nil, f.saveErr
	}
	if len(f.saveBut) > 0 {
		err := f.saveBut[0]
		f.saveBut = f.saveBut[1:]
		return nil, err
	}
	f.ctxs = append(f.ctxs, ctx)
	f.saved = append(f.saved, message)
	return &gitop.Saved{ID: "0123456789abcdef0123456789abcdef01234567", Branch: "main"}, nil
}

func (f *fakeWS) PlanUpload(ctx context.Context, fetch bool) (*app.SyncPlan, error) {
	if fetch && f.fetched != nil {
		return nil, f.fetched
	}
	return &app.SyncPlan{Branch: "main", Commits: []gitop.Commit{{ID: "aaaaaaaaaaaa", Subject: "First"}, {ID: "bbbbbbbbbbbb", Subject: "Second"}}, Unsaved: 1}, nil
}

func (f *fakeWS) Upload(ctx context.Context, p *app.SyncPlan) (*gitop.Moved, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.upErr) > 0 {
		err := f.upErr[0]
		f.upErr = f.upErr[1:]
		return nil, err
	}
	f.uploads++
	return &gitop.Moved{Branch: "main", Old: "aaaa", New: "bbbbbbbbbbbb"}, nil
}

func (f *fakeWS) GetLatestNow(ctx context.Context) (*gitop.Moved, *gitop.Log, error) {
	f.mu.Lock()
	f.gets++
	err := f.getErr
	f.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	return &gitop.Moved{Branch: "main", Old: "a", New: "b"}, &gitop.Log{Commits: []gitop.Commit{{ID: "cccccccccc", Subject: "Theirs", Author: "Rohan Iyer"}}}, nil
}

func (f *fakeWS) Branches(ctx context.Context) (*gitop.Branches, error) {
	return &gitop.Branches{Branches: []gitop.Branch{{Name: "origin/main", Remote: true, Head: "feedfeedfeed"}, {Name: "feature"}, {Name: "main", Current: true, Ahead: 2, Head: f.head}}}, nil
}

func (f *fakeWS) History(ctx context.Context, rev string, limit int) (*gitop.Log, error) {
	if limit == 1 { // a checkpoint asks for the one before it
		c := gitop.Commit{ID: rev, Parents: []string{"dddddddddddd"}}
		if rev == finished {
			c.Parents = append(c.Parents, "feedfeedfeed")
		}
		return &gitop.Log{Commits: []gitop.Commit{c}}, nil
	}
	if f.hist != nil {
		return f.hist, nil
	}
	return &gitop.Log{Commits: []gitop.Commit{{ID: "dddddddddddd", Subject: "Old work", Author: "A"}}, More: true}, nil
}

func (f *fakeWS) PlanDiscard(ctx context.Context, paths []string) (*app.DiscardPlan, error) {
	return &app.DiscardPlan{Files: []gitop.File{{Path: "a.go", Kind: gitop.KindChanged, Index: ".", Worktree: "M"}}, Untouched: 2}, nil
}

func (f *fakeWS) Discard(ctx context.Context, p *app.DiscardPlan) (*gitop.Status, error) {
	f.mu.Lock()
	f.discard = append(f.discard, []string{p.Files[0].Path})
	f.mu.Unlock()
	return &gitop.Status{}, nil
}

type fakeRecovery struct {
	discarded, restored []string
}

func (r *fakeRecovery) State() (*uiview.RecoveryState, error) {
	return &uiview.RecoveryState{Snapshots: []uiview.Snapshot{{ID: "20270105-abc", Why: uiview.WhyInterrupted, Summary: "3 files", Usable: true}},
		Interrupted: []string{"A session ended without finishing."}}, nil
}
func (r *fakeRecovery) Details(id string) ([]string, error) {
	return []string{"a.go", "b\x1b[2Jc"}, nil
}
func (r *fakeRecovery) Restore(id string) (string, error) {
	r.restored = append(r.restored, id)
	return "/tmp/restored-" + id, nil
}
func (r *fakeRecovery) Discard(id string) error {
	r.discarded = append(r.discarded, id)
	return nil
}

type apiRig struct {
	t      *testing.T
	api    *API
	ws     *fakeWS
	rec    *fakeRecovery
	cancel context.CancelFunc
	ended  chan struct{}
	saved  []string
}

func newAPIRig(t *testing.T, mod func(*Options)) *apiRig {
	t.Helper()
	ws := &fakeWS{st: gitop.Status{Branch: "main", Head: "abc", Upstream: "origin/main", Ahead: 2, Files: []gitop.File{
		{Path: "a.go", Kind: gitop.KindChanged, Index: ".", Worktree: "M"},
		{Path: "dir/new.txt", Kind: gitop.KindUntracked, Index: "?", Worktree: "?"},
		{Path: "b.go", Orig: "old.go", Kind: gitop.KindRenamed, Index: "R", Worktree: "."},
	}}}
	r := &apiRig{t: t, ws: ws, rec: &fakeRecovery{}, ended: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	t.Cleanup(cancel)
	o := Options{Repo: "octo/hello", Version: "gitbox test", Level: "beginner", LevelChosen: true,
		SaveLevel: func(l string) error { r.saved = append(r.saved, l); return nil },
		Explain:   true, Sandbox: "bwrap, strict profile", App: ws, Recovery: r.rec,
		EditCommand: "gitbox edit --config '/home/n/my config.json' octo/hello",
		Contract:    &uiview.Contract{Backend: "bwrap", Profile: "strict", Rows: []uiview.ContractRow{{What: "own network", Enforced: true}, {What: "memory limit", Enforced: false}}, Limits: []string{"2 GiB memory"}},
		Diagnose:    func() ([]string, error) { return []string{"[ok  ] user namespaces"}, nil },
		Activity: func(limit int) ([]activity.Entry, int, error) {
			return []activity.Entry{{Op: "upload", Summary: "Uploaded main", Where: activity.GitHub, Reversible: "no"},
				{Op: "save", Summary: "Saved a checkpoint", Where: activity.Local, Reversible: "yes"}}, 1, nil
		},
		End: func() { close(r.ended) },
	}
	if mod != nil {
		mod(&o)
	}
	r.api = NewAPI(ctx, o)
	return r
}

func (r *apiRig) call(method, path string, body any) (int, map[string]any) {
	r.t.Helper()
	var req *http.Request
	if body != nil {
		b, _ := json.Marshal(body)
		req = httptest.NewRequest(method, path, strings.NewReader(string(b)))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	w := httptest.NewRecorder()
	r.api.ServeHTTP(w, req)
	var out map[string]any
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			r.t.Fatalf("%s %s: not JSON: %q", method, path, w.Body.String())
		}
	}
	return w.Code, out
}

func text(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestAPIStateAndLabels(t *testing.T) {
	r := newAPIRig(t, nil)
	code, st := r.call("GET", "/api/state", nil)
	if code != 200 || st["repo"] != "octo/hello" || st["level"] != "beginner" || st["levelChosen"] != true {
		t.Fatalf("%d %v", code, st)
	}
	labels := st["labels"].(map[string]any)
	if l := labels["save"].(map[string]any); l["label"] != "Save checkpoint" || l["command"] != nil || l["explain"] == nil {
		t.Errorf("beginner save: %v", l)
	}
	if !strings.Contains(text(st["contract"]), "memory limit") || len(st["levels"].([]any)) != 3 {
		t.Errorf("%v", st)
	}
	// The level changes the words only, and is saved.
	if code, _ := r.call("POST", "/api/level", map[string]string{"level": "expert"}); code != 200 || len(r.saved) != 1 || r.saved[0] != "expert" {
		t.Fatalf("level: %d %v", code, r.saved)
	}
	_, st = r.call("GET", "/api/state", nil)
	if l := st["labels"].(map[string]any)["save"].(map[string]any); l["label"] != "Commit" || l["command"] != "git commit" {
		t.Errorf("expert save: %v", l)
	}
	if l := st["labels"].(map[string]any)["get"].(map[string]any); l["label"] != "Pull" {
		t.Errorf("expert get: %v", l)
	}
	if code, _ := r.call("POST", "/api/level", map[string]string{"level": "root"}); code != 400 {
		t.Errorf("a made-up level: %d", code)
	}
	// Explanations off: only warnings stay (D-062).
	r = newAPIRig(t, func(o *Options) { o.Explain = false })
	_, st = r.call("GET", "/api/state", nil)
	ls := st["labels"].(map[string]any)
	if ls["save"].(map[string]any)["explain"] != nil || ls["discard"].(map[string]any)["explain"] == nil {
		t.Errorf("explanations off: %v", ls)
	}
}

// The page shows the command that opens each file in an editor, never
// one it had to change to show, and none for a deleted file (D-070).
func TestAPIEditCommands(t *testing.T) {
	r := newAPIRig(t, nil)
	r.ws.st.Files = append(r.ws.st.Files,
		gitop.File{Path: "it's here.txt", Kind: gitop.KindChanged, Index: ".", Worktree: "M"},
		gitop.File{Path: "-dash.go", Kind: gitop.KindConflict, Index: "U", Worktree: "U"},
		gitop.File{Path: "gone.txt", Kind: gitop.KindChanged, Index: ".", Worktree: "D"},
		gitop.File{Path: "bell\x07.txt", Kind: gitop.KindChanged, Index: ".", Worktree: "M"})
	_, st := r.call("GET", "/api/status", nil)
	cmd := "gitbox edit --config '/home/n/my config.json' octo/hello -- "
	want := []string{cmd + "a.go", cmd + "dir/new.txt", cmd + "b.go", cmd + `'it'\''s here.txt'`, cmd + "-dash.go", "", ""}
	files := st["files"].([]any)
	if len(files) != len(want) {
		t.Fatalf("%d files", len(files))
	}
	for i, f := range files {
		got, _ := f.(map[string]any)["edit"].(string)
		if got != want[i] {
			t.Errorf("file %d: edit %q, want %q", i, got, want[i])
		}
	}
	_, state := r.call("GET", "/api/state", nil)
	if state["edit"] != "gitbox edit --config '/home/n/my config.json' octo/hello" {
		t.Errorf("state edit %q", state["edit"])
	}
	for _, c := range []string{"gitbox edit octo/hello\n--x", strings.Repeat("x", 2001)} {
		if got := editCommand(c); got != "" {
			t.Errorf("editCommand(%q) = %q", c, got)
		}
	}
}

func TestAPIStatusAndDiffAreSafeText(t *testing.T) {
	r := newAPIRig(t, nil)
	r.ws.st.Files[0].Path = "a\x1b]0;owned\x07.go"
	code, st := r.call("GET", "/api/status", nil)
	if code != 200 || st["sync"] != "2 checkpoints not uploaded" {
		t.Fatalf("%d %v", code, st)
	}
	files := st["files"].([]any)
	codes := ""
	for _, f := range files {
		codes += f.(map[string]any)["code"].(string)
	}
	if codes != "M?R" {
		t.Errorf("codes %q", codes)
	}
	if strings.ContainsAny(text(st), "\x1b\x07") {
		t.Errorf("control characters reached the page: %v", st)
	}
	code, d := r.call("GET", "/api/diff?path=a.go", nil)
	if code != 200 {
		t.Fatal(code, d)
	}
	ls := d["lines"].([]any)
	kinds := ""
	for _, l := range ls {
		kinds += l.(map[string]any)["kind"].(string)[:1]
	}
	if kinds != "fffhcda" { // file ×3, hunk, ctx, del, add
		t.Errorf("kinds %q", kinds)
	}
	add := ls[6].(map[string]any)
	if add["new"].(float64) != 4 || strings.ContainsAny(add["text"].(string), "\x1b‮") {
		t.Errorf("added line %v", add)
	}
	if del := ls[5].(map[string]any); del["old"].(float64) != 4 {
		t.Errorf("deleted line %v", del)
	}
}

func TestAPISaveReviewThenRun(t *testing.T) {
	r := newAPIRig(t, nil)
	code, rv := r.call("POST", "/api/plan", map[string]any{"op": "save"})
	if code != 200 || rv["yes"] != "Save checkpoint" || rv["input"] != "Update a.go" || rv["id"] == "" {
		t.Fatalf("%d %v", code, rv)
	}
	s := text(rv["lines"])
	for _, want := range []string{"It will save 3 files, on branch main:", "old.go → b.go", "1 new file Git does not track yet will be added."} {
		if !strings.Contains(s, want) {
			t.Errorf("review lacks %q: %s", want, s)
		}
	}
	if len(r.ws.saved) != 0 {
		t.Fatal("a review saved something")
	}
	// An empty message is refused, and the review stays for the next
	// try with a message.
	if code, out := r.call("POST", "/api/run", map[string]string{"id": rv["id"].(string), "text": "  "}); code != 400 || !strings.Contains(text(out), "needs a message") {
		t.Errorf("empty message: %d %v", code, out)
	}
	code, out := r.call("POST", "/api/run", map[string]string{"id": rv["id"].(string), "text": "Fix the parser"})
	if code != 200 || !strings.Contains(text(out), "Saved “Fix the parser” as 01234567") || len(r.ws.saved) != 1 || r.ws.saved[0] != "Fix the parser" {
		t.Fatalf("%d %v %v", code, out, r.ws.saved)
	}
	// A review runs once.
	if code, out := r.call("POST", "/api/run", map[string]string{"id": rv["id"].(string), "text": "again"}); code != 409 || !strings.Contains(text(out), "no longer current") {
		t.Errorf("replay: %d %v", code, out)
	}
	// A problem from app is the user's to act on, in its words.
	code, out = r.call("POST", "/api/plan", map[string]any{"op": "save", "paths": []string{"nope"}})
	if code != 409 || !strings.Contains(text(out), "nope has no changes to save.") || !strings.Contains(text(out), "Choose from the changed files.") {
		t.Errorf("problem: %d %v", code, out)
	}
	if code, _ := r.call("POST", "/api/plan", map[string]any{"op": "reset"}); code != 400 {
		t.Errorf("an operation the web does not offer: %d", code)
	}
}

// Every refusal names the step that leads on (UX-12), and a review that
// only lacks a sign-in can be carried out after it, once.
func TestAPIRefusalsLeadOn(t *testing.T) {
	for _, c := range []struct {
		p           app.Problem
		do          string
		unconnected string // where nobody can sign in from the page
		stands      bool
	}{
		{app.Problem{Kind: app.ProblemNoIdentity}, "connect", "again", true},
		{app.Problem{Kind: app.ProblemSignIn}, "connect", "again", true},
		{app.Problem{Kind: app.ProblemEditor}, "editor", "editor", false},
		{app.Problem{Kind: app.ProblemEditor, Step: app.StepAgain}, "again", "again", false},
		{app.Problem{Kind: app.ProblemNetwork}, "again", "again", false},
		{app.Problem{Kind: app.ProblemInUse}, "again", "again", false},
		{app.Problem{Kind: app.ProblemChanged}, "again", "again", false},
		{app.Problem{Kind: app.ProblemGit}, "again", "again", false},
		{app.Problem{Kind: app.ProblemBehind}, "get", "get", false},
		{app.Problem{Kind: app.ProblemDiverged}, "combine", "combine", false},
		{app.Problem{Kind: app.ProblemConflict}, "settle", "settle", false},
		{app.Problem{Kind: app.ProblemLocalChanges}, "save", "save", false},
		{app.Problem{Kind: app.ProblemInput, Step: app.StepUpload}, "upload", "upload", false},
		{app.Problem{Kind: app.ProblemInput}, "", "", false},
	} {
		for _, can := range []bool{true, false} {
			r := newAPIRig(t, func(o *Options) {
				o.Backup = &app.BackupLink{State: func() app.BackupState { return app.BackupState{CanSign: can} }}
			})
			c.p.What = "It was refused."
			r.ws.saveBut = []error{&c.p}
			_, rv := r.call("POST", "/api/plan", map[string]any{"op": "save"})
			yes := map[string]any{"id": rv["id"], "text": "Registration page"}
			code, out := r.call("POST", "/api/run", yes)
			p, _ := out["problem"].(map[string]any)
			want := c.do
			if !can {
				want = c.unconnected
			}
			if do, _ := p["do"].(string); code != 409 || do != want || (p["stands"] == true) != c.stands {
				t.Errorf("%+v, can sign in %v: %d %v", c.p, can, code, out)
			}
			code, _ = r.call("POST", "/api/run", yes)
			if again := code == 200; again != c.stands || again != (len(r.ws.saved) == 1) {
				t.Errorf("%+v: the same review again: %d, saved %q", c.p, code, r.ws.saved)
			}
			if code, _ = r.call("POST", "/api/run", yes); code != 409 {
				t.Errorf("%+v: a review was used twice: %d", c.p, code)
			}
		}
	}
}

func TestAPIReviewsExpire(t *testing.T) {
	now := time.Date(2027, 1, 5, 10, 0, 0, 0, time.UTC)
	r := newAPIRig(t, func(o *Options) { o.Now = func() time.Time { return now } })
	_, rv := r.call("POST", "/api/plan", map[string]any{"op": "upload"})
	now = now.Add(planTTL + time.Second)
	if code, _ := r.call("POST", "/api/run", map[string]string{"id": rv["id"].(string)}); code != 409 || r.ws.uploads != 0 {
		t.Errorf("an old review ran: %d %d", code, r.ws.uploads)
	}
}

func TestAPIUploadGetDiscard(t *testing.T) {
	r := newAPIRig(t, func(o *Options) { o.Level = "advanced" })
	_, rv := r.call("POST", "/api/plan", map[string]any{"op": "upload"})
	if rv["yes"] != "Push 2 checkpoints" || rv["network"] != true || !strings.Contains(text(rv["lines"]), "1 changed file not in a checkpoint will stay on this computer.") {
		t.Fatalf("%v", rv)
	}
	if code, out := r.call("POST", "/api/run", map[string]string{"id": rv["id"].(string)}); code != 200 || r.ws.uploads != 1 || !strings.Contains(text(out), "GitHub now has main at bbbbbbbb") {
		t.Fatalf("%d %v", code, out)
	}
	_, rv = r.call("POST", "/api/plan", map[string]any{"op": "get"})
	if r.ws.gets != 0 {
		t.Fatal("reviewing got the latest")
	}
	if code, out := r.call("POST", "/api/run", map[string]string{"id": rv["id"].(string)}); code != 200 || !strings.Contains(text(out), "Got 1 checkpoint from Rohan Iyer") {
		t.Fatalf("%d %v", code, out)
	}
	_, rv = r.call("POST", "/api/plan", map[string]any{"op": "discard", "paths": []string{"a.go"}})
	if rv["danger"] != true || !strings.Contains(text(rv["lines"]), "2 new files Git does not track are left alone") {
		t.Fatalf("%v", rv)
	}
	if code, _ := r.call("POST", "/api/run", map[string]string{"id": rv["id"].(string)}); code != 200 || len(r.ws.discard) != 1 {
		t.Fatal(code)
	}
}

// A line that was "-- x", as in SQL, is no file's name; and that every
// line ends as Windows ends lines is not said on each of them.
func TestSplitPatch(t *testing.T) {
	kinds := func(patch string) string {
		ls, _ := splitPatch(patch)
		out := ""
		for _, l := range ls {
			out += l.Kind[:1]
		}
		return out
	}
	head := "diff --git a/x.sql b/x.sql\n--- a/x.sql\n+++ b/x.sql\n"
	if got := kinds(head + "@@ -1,2 +1,2 @@\n-- old\n+++ new\n x\n@@ -9 +9 @@\n--- last\n+-- lost\n"); got != "fffhdachda" {
		t.Errorf("comment lines: %q", got)
	}
	ls, _ := splitPatch(head + "@@ -4,2 +7,2 @@\n a\r\n-b\r\n+c\r\n")
	if l := ls[len(ls)-1]; l.Text != "+c" || l.New != 8 || ls[4].Old != 4 || ls[4].New != 7 {
		t.Errorf("all CRLF: %+v", ls)
	}
	ls, _ = splitPatch(head + "@@ -1 +1 @@\n-b\r\n+b\n")
	if l := ls[len(ls)-2]; l.Text != `-b\x0d` {
		t.Errorf("only the line ending changed: %+v", ls)
	}
}

// One of something is not "are".
// Before the end the page hears what would stay on this PC, and is asked
// nothing when GitHub has it all (UX-09).
func TestAPIEndAsks(t *testing.T) {
	for _, c := range []struct {
		name  string
		e     Ending
		ask   bool
		files bool
	}{
		{"all on GitHub", Ending{Safe: true, Words: []string{"GitHub has all your work."}}, false, false},
		{"nobody signed in", Ending{Words: []string{"NOT on GitHub: 3 files."}, Connect: true}, true, true},
		{"no backup", Ending{Words: []string{"NOT on GitHub: 3 files.", "The backup did not work: Gitbox cannot reach GitHub."}, Again: true}, true, true},
		{"a database", Ending{Safe: true, Words: []string{"GitHub has all your work.", "Only on this PC: App_Data/School.mdf."}}, true, false},
	} {
		c.e.Title = "A title"
		r := newAPIRig(t, func(o *Options) { o.Before = func(context.Context) Ending { return c.e } })
		code, out := r.call("POST", "/api/end", map[string]any{"confirm": false})
		if code != 200 || out["ask"] != c.ask || out["connect"] != c.e.Connect || out["again"] != c.e.Again || out["title"] != "A title" {
			t.Errorf("%s: %d %v", c.name, code, out)
		}
		if got := strings.Contains(text(out), "dir/new.txt"); got != c.files || !strings.Contains(text(out), c.e.Words[len(c.e.Words)-1]) {
			t.Errorf("%s: %v", c.name, out)
		}
		select {
		case <-r.ended:
			t.Errorf("%s: asking ended the session", c.name)
		default:
		}
	}
}

func TestAPIEndNamesOne(t *testing.T) {
	r := newAPIRig(t, func(o *Options) { o.Trusted = &uiview.Trusted{Managed: true} })
	r.ws.st.Files, r.ws.st.Ahead = nil, 1
	if _, out := r.call("POST", "/api/end", map[string]bool{"confirm": false}); !strings.Contains(text(out), "1 checkpoint on main is not uploaded.") || !strings.Contains(text(out), "It stays in the project's folder on this computer, and Gitbox makes a last recovery copy of it.") {
		t.Errorf("a checkpoint: %s", text(out))
	}
	r.ws.st.Files, r.ws.st.Ahead = []gitop.File{{Path: "a.go", Kind: gitop.KindChanged, Index: ".", Worktree: "M"}}, 0
	if _, out := r.call("POST", "/api/end", map[string]bool{"confirm": false}); !strings.Contains(text(out), "1 file has changes not in a checkpoint:") {
		t.Errorf("a file: %s", text(out))
	}
}

// Combining on the page is for Managed Mode; elsewhere nothing changes.
func TestAPICombineElsewhere(t *testing.T) {
	r := newAPIRig(t, nil)
	r.ws.st.Merging = "feedfeedfeed"
	if _, st := r.call("GET", "/api/status", nil); st["combining"] != nil || !strings.Contains(text(st["middle"]), "Stopped part-way through combining another branch") {
		t.Errorf("status: %v", st)
	}
	if _, st := r.call("GET", "/api/state", nil); st["combines"] != false {
		t.Errorf("state: %v", st["combines"])
	}
	for _, op := range []string{"combine", "abort"} {
		if code, _ := r.call("POST", "/api/plan", map[string]any{"op": op}); code != 400 {
			t.Errorf("%s: %d", op, code)
		}
	}
	for _, c := range []struct{ method, path string }{{"GET", "conflict?path=a.go"}, {"POST", "settle"}, {"POST", "finish"}} {
		var body any
		if c.method == "POST" {
			body = map[string]string{}
		}
		if code, _ := r.call(c.method, "/api/"+c.path, body); code != 404 && code != 400 {
			t.Errorf("%s: %d", c.path, code)
		}
	}
	if len(r.ws.took) != 0 {
		t.Errorf("done: %v", r.ws.took)
	}
}

func TestAPIOneOperationAtATime(t *testing.T) {
	r := newAPIRig(t, nil)
	r.ws.block = make(chan struct{})
	_, rv := r.call("POST", "/api/plan", map[string]any{"op": "save"})
	done := make(chan int)
	go func() {
		code, _ := r.call("POST", "/api/run", map[string]string{"id": rv["id"].(string), "text": "slow"})
		done <- code
	}()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		r.api.mu.Lock()
		busy := r.api.busy
		r.api.mu.Unlock()
		if busy != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never busy")
		}
	}
	code, out := r.call("POST", "/api/plan", map[string]any{"op": "upload"})
	if code != 409 || !strings.Contains(text(out), "Another operation is still running: save a checkpoint.") {
		t.Errorf("second operation: %d %v", code, out)
	}
	if _, st := r.call("GET", "/api/state", nil); st["busy"] != "save a checkpoint" {
		t.Errorf("state busy %v", st["busy"])
	}
	close(r.ws.block)
	if c := <-done; c != 200 {
		t.Fatal(c)
	}
	// The operation ran on the interface's context, not the request's.
	if r.ws.ctxs[0] != r.api.ctx {
		t.Error("the operation was tied to the request")
	}
}

func TestAPIBehindThePreflightGate(t *testing.T) {
	r := newAPIRig(t, func(o *Options) { o.App = nil; o.Blocked = []string{"bubblewrap is not installed", "x\x1b[2J"} })
	_, st := r.call("GET", "/api/state", nil)
	if b := text(st["blocked"]); !strings.Contains(b, "bubblewrap is not installed") || strings.Contains(b, "\x1b") {
		t.Errorf("blocked %s", b)
	}
	for _, p := range []string{"/api/status", "/api/diff", "/api/history", "/api/branches"} {
		if code, out := r.call("GET", p, nil); code != 409 || !strings.Contains(text(out), "preflight") {
			t.Errorf("%s: %d %v", p, code, out)
		}
	}
	if code, _ := r.call("POST", "/api/plan", map[string]any{"op": "save"}); code != 409 {
		t.Errorf("plan behind the gate: %d", code)
	}
	// The host check can run again from behind the gate.
	if code, out := r.call("POST", "/api/diagnose", map[string]any{}); code != 200 || !strings.Contains(text(out), "user namespaces") {
		t.Errorf("diagnose: %d %v", code, out)
	}
}

func TestAPIMethodsAndBodies(t *testing.T) {
	r := newAPIRig(t, nil)
	if code, _ := r.call("GET", "/api/plan", nil); code != 405 {
		t.Errorf("GET a change: %d", code)
	}
	if code, _ := r.call("POST", "/api/status", map[string]any{}); code != 405 {
		t.Errorf("POST a read: %d", code)
	}
	if code, _ := r.call("GET", "/api/nothing", nil); code != 404 {
		t.Errorf("unknown: %d", code)
	}
	// Only JSON, with known fields.
	req := httptest.NewRequest("POST", "/api/plan", strings.NewReader("op=save"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	r.api.ServeHTTP(w, req)
	if w.Code != 415 {
		t.Errorf("form body: %d", w.Code)
	}
	if code, _ := r.call("POST", "/api/plan", map[string]any{"op": "save", "force": true}); code != 400 {
		t.Errorf("unknown field: %d", code)
	}
	big := strings.Repeat("a", 70<<10)
	if code, _ := r.call("POST", "/api/plan", map[string]any{"op": "save", "paths": []string{big}}); code != 400 {
		t.Errorf("a huge body: %d", code)
	}
}

func TestAPIRecovery(t *testing.T) {
	r := newAPIRig(t, nil)
	_, st := r.call("GET", "/api/recovery", nil)
	if st["outstanding"].(float64) != 2 {
		t.Errorf("%v", st)
	}
	if _, d := r.call("GET", "/api/recovery/details?id=20270105-abc", nil); strings.Contains(text(d), "\x1b") {
		t.Errorf("details not cleaned: %v", d)
	}
	if code, out := r.call("POST", "/api/recovery/restore", map[string]string{"id": "20270105-abc"}); code != 200 || !strings.Contains(text(out), "/tmp/restored-20270105-abc") {
		t.Errorf("restore: %d %v", code, out)
	}
	if code, _ := r.call("POST", "/api/recovery/discard", map[string]string{"id": "20270105-abc", "typed": "20270105"}); code != 400 || len(r.rec.discarded) != 0 {
		t.Errorf("discard without the id typed: %d %v", code, r.rec.discarded)
	}
	if code, _ := r.call("POST", "/api/recovery/discard", map[string]string{"id": "20270105-abc", "typed": "20270105-abc"}); code != 200 || len(r.rec.discarded) != 1 {
		t.Errorf("discard: %d %v", code, r.rec.discarded)
	}
}

func TestAPIActivityAndBranches(t *testing.T) {
	r := newAPIRig(t, nil)
	_, a := r.call("GET", "/api/history", nil)
	es := a["events"].([]any)
	if len(es) != 3 || !strings.Contains(text(es[1]), `"remote":true`) || !strings.Contains(text(es[2]), `"remote":false`) || a["unreadable"].(float64) != 1 {
		t.Errorf("%v", a)
	}
	_, b := r.call("GET", "/api/branches", nil)
	bs := b["branches"].([]any)
	if bs[0].(map[string]any)["name"] != "main" || bs[2].(map[string]any)["name"] != "origin/main" {
		t.Errorf("order: %v", bs)
	}
}

func TestAPIEnd(t *testing.T) {
	r := newAPIRig(t, nil)
	code, out := r.call("POST", "/api/end", map[string]bool{"confirm": false})
	s := text(out)
	if code != 200 || !strings.Contains(s, "3 files have changes not in a checkpoint:") || !strings.Contains(s, "2 checkpoints on main are not uploaded.") {
		t.Fatalf("%d %s", code, s)
	}
	select {
	case <-r.ended:
		t.Fatal("asking what is unsaved ended the interface")
	default:
	}
	code, out = r.call("POST", "/api/end", map[string]bool{"confirm": true})
	if code != 200 || !strings.Contains(text(out), "PENDING") {
		t.Fatalf("%d %v", code, out)
	}
	select {
	case <-r.ended:
	case <-time.After(2 * time.Second):
		t.Fatal("End was not called")
	}
	if code, out := r.call("POST", "/api/plan", map[string]any{"op": "save"}); code != 409 || !strings.Contains(text(out), "stopping") {
		t.Errorf("an operation after the end: %d %v", code, out)
	}
}

// The event stream carries sign-in codes, teardowns and notes as they
// happen, as cleaned text, and closes with the session.
func TestAPIEvents(t *testing.T) {
	r := newAPIRig(t, nil)
	srv := httptest.NewServer(r.api)
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal(resp.Header)
	}
	br := bufio.NewReader(resp.Body)
	if l, _ := br.ReadString('\n'); !strings.HasPrefix(l, ": gitbox") {
		t.Fatalf("%q", l)
	}
	br.ReadString('\n')
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		r.api.mu.Lock()
		n := len(r.api.subs)
		r.api.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no subscriber")
		}
	}
	r.api.ShowSignIn(&SignInCode{URI: "https://github.com/login/device", Code: "ABCD-1234\x1b[2J", Expires: time.Unix(0, 0)})
	r.api.Teardown(uiview.Teardown{What: "status\x07", Steps: []uiview.TeardownStep{{Name: "remove runtime directory", State: "done"}}, Destroyed: false})
	r.api.Note("gitbox: hello \x1b]0;x\x07")
	var got []string
	for len(got) < 3 {
		l, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(l, "data: ") || strings.HasPrefix(l, "event: ") {
			got = append(got, strings.TrimSpace(l))
			if strings.HasPrefix(l, "event: ") {
				d, _ := br.ReadString('\n')
				got[len(got)-1] += " " + strings.TrimSpace(d)
			}
		}
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{"event: signin data: {\"uri\":\"https://github.com/login/device\"", "event: teardown", "event: note"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in\n%s", want, all)
		}
	}
	if strings.Contains(all, `\u001b`) || strings.Contains(all, `\u0007`) {
		t.Errorf("control characters in events:\n%s", all)
	}
	if _, st := r.call("GET", "/api/state", nil); st["broken"].(float64) != 1 || st["signIn"] == nil {
		t.Errorf("state after events: %v", st)
	}
	// Ending is the stream's last word: it closes after it, so the server
	// can stop without cutting the page off mid-answer.
	if code, _ := r.call("POST", "/api/end", map[string]bool{"confirm": true}); code != http.StatusOK {
		t.Fatalf("end: %d", code)
	}
	done := make(chan string, 1)
	go func() {
		var seen []string
		for {
			l, err := br.ReadString('\n')
			if err != nil {
				done <- strings.Join(seen, "")
				return
			}
			seen = append(seen, l)
		}
	}()
	select {
	case rest := <-done:
		if !strings.Contains(rest, "event: ending") {
			t.Errorf("the stream closed without the ending: %q", rest)
		}
	case <-time.After(3 * time.Second):
		t.Error("the stream stayed open after the ending")
	}
	cancel()
	r.cancel()
}

// Through the server: the stream ends when the session idles out, even
// while it stays open (an open stream is not use).
func TestEventsEndWithTheSession(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	api := NewAPI(ctx, Options{Repo: "octo/hello"})
	dir := t.TempDir()
	s, err := Listen(Config{RuntimeDir: dir, API: api, Idle: 400 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	defer s.Close()
	base := "http://" + s.host
	b, _ := readFile(s.LaunchPath())
	tok := tokenRE.FindStringSubmatch(b)[1]
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := cl.PostForm(base+"/auth", map[string][]string{"t": {tok}})
	if err != nil || res.StatusCode != 200 {
		t.Fatal(res, err)
	}
	cookie := res.Cookies()[0]
	req, _ := http.NewRequest("GET", base+"/api/events", nil)
	req.AddCookie(cookie)
	resp, err := cl.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatal(resp, err)
	}
	ended := make(chan error, 1)
	go func() {
		_, err := bufio.NewReader(resp.Body).ReadString(0)
		ended <- err
	}()
	select {
	case err := <-ended:
		if err == nil {
			t.Fatal("read a NUL")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream outlived the session")
	}
	req, _ = http.NewRequest("GET", base+"/api/state", nil)
	req.AddCookie(cookie)
	if res, _ := cl.Do(req); res.StatusCode != 401 {
		t.Errorf("the idle session still works: %d", res.StatusCode)
	}
}

func readFile(p string) (string, error) {
	b, err := os.ReadFile(p)
	return string(b), err
}

// TestAPIWatchTellsOfChanges: in Trusted Mode the page is told when the
// repository's state changes, once per change, and nothing when it does
// not; watching ends with the API's context.
func TestAPIWatchTellsOfChanges(t *testing.T) {
	var mu sync.Mutex
	state := "one"
	r := newAPIRig(t, func(o *Options) {
		o.WatchEvery = 10 * time.Millisecond
		o.Watch = func() (string, error) {
			mu.Lock()
			defer mu.Unlock()
			return state, nil
		}
	})
	ch := make(chan event, 16)
	r.api.mu.Lock()
	r.api.subs[ch] = true
	r.api.mu.Unlock()
	quiet := func() {
		t.Helper()
		select {
		case e := <-ch:
			t.Fatalf("an event with nothing changed: %+v", e)
		case <-time.After(100 * time.Millisecond):
		}
	}
	select { // the first look tells the page to read the status once
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("the first look did not tell the page")
	}
	quiet()
	mu.Lock()
	state = "two"
	mu.Unlock()
	select {
	case e := <-ch:
		if e.kind != "changed" {
			t.Fatalf("event %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the change was not told")
	}
	quiet()
	r.cancel()
	done := make(chan struct{})
	go func() { r.api.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("watching did not end with the context")
	}
}
