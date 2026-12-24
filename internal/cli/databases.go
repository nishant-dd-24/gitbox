package cli

import (
	"context"

	"github.com/nishant-dd-24/gitbox/internal/app"
)

// runDatabases is `gitbox git R databases`, copy-database and
// make-database, in Managed Mode.
func runDatabases(ctx context.Context, a *app.App, repo string, g GitArgs, env Env) int {
	fail := func(err error) int {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	if a.Databases == nil {
		return fail(&app.Problem{What: "Gitbox copies databases only in Managed Mode."})
	}
	all, err := a.Databases.List(ctx)
	if err != nil {
		return fail(err)
	}
	if g.Action == "databases" {
		if len(all) == 0 {
			sayln(env.Stdout, "The project has no database that GitHub would miss.")
			return ExitOK
		}
		for i, d := range all {
			sayf(env.Stdout, "%d. %s\n", i+1, oneLine(d.Words()))
		}
		sayf(env.Stdout, "\nTo copy one for GitHub:       gitbox git %s copy-database N\nTo make one from its copy:    gitbox git %s make-database N\n", repo, repo)
		return ExitOK
	}
	if g.Which[0] > len(all) {
		return fail(&app.Problem{What: "There is no database with that number.", Next: "List them with gitbox git " + repo + " databases."})
	}
	d := all[g.Which[0]-1]
	do := a.Databases.Copy
	d.Here = g.Action == "copy-database"
	if !d.Here {
		do = a.Databases.Make
	}
	if err := do(ctx, d.Path); err != nil {
		return fail(err)
	}
	sayln(env.Stdout, oneLine(d.Did()))
	return ExitOK
}
