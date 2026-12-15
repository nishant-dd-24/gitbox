package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// runDiscard lists the files to put back and discards them after a yes.
func runDiscard(ctx context.Context, a *app.App, paths []string, env Env) int {
	plan, err := a.PlanDiscard(ctx, paths)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	w := env.Stdout
	sayln(w, app.ExplainDiscard)
	sayf(w, "\n%s would go back to the last checkpoint:\n", count(len(plan.Files), "file"))
	for _, f := range plan.Files {
		what := "put back"
		if f.Kind == gitop.KindUntracked || f.Index == "A" {
			what = "deleted (new)"
		}
		if f.Kind == gitop.KindRenamed {
			sayf(w, "  %-14s %s -> %s\n", "renamed back", oneLine(f.Path), oneLine(f.Orig))
		} else {
			sayf(w, "  %-14s %s\n", what, oneLine(f.Path))
		}
	}
	if plan.Untouched > 0 {
		sayf(w, "%s that Git does not track yet stay as they are; name them to delete them.\n", count(plan.Untouched, "new file"))
	}
	if !confirm(env, "Discard these changes?") {
		sayln(env.Stderr, "gitbox: not discarded; nothing was changed.")
		return ExitFailure
	}
	if _, err := a.Discard(ctx, plan); err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	sayln(w, "Discarded. The recovery snapshot taken first still has them (gitbox recover list).")
	return ExitOK
}

// runRevert shows a checkpoint and what it changed, then records its
// undo after a yes. A merge commit's sides are listed for --parent.
func runRevert(ctx context.Context, a *app.App, repo string, g GitArgs, env Env) int {
	plan, err := a.PlanRevert(ctx, g.Rev, g.Parent)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	w := env.Stdout
	sayln(w, app.ExplainRevert)
	sayln(w, "\nThe checkpoint to undo:")
	showLog(w, &gitop.Log{Commits: []gitop.Commit{plan.Commit}})
	if plan.NeedsParent() {
		sayln(w, "\nIt combined these lines of work. Undoing it keeps one of them and takes out what the other brought in:")
		for i, c := range plan.Parents {
			sayf(w, "  %d  %s  %s\n", i+1, short(c.ID), clip(oneLine(c.Subject), 60))
		}
		sayf(w, "Choose the one to keep: gitbox git %s revert %s --parent N\n", oneLine(workspaceName(repo)), short(plan.Commit.ID))
		return ExitFailure
	}
	if plan.Changes != nil && len(plan.Changes.Files) > 0 {
		sayln(w, "\nThese changes will be undone:")
		showDiff(w, plan.Changes, false)
	}
	if plan.Unsaved > 0 {
		sayf(w, "%s not in a checkpoint stay as they are; Git stops if undoing would change them.\n", count(plan.Unsaved, "changed file"))
	}
	if !confirm(env, fmt.Sprintf("Record a new checkpoint on %s that undoes this one?", oneLine(plan.Branch))) {
		sayln(env.Stderr, "gitbox: not undone; nothing was changed.")
		return ExitFailure
	}
	c, err := a.Revert(ctx, plan)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	if len(c.Conflicts) == 0 {
		sayf(w, "Undone with checkpoint %s on %s, on this computer only until you upload it.\n", short(c.New), oneLine(c.Branch))
		return ExitOK
	}
	sayf(w, "\n%s changed since, so Git cannot undo them on its own:\n", count(len(c.Conflicts), "file"))
	for _, p := range c.Conflicts {
		sayf(w, "  %s\n", oneLine(p))
	}
	showConflictSteps(w, workspaceName(repo))
	return ExitOK
}

// runReset shows what leaves the branch and, for a hard reset, what is
// thrown away; a hard reset that throws changes away needs the branch's
// name typed (addendum §7.3).
func runReset(ctx context.Context, a *app.App, repo string, g GitArgs, env Env) int {
	mode := g.Mode
	if mode == "" {
		mode = gitop.ResetMixed
	}
	plan, err := a.PlanReset(ctx, g.Rev, mode)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	w := env.Stdout
	sayln(w, app.ExplainReset)
	switch mode {
	case gitop.ResetSoft:
		sayln(w, "Soft: their changes stay, ready to save again as a checkpoint.")
	case gitop.ResetMixed:
		sayln(w, "Mixed: their changes stay in your files, not yet saved.")
	case gitop.ResetHard:
		sayln(w, app.ExplainHardReset)
	}
	sayf(w, "\n%s would move to:\n", oneLine(plan.Branch))
	showLog(w, &gitop.Log{Commits: []gitop.Commit{plan.Target}})
	if len(plan.Leaving) > 0 {
		n := count(len(plan.Leaving), "checkpoint")
		if plan.More {
			n = "more than " + n
		}
		sayf(w, "\n%s would leave the branch:\n", n)
		showLog(w, &gitop.Log{Commits: plan.Leaving, More: plan.More})
	}
	if plan.OnGitHub {
		sayln(w, "Some of them are on GitHub. Getting the latest would bring them back, and uploading would be refused. To undo work others may have, revert it instead.")
	}
	if len(plan.Lost) > 0 {
		sayf(w, "\nUnsaved changes to %s would be thrown away:\n", count(len(plan.Lost), "file"))
		for _, f := range plan.Lost {
			sayf(w, "  %-22s %s\n", fileState(f), oneLine(f.Path))
		}
	}
	in := bufio.NewReader(env.Stdin)
	env.Stdin = in
	if !confirm(env, fmt.Sprintf("Move %s?", oneLine(plan.Branch))) {
		sayln(env.Stderr, "gitbox: not reset; nothing was changed.")
		return ExitFailure
	}
	if len(plan.Lost) > 0 {
		sayf(w, "Type %s to throw those changes away: ", oneLine(plan.Branch))
		line, rerr := in.ReadString('\n')
		if (rerr != nil && !errors.Is(rerr, io.EOF)) || strings.TrimSpace(line) != plan.Branch {
			sayln(env.Stderr, "gitbox: not reset; nothing was changed.")
			return ExitFailure
		}
	}
	m, err := a.Reset(ctx, plan)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	sayf(w, "%s is now at %s. The checkpoint it left, %s, is kept; to go back: gitbox git %s reset %s\n",
		oneLine(m.Branch), short(m.New), short(m.Old), oneLine(workspaceName(repo)), m.Old)
	if len(plan.Lost) > 0 {
		sayln(w, "The thrown-away changes are in the recovery snapshot taken first (gitbox recover list).")
	}
	return ExitOK
}
