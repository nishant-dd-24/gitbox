package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"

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

// stepAction maps a rearrange step's word to the helper's.
var stepAction = map[string]string{"keep": gitop.StepPick, "drop": gitop.StepDrop, "fold": gitop.StepFixup, "join": gitop.StepSquash}

// runRearrange lists the checkpoints after REV or, given the new
// arrangement, shows it, asks, and rearranges (rebase).
func runRearrange(ctx context.Context, a *app.App, repo string, g GitArgs, env Env) int {
	plan, err := a.PlanRearrange(ctx, g.Rev)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	w, ws := env.Stdout, oneLine(workspaceName(repo))
	if len(g.Steps) == 0 {
		sayln(w, app.ExplainRearrange)
		sayf(w, "\nThe checkpoints after %s on %s, oldest first:\n", short(plan.Base.ID), oneLine(plan.Branch))
		for i, c := range plan.Commits {
			sayf(w, "  %3d  %s  %s\n", i+1, short(c.ID), clip(oneLine(c.Subject), 60))
		}
		example := "drop:1"
		if n := len(plan.Commits); n > 1 {
			parts := []string{"2", "1"}
			for i := 3; i <= n; i++ {
				parts = append(parts, strconv.Itoa(i))
			}
			example = strings.Join(parts, " ")
		}
		sayf(w, `
Give every number once, in the order you want them:
  N or keep:N   keep it
  drop:N        leave it out
  fold:N        fold it into the one before, keeping that one's description
  join:N        fold it into the one before, keeping both descriptions
For example: gitbox git %s rearrange %s %s
`, ws, short(plan.Base.ID), example)
		return ExitOK
	}
	var steps []gitop.Step
	seen := map[int]bool{}
	for _, tok := range g.Steps {
		word, num, ok := strings.Cut(tok, ":")
		if !ok {
			word, num = "keep", tok
		}
		n, _ := strconv.Atoi(num)
		if n < 1 || n > len(plan.Commits) || seen[n] {
			sayf(env.Stderr, "gitbox: give each number from 1 to %d once; see the list with: gitbox git %s rearrange %s\n", len(plan.Commits), ws, short(plan.Base.ID))
			return ExitUsage
		}
		seen[n] = true
		steps = append(steps, gitop.Step{Action: stepAction[word], ID: plan.Commits[n-1].ID})
	}
	if len(steps) != len(plan.Commits) {
		sayf(env.Stderr, "gitbox: give every number from 1 to %d once (drop:N leaves one out); see the list with: gitbox git %s rearrange %s\n", len(plan.Commits), ws, short(plan.Base.ID))
		return ExitUsage
	}
	sayln(w, app.ExplainRearrange)
	sayf(w, "\nThe new arrangement after %s, oldest first:\n", short(plan.Base.ID))
	subject := map[string]string{}
	for _, c := range plan.Commits {
		subject[c.ID] = clip(oneLine(c.Subject), 60)
	}
	for _, st := range steps {
		label := map[string]string{gitop.StepPick: "keep     ", gitop.StepDrop: "leave out", gitop.StepFixup: "  fold in", gitop.StepSquash: "  join in"}[st.Action]
		sayf(w, "  %s  %s  %s\n", label, short(st.ID), subject[st.ID])
	}
	if plan.OnGitHub {
		sayln(w, "\nSome of these are already on GitHub. Afterwards an ordinary upload is refused: uploading needs upload --replace, and anyone who has them will find their copy no longer matches.")
	}
	if !confirm(env, fmt.Sprintf("Rearrange the checkpoints on %s?", oneLine(plan.Branch))) {
		sayln(env.Stderr, "gitbox: not rearranged; nothing was changed.")
		return ExitFailure
	}
	c, err := a.Rearrange(ctx, plan, steps)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	if len(c.Conflicts) > 0 {
		sayf(w, "\nPlacing a checkpoint, %s changed on both sides, so Git cannot place it on its own:\n", count(len(c.Conflicts), "file"))
		for _, p := range c.Conflicts {
			sayf(w, "  %s\n", oneLine(p))
		}
		sayln(w, `Here "mine" is the branch as arranged so far, and "theirs" the checkpoint being placed.`)
		showConflictSteps(w, workspaceName(repo))
		return ExitOK
	}
	sayf(w, "Rearranged: %s is now at %s. The branch as it was, at %s, is kept; to go back (files too): gitbox git %s reset %s --hard\n",
		oneLine(c.Branch), short(c.New), short(c.Old), ws, c.Old)
	return ExitOK
}
