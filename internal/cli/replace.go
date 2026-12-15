package cli

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// runReplace replaces GitHub's copy of the current branch with this one
// (PLAN 13.8): a force push with a lease, after a review of what leaves
// GitHub's branch and with the branch name typed. GitHub's own branch
// protection decides whether it is allowed.
func runReplace(ctx context.Context, a *app.App, repo string, env Env) int {
	plan, err := a.PlanReplace(ctx)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	w := env.Stdout
	sayln(w, app.ExplainReplace)
	n := count(len(plan.Leaving), "checkpoint")
	if plan.MoreLeaving {
		n = "more than " + n
	}
	sayf(w, "\nGitHub's copy of %s would lose %s that only it has:\n", oneLine(plan.Branch), n)
	showLog(w, &gitop.Log{Commits: plan.Leaving, More: plan.MoreLeaving})
	if len(plan.Uploading) > 0 {
		u := count(len(plan.Uploading), "checkpoint")
		if plan.MoreUploading {
			u = "more than " + u
		}
		sayf(w, "\nand get %s from you:\n", u)
		showLog(w, &gitop.Log{Commits: plan.Uploading, More: plan.MoreUploading})
	}
	sayf(w, "\nGitHub's copy is now at %s; it will be kept on this computer as %s.\n", short(plan.OnGitHub), oneLine(plan.Kept))
	if plan.Main {
		sayf(w, "%s is GitHub's main branch, so others are the most likely to have the checkpoints that leave it.\n", oneLine(plan.Branch))
	}
	if plan.Unsaved > 0 {
		sayf(w, "%s not in a checkpoint will stay on this computer.\n", count(plan.Unsaved, "changed file"))
	}
	sayln(w, "If GitHub's copy changes before this runs, nothing is replaced.")
	sayf(w, "Type %s to replace GitHub's copy of it: ", oneLine(plan.Branch))
	line, rerr := bufio.NewReader(env.Stdin).ReadString('\n')
	if (rerr != nil && !errors.Is(rerr, io.EOF)) || strings.TrimSpace(line) != plan.Branch {
		sayln(env.Stderr, "gitbox: not replaced; nothing was changed.")
		return ExitFailure
	}
	m, err := a.Replace(ctx, plan)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	sayf(w, "GitHub's copy of %s now matches yours, at %s.\n", oneLine(m.Branch), short(m.New))
	sayf(w, "What it held, %s, is kept here; to look at it: gitbox git %s log %s\n", short(m.Old), oneLine(workspaceName(repo)), m.Old)
	sayf(w, "To bring that work back into your branch: gitbox git %s combine %s\n", oneLine(workspaceName(repo)), m.Old)
	return ExitOK
}
