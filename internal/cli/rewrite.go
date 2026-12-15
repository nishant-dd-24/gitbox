package cli

import (
	"context"
	"fmt"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// runAmend changes the last checkpoint (PLAN 13.9) after showing what
// changes and asking.
func runAmend(ctx context.Context, a *app.App, g GitArgs, repo string, env Env) int {
	plan, err := a.PlanAmend(ctx, g.Message, g.Paths)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	w := env.Stdout
	sayln(w, app.ExplainAmend)
	sayf(w, "\nThe last checkpoint on %s:\n", oneLine(plan.Branch))
	showLog(w, &gitop.Log{Commits: []gitop.Commit{plan.Commit}})
	if plan.Message != "" {
		sayf(w, "New description: \"%s\"\n", oneLine(plan.Message))
	}
	if len(plan.Files) > 0 {
		sayln(w, "Files added to it, as they are now:")
		for _, f := range plan.Files {
			sayf(w, "  %-22s %s\n", fileState(f), oneLine(f.Path))
		}
	}
	if plan.OnGitHub {
		sayln(w, "This checkpoint is already on GitHub. Afterwards an ordinary upload is refused: uploading needs upload --replace, and anyone who has it will find their copy no longer matches. To change work others may have, save a new checkpoint instead.")
	}
	if !confirm(env, fmt.Sprintf("Amend the last checkpoint on %s?", oneLine(plan.Branch))) {
		sayln(env.Stderr, "gitbox: not amended; nothing was changed.")
		return ExitFailure
	}
	m, err := a.Amend(ctx, plan)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	sayf(w, "Amended: %s is now at %s. The checkpoint it replaced, %s, is kept; to go back: gitbox git %s reset %s\n",
		oneLine(m.Branch), short(m.New), short(m.Old), oneLine(workspaceName(repo)), m.Old)
	return ExitOK
}

// runCopy copies a checkpoint onto the current branch (cherry-pick)
// after showing its changes and asking.
func runCopy(ctx context.Context, a *app.App, repo string, g GitArgs, env Env) int {
	plan, err := a.PlanCopy(ctx, g.Rev, g.Parent)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	w := env.Stdout
	sayln(w, app.ExplainCopy)
	sayln(w, "\nThe checkpoint to copy:")
	showLog(w, &gitop.Log{Commits: []gitop.Commit{plan.Commit}})
	if plan.NeedsParent() {
		sayln(w, "\nIt combined these lines of work. Copying it repeats what one of them brought in, compared with the other:")
		for i, c := range plan.Parents {
			sayf(w, "  %d  %s  %s\n", i+1, short(c.ID), clip(oneLine(c.Subject), 60))
		}
		sayf(w, "Choose the line it is compared with: gitbox git %s copy %s --parent N\n", oneLine(workspaceName(repo)), short(plan.Commit.ID))
		return ExitFailure
	}
	if plan.Changes != nil && len(plan.Changes.Files) > 0 {
		sayln(w, "\nThese changes will be made again:")
		showDiff(w, plan.Changes, false)
	}
	if plan.Unsaved > 0 {
		sayf(w, "%s not in a checkpoint stay as they are; Git stops if copying would change them.\n", count(plan.Unsaved, "changed file"))
	}
	if !confirm(env, fmt.Sprintf("Copy it onto %s as a new checkpoint?", oneLine(plan.Branch))) {
		sayln(env.Stderr, "gitbox: not copied; nothing was changed.")
		return ExitFailure
	}
	c, err := a.Copy(ctx, plan)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	if len(c.Conflicts) == 0 {
		sayf(w, "Copied as checkpoint %s on %s, on this computer only until you upload it.\n", short(c.New), oneLine(c.Branch))
		return ExitOK
	}
	sayf(w, "\n%s changed on both sides, so Git cannot copy them on its own:\n", count(len(c.Conflicts), "file"))
	for _, p := range c.Conflicts {
		sayf(w, "  %s\n", oneLine(p))
	}
	showConflictSteps(w, workspaceName(repo))
	return ExitOK
}
