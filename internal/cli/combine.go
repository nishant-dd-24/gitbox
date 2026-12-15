package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// versionLines is how many lines of each side of a conflict are shown;
// the file itself holds all of them.
const versionLines = 200

// keepTake maps the words of --keep to the protocol's.
var keepTake = map[string]string{"mine": gitop.TakeOurs, "theirs": gitop.TakeTheirs, "edited": gitop.TakeEdited}

// runCombine reviews and combines another branch into this one
// (addendum §5.5), then lists any conflicts and the next steps.
func runCombine(ctx context.Context, a *app.App, repo, from string, env Env) int {
	plan, err := a.PlanCombine(ctx, from)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	w := env.Stdout
	sayln(w, app.ExplainCombine)
	n := count(len(plan.Commits), "checkpoint")
	if plan.More {
		n = "more than " + n
	}
	sayf(w, "\n%s would bring %s into %s:\n", oneLine(from), n, oneLine(plan.Into))
	showLog(w, &gitop.Log{Commits: plan.Commits, More: plan.More})
	if plan.Unsaved > 0 {
		sayf(w, "%s not in a checkpoint stay as they are; Git stops if combining would change them.\n", count(plan.Unsaved, "changed file"))
	}
	if !confirm(env, fmt.Sprintf("Combine %s into %s?", oneLine(from), oneLine(plan.Into))) {
		sayln(env.Stderr, "gitbox: not combined; nothing was changed.")
		return ExitFailure
	}
	c, err := a.Combine(ctx, plan)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	if len(c.Conflicts) == 0 {
		sayf(w, "Combined. %s is now at %s, on this computer only until you upload it.\n", oneLine(c.Branch), short(c.New))
		return ExitOK
	}
	sayf(w, "\n%s changed the same lines on both sides:\n", count(len(c.Conflicts), "file"))
	for _, p := range c.Conflicts {
		sayf(w, "  %s\n", oneLine(p))
	}
	showConflictSteps(w, workspaceName(repo))
	return ExitOK
}

func workspaceName(repo string) string {
	if repo == "" {
		return "default"
	}
	return repo
}

func showConflictSteps(w io.Writer, ws string) {
	ws = oneLine(ws)
	sayf(w, `Nothing is recorded yet. For each file:
  see both versions:      gitbox git %s conflicts PATH
  keep one side:          gitbox git %s resolve --keep mine|theirs -- PATH
  or edit it, then:       gitbox git %s resolve --keep edited -- PATH
Then: gitbox git %s finish   (or abort, to go back to before)
`, ws, ws, ws, ws)
}

// runConflicts lists the conflicted files, or shows both versions of one.
func runConflicts(ctx context.Context, a *app.App, repo string, paths []string, env Env) int {
	w := env.Stdout
	if len(paths) == 0 {
		list, ongoing, err := a.Conflicts(ctx)
		if err != nil {
			showProblem(env.Stderr, err)
			return ExitFailure
		}
		switch {
		case ongoing == app.OngoingNone && len(list) == 0:
			sayln(w, "No combination or undo is in progress and nothing conflicts.")
		case len(list) == 0:
			sayf(w, "Every conflict is settled. To record the %s: gitbox git %s finish\n", ongoing, oneLine(workspaceName(repo)))
		default:
			sayf(w, "%s still to settle:\n", count(len(list), "file"))
			for _, p := range list {
				sayf(w, "  %s\n", oneLine(p))
			}
			showConflictSteps(w, workspaceName(repo))
		}
		return ExitOK
	}
	v, err := a.ConflictVersions(ctx, paths[0])
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	sayf(w, "%s\n", oneLine(v.Path))
	if v.Binary {
		sayln(w, "This file is not text, so its versions are not shown. Keep one side with resolve --keep mine or theirs.")
		return ExitOK
	}
	mine, theirs := "Yours (this branch)", "Theirs (coming in)"
	if _, ongoing, err := a.Conflicts(ctx); err == nil && ongoing == app.OngoingRearrange {
		mine, theirs = "Yours (the branch as arranged so far)", "Theirs (the checkpoint being placed)"
	}
	showVersion(w, mine, v.Ours, v.HasOurs)
	showVersion(w, theirs, v.Theirs, v.HasTheirs)
	if v.Truncated {
		sayln(w, "\nA version was too large to show whole; the file in the workspace has all of it.")
	}
	return ExitOK
}

// showVersion prints one side of a conflict, each line behind a bar so
// that no line of the file can pose as Gitbox's own output.
func showVersion(w io.Writer, title, text string, has bool) {
	sayf(w, "\n%s:\n", title)
	if !has {
		sayln(w, "  │ (deleted on this side)")
		return
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	more := 0
	if len(lines) > versionLines {
		lines, more = lines[:versionLines], len(lines)-versionLines
	}
	for _, l := range lines {
		io.WriteString(w, "  │ "+textsafe.Line(l, 0)+"\n")
	}
	if more > 0 {
		sayf(w, "  … %s more\n", count(more, "line"))
	}
}

// runResolve settles conflicted files with one choice.
func runResolve(ctx context.Context, a *app.App, repo string, g GitArgs, env Env) int {
	st, err := a.Resolve(ctx, g.Paths, keepTake[g.Keep])
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	left := 0
	for _, f := range st.Files {
		if f.Kind == gitop.KindConflict {
			left++
		}
	}
	sayf(env.Stdout, "Settled %s.", count(len(g.Paths), "file"))
	if left > 0 {
		sayf(env.Stdout, " %s still to settle (gitbox git %s conflicts).\n", count(left, "file"), oneLine(workspaceName(repo)))
	} else {
		sayf(env.Stdout, " Nothing conflicts now; to record it: gitbox git %s finish\n", oneLine(workspaceName(repo)))
	}
	return ExitOK
}

// runFinish records the combination after a yes.
func runFinish(ctx context.Context, a *app.App, repo string, env Env) int {
	list, ongoing, err := a.Conflicts(ctx)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	question := "Record the " + ongoing + " as a checkpoint?"
	if ongoing == app.OngoingRearrange {
		question = "Place this checkpoint and go on rearranging?"
	}
	if ongoing != app.OngoingNone && len(list) == 0 && !confirm(env, question) {
		sayln(env.Stderr, "gitbox: not finished; nothing was changed.")
		return ExitFailure
	}
	s, err := a.FinishCombine(ctx)
	if err != nil {
		showProblem(env.Stderr, err)
		if more, now, cerr := a.Conflicts(ctx); cerr == nil && now == app.OngoingRearrange && len(more) > 0 {
			for _, p := range more {
				sayf(env.Stdout, "  %s\n", oneLine(p))
			}
			showConflictSteps(env.Stdout, workspaceName(repo))
		}
		return ExitFailure
	}
	if ongoing == app.OngoingRearrange {
		sayf(env.Stdout, "Rearranged: %s is now at %s, on this computer only until you upload it.\n", oneLine(s.Branch), short(s.ID))
		return ExitOK
	}
	sayf(env.Stdout, "Recorded. %s is now at %s, on this computer only until you upload it.\n", oneLine(s.Branch), short(s.ID))
	return ExitOK
}

// runAbort goes back to before the combination after a yes.
func runAbort(ctx context.Context, a *app.App, env Env) int {
	_, ongoing, err := a.Conflicts(ctx)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	if ongoing != app.OngoingNone && !confirm(env, "Abort the "+ongoing+" and go back to before it? Files you settled go back too; a recovery snapshot is kept.") {
		sayln(env.Stderr, "gitbox: not aborted; nothing was changed.")
		return ExitFailure
	}
	s, err := a.AbortCombine(ctx)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	sayf(env.Stdout, "Aborted. Back at %s, as before.\n", short(s.ID))
	return ExitOK
}
