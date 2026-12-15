package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

type memRecorder struct {
	got []activity.Entry
	err error
}

func (m *memRecorder) Add(e activity.Entry) error {
	if m.err != nil {
		return m.err
	}
	if err := e.Check(); err != nil {
		return err
	}
	m.got = append(m.got, e)
	return nil
}

const (
	idA = "1111111111111111111111111111111111111111"
	idB = "2222222222222222222222222222222222222222"
)

// Every change Gitbox can make is described with a catalogue operation,
// a valid entry, and an honest reversibility: anything that reached
// GitHub is never called reversible.
func TestEntryForEveryChange(t *testing.T) {
	moved := &gitop.Result{Moved: &gitop.Moved{Branch: "main", Old: idA, New: idB}}
	combined := &gitop.Result{Combined: &gitop.Combined{Branch: "main", Old: idA, New: idB}}
	stopped := &gitop.Result{Combined: &gitop.Combined{Branch: "main", Old: idA, Conflicts: []string{"a.txt", "b.txt"}}}
	saved := &gitop.Result{Commit: &gitop.Saved{Branch: "main", ID: idB}}
	status := &gitop.Result{Status: &gitop.Status{Branch: "main"}}
	cases := []struct {
		req        gitop.Request
		r          *gitop.Result
		op, rev    string
		where      string
		stopped    bool
		mentionsIn string
	}{
		{gitop.Request{Op: gitop.OpCommit, Paths: []string{"a.txt"}}, saved, "save", activity.Reversible, activity.Local, false, "revert"},
		{gitop.Request{Op: gitop.OpSwitch, Branch: "main"}, moved, "switch", activity.Reversible, activity.Local, false, "Switch back"},
		{gitop.Request{Op: gitop.OpSwitch, Branch: "main", Create: true}, moved, "new-branch", activity.Reversible, activity.Local, false, "Switch back"},
		{gitop.Request{Op: gitop.OpDeleteBranch, Branch: "idea"}, &gitop.Result{Moved: &gitop.Moved{Branch: "idea", Old: idA}}, "delete-branch", activity.Reversible, activity.Local, false, "new-branch idea --from 111111111111"},
		{gitop.Request{Op: gitop.OpMerge, Rev: "idea"}, combined, "combine", activity.Reversible, activity.Local, false, "reset to 111111111111"},
		{gitop.Request{Op: gitop.OpMerge, Rev: "idea"}, stopped, "combine", activity.Reversible, activity.Local, true, "abort"},
		{gitop.Request{Op: gitop.OpResolve, Paths: []string{"a.txt"}, Take: gitop.TakeOurs}, status, "resolve", activity.Partly, activity.Local, false, "snapshot"},
		{gitop.Request{Op: gitop.OpFinish}, saved, "finish", activity.Reversible, activity.Local, false, "reset"},
		{gitop.Request{Op: gitop.OpAbort}, saved, "abort", activity.Partly, activity.Local, false, "snapshot"},
		{gitop.Request{Op: gitop.OpDiscard}, status, "discard", activity.Partly, activity.Local, false, "gitbox recover"},
		{gitop.Request{Op: gitop.OpRevert, Rev: idA}, combined, "revert", activity.Reversible, activity.Local, false, "Revert the new checkpoint"},
		{gitop.Request{Op: gitop.OpReset, Rev: idA, Mode: gitop.ResetSoft}, moved, "reset", activity.Reversible, activity.Local, false, "reset 111111111111"},
		{gitop.Request{Op: gitop.OpReset, Rev: idA, Mode: gitop.ResetHard}, moved, "reset", activity.Partly, activity.Local, false, "recovery snapshot"},
		{gitop.Request{Op: gitop.OpAmend}, moved, "amend", activity.Reversible, activity.Local, false, "reset 111111111111"},
		{gitop.Request{Op: gitop.OpCopy, Rev: idA}, combined, "copy", activity.Reversible, activity.Local, false, "reset"},
		{gitop.Request{Op: gitop.OpRebase, Rev: idA}, combined, "rearrange", activity.Reversible, activity.Local, false, "--hard"},
		{gitop.Request{Op: gitop.OpRebase, Rev: idA}, stopped, "rearrange", activity.Reversible, activity.Local, true, "abort"},
		{gitop.Request{Op: gitop.OpPull, Branch: "main"}, moved, "get", activity.Reversible, activity.Local, false, "reset 111111111111"},
		{gitop.Request{Op: gitop.OpPush, Branch: "main"}, moved, "upload", activity.No, activity.GitHub, false, "Others may already have it"},
		{gitop.Request{Op: gitop.OpPush, Branch: "main", Lease: idA}, moved, "replace", activity.No, activity.GitHub, false, "old version"},
		{gitop.Request{Op: gitop.OpForgetKept}, &gitop.Result{Kept: &gitop.Kept{Commits: []gitop.KeptCommit{{}, {}}}}, "forget-kept", activity.No, activity.Local, false, "cannot bring them back"},
	}
	for _, c := range cases {
		e, ok := entryFor(c.req, c.r)
		if !ok {
			t.Errorf("%s: not recorded", c.req.Op)
			continue
		}
		e.Time = time.Now()
		if err := e.Check(); err != nil {
			t.Errorf("%s: %v", c.req.Op, err)
		}
		if _, ok := Lookup(e.Op); !ok || e.Op != c.op {
			t.Errorf("%s: op %q, want %q in the catalogue", c.req.Op, e.Op, c.op)
		}
		if e.Reversible != c.rev || e.Where != c.where || e.Stopped != c.stopped {
			t.Errorf("%s: %+v", c.op, e)
		}
		if !strings.Contains(e.Undo, c.mentionsIn) || e.Summary == "" {
			t.Errorf("%s: summary %q, undo %q, want %q", c.op, e.Summary, e.Undo, c.mentionsIn)
		}
		if strings.Contains(e.Summary, idA) || strings.Contains(e.Undo, idA) {
			t.Errorf("%s: full commit id shown: %q %q", c.op, e.Summary, e.Undo)
		}
	}
	// Reads, fetching, and changes that changed nothing are not activity.
	for _, c := range []struct {
		req gitop.Request
		r   *gitop.Result
	}{
		{gitop.Request{Op: gitop.OpStatus}, status},
		{gitop.Request{Op: gitop.OpFetch}, &gitop.Result{}},
		{gitop.Request{Op: gitop.OpKept}, &gitop.Result{Kept: &gitop.Kept{}}},
		{gitop.Request{Op: gitop.OpPull, Branch: "main"}, &gitop.Result{Moved: &gitop.Moved{Branch: "main", Old: idA, New: idA}}},
		{gitop.Request{Op: gitop.OpPush, Branch: "main"}, &gitop.Result{Moved: &gitop.Moved{Branch: "main", Old: idA, New: idA}}},
	} {
		if e, ok := entryFor(c.req, c.r); ok {
			t.Errorf("%s recorded: %+v", c.req.Op, e)
		}
	}
}

func TestRecordJourney(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	shared(t, l)
	rec := &memRecorder{}
	a.Activity = rec
	at := time.Date(2026, 12, 15, 20, 0, 0, 0, time.FixedZone("x", 3600))
	a.Now = func() time.Time { return at }
	git(t, l.dir, "config", "user.name", "Ada")
	git(t, l.dir, "config", "user.email", "ada@example.com")

	if _, err := a.Status(ctx); err != nil || len(rec.got) != 0 {
		t.Fatalf("a read was recorded: %v %+v", err, rec.got)
	}
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("two\n"), 0o644)
	p, err := a.PlanCheckpoint(ctx, []string{"notes.txt"})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := a.Checkpoint(ctx, p, "Second note")
	if err != nil {
		t.Fatal(err)
	}
	up, err := a.PlanUpload(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Upload(ctx, up); err != nil {
		t.Fatal(err)
	}
	if _, err := a.NewBranch(ctx, "idea", ""); err != nil {
		t.Fatal(err)
	}
	if len(rec.got) != 3 {
		t.Fatalf("entries: %+v", rec.got)
	}
	s, u, b := rec.got[0], rec.got[1], rec.got[2]
	if s.Op != "save" || s.After != saved.ID || s.Branch != "main" || len(s.Files) != 1 || !s.Time.Equal(at) || s.Time.Location() != time.UTC {
		t.Errorf("save: %+v", s)
	}
	if u.Op != "upload" || u.Where != activity.GitHub || u.Reversible != activity.No || u.After != saved.ID {
		t.Errorf("upload: %+v", u)
	}
	if b.Op != "new-branch" || b.Branch != "idea" {
		t.Errorf("new branch: %+v", b)
	}

	// A history that cannot be kept never undoes or fails the change.
	rec.err = errors.New("disk full")
	var heard error
	a.RecordFailed = func(err error) { heard = err }
	if _, err := a.DeleteBranch(ctx, "idea", false); err == nil {
		t.Fatal("deleted the checked-out branch")
	}
	sw, err := a.PlanSwitch(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Switch(ctx, sw); err != nil {
		t.Fatalf("switch failed with the history failing: %v", err)
	}
	if heard == nil || !strings.Contains(heard.Error(), "disk full") {
		t.Fatalf("failure not reported: %v", heard)
	}
	if st, _ := a.Status(ctx); st.Branch != "main" {
		t.Fatalf("on %q", st.Branch)
	}
}
