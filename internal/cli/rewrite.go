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
