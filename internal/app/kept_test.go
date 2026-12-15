package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// Journey "Forget kept checkpoints" (D-064): going back and deleting a
// work area keep checkpoints; they are listed, and only the chosen ones
// are forgotten, after a yes.
func TestJourneyKept(t *testing.T) {
	a, l := project(t)
	ctx := context.Background()
	if list, more, err := a.Kept(ctx); err != nil || len(list) != 0 || more {
		t.Fatalf("none: %v %v %v", list, more, err)
	}
	commitFile(t, l.dir, "b.txt", "b\n", "Add b")
	start := strings.TrimSpace(gitOut(t, l.dir, "rev-parse", "HEAD~1"))
	p, err := a.PlanReset(ctx, start, gitop.ResetMixed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Reset(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := a.NewBranch(ctx, "idea", ""); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(l.dir, "idea.txt"), []byte("x\n"), 0o644)
	git(t, l.dir, "add", "idea.txt")
	git(t, l.dir, "commit", "-q", "-m", "Idea")
	git(t, l.dir, "checkout", "-q", "main")
	if _, err := a.DeleteBranch(ctx, "idea", true); err != nil {
		t.Fatal(err)
	}
	list, _, err := a.Kept(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("kept: %+v %v", list, err)
	}
	kinds := map[string]KeptCheckpoint{}
	for _, k := range list {
		kinds[k.Kind] = k
	}
	if r := kinds[gitop.KeptReset]; r.Branch != "main" || r.Subject != "Add b" || r.Only != 1 || r.When().IsZero() {
		t.Errorf("reset: %+v", r)
	}
	if d := kinds[gitop.KeptDeleted]; d.Branch != "idea" || d.Subject != "Idea" || d.Only != 1 {
		t.Errorf("deleted: %+v", d)
	}

	if _, err := a.PlanForget(ctx, func(int, KeptCheckpoint) bool { return false }); problemKind(t, err) != ProblemInput {
		t.Fatalf("nothing chosen: %v", err)
	}
	plan, err := a.PlanForget(ctx, func(_ int, k KeptCheckpoint) bool { return k.Kind == gitop.KeptDeleted })
	if err != nil || len(plan.Checkpoints) != 1 || plan.Only != 1 {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	writes := len(l.writes)
	n, err := a.Forget(ctx, plan)
	if err != nil || n != 1 || len(l.writes) != writes+1 || l.writes[writes] != gitop.OpForgetKept {
		t.Fatalf("forget: %d %v %v", n, err, l.writes)
	}
	if list, _, _ = a.Kept(ctx); len(list) != 1 || list[0].Kind != gitop.KeptReset {
		t.Fatalf("after: %+v", list)
	}
	// The plan is stale now: nothing more is forgotten, and the user is
	// told to list again.
	_, err = a.Forget(ctx, plan)
	if problemKind(t, err) != ProblemInput || !strings.Contains(err.(*Problem).Next, "List the kept checkpoints again") {
		t.Fatalf("stale plan: %v", err)
	}
}
