package cli

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// keptKind says in plain words why a checkpoint was kept.
func keptKind(kind string) string {
	switch kind {
	case gitop.KeptReset:
		return "went back from it"
	case gitop.KeptDeleted:
		return "deleted branch"
	case gitop.KeptRewritten:
		return "changed or rearranged"
	case gitop.KeptReplaced:
		return "replaced on GitHub"
	}
	return "kept"
}

// showKeptLine prints one kept checkpoint after its label, with a
// second line for what only it holds.
func showKeptLine(w io.Writer, label string, k app.KeptCheckpoint) {
	sayf(w, "%4s %s  %s  %s (%s)  %s\n", label, k.When().Local().Format("2006-01-02"), short(k.ID),
		oneLine(k.Branch), keptKind(k.Kind), oneLine(k.Subject))
	if k.Only > 0 {
		sayf(w, "     holds %s that no branch has\n", plural(k.Only, "checkpoint"))
	}
}

// runKept lists the kept checkpoints, newest first.
func runKept(ctx context.Context, a *app.App, repo string, env Env) int {
	list, more, err := a.Kept(ctx)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	ws := workspaceName(repo)
	if len(list) == 0 {
		sayln(env.Stdout, "Gitbox keeps no old checkpoints here.")
		return ExitOK
	}
	explain(env, env.Stdout, "kept")
	sayf(env.Stdout, "Kept checkpoints in %s, newest first:\n", oneLine(ws))
	for i, k := range list {
		showKeptLine(env.Stdout, strconv.Itoa(i+1)+".", k)
	}
	if more {
		sayf(env.Stdout, "Only the newest %d are listed.\n", len(list))
	}
	sayf(env.Stdout, "To bring one back: gitbox git %s new-branch NAME --from ID\n", oneLine(ws))
	sayf(env.Stdout, "To stop keeping some: gitbox git %s forget-kept N... (or --older-than 30d)\n", oneLine(ws))
	return ExitOK
}

// runForgetKept stops keeping the chosen checkpoints, after the user
// types how many will go.
func runForgetKept(ctx context.Context, a *app.App, repo string, g GitArgs, env Env) int {
	want := map[int]bool{}
	for _, n := range g.Which {
		want[n] = true
	}
	found := map[int]bool{}
	cutoff := time.Time{}
	if g.OlderThan > 0 {
		cutoff = time.Now().Add(-g.OlderThan)
	}
	p, err := a.PlanForget(ctx, func(i int, k app.KeptCheckpoint) bool {
		switch {
		case g.All:
			return true
		case g.OlderThan > 0:
			return k.When().Before(cutoff)
		case want[i+1]:
			found[i+1] = true
			return true
		}
		return false
	})
	for n := range want {
		if err == nil && !found[n] {
			err = &app.Problem{Kind: app.ProblemInput, What: "There is no kept checkpoint " + strconv.Itoa(n) + ".",
				Safe: "Nothing was forgotten.", Next: "List them with: gitbox git " + oneLine(workspaceName(repo)) + " kept"}
		}
	}
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	explain(env, env.Stdout, "forget-kept")
	sayln(env.Stdout, "Gitbox would stop keeping:")
	for _, k := range p.Checkpoints {
		showKeptLine(env.Stdout, "-", k)
	}
	if p.Only > 0 {
		sayf(env.Stdout, "Together they hold up to %s that no branch has. Git may delete those later, and then they cannot be brought back.\n", plural(p.Only, "checkpoint"))
	} else {
		sayln(env.Stdout, "Every one of them is also on a branch, so no work is lost.")
	}
	count := strconv.Itoa(len(p.Checkpoints))
	sayf(env.Stdout, "Type %s to forget %s: ", count, plural(len(p.Checkpoints), "kept checkpoint"))
	line, rerr := bufio.NewReader(env.Stdin).ReadString('\n')
	if (rerr != nil && !errors.Is(rerr, io.EOF)) || strings.TrimSpace(line) != count {
		sayln(env.Stderr, "gitbox: nothing was forgotten.")
		return ExitFailure
	}
	n, err := a.Forget(ctx, p)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	sayf(env.Stdout, "Gitbox no longer keeps %s.\n", plural(n, "checkpoint"))
	return ExitOK
}
