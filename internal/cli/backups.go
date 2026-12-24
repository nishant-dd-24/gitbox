package cli

import (
	"context"
	"slices"

	"github.com/nishant-dd-24/gitbox/internal/app"
)

// runBackups is `gitbox git R backups`, bring-back and delete-backup: the
// earlier backups on GitHub, in Managed Mode.
func runBackups(ctx context.Context, a *app.App, repo string, g GitArgs, env Env) int {
	fail := func(err error) int {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	if a.Backup == nil {
		return fail(&app.Problem{What: "Gitbox does not back this project up to GitHub.", Next: "recovery.automatic_remote_upload in the configuration turns that on, in Managed Mode."})
	}
	// Typing on this PC can be brought back without GitHub too.
	local := func(e app.EarlierBackup) bool { return e.Local }
	if err := a.Backup.Look(ctx); err != nil {
		if !slices.ContainsFunc(a.Backup.State().Earlier, local) {
			return fail(err)
		}
		showProblem(env.Stderr, err)
	}
	st := a.Backup.State()
	if g.Action == "backups" {
		if len(st.Earlier) == 0 {
			sayln(env.Stdout, "GitHub has no backup of yours that is not in this project.")
			return ExitOK
		}
		for i, e := range st.Earlier {
			sayf(env.Stdout, "%d. %s\n", i+1, oneLine(e.Words(st.Editor)))
		}
		sayf(env.Stdout, "\nTo bring one back: gitbox git %s bring-back N\nTo do without it:  gitbox git %s delete-backup N\n", repo, repo)
		return ExitOK
	}
	if g.Which[0] > len(st.Earlier) {
		return fail(&app.Problem{What: "There is no backup with that number.", Next: "List them with gitbox git " + repo + " backups."})
	}
	e := st.Earlier[g.Which[0]-1]
	sayln(env.Stdout, oneLine(e.Words(st.Editor)))
	if g.Action == "delete-backup" {
		explain, done := e.Drop()
		ask := " Delete it?"
		if e.Local {
			ask = " Do without it?"
		}
		if !confirm(env, explain+ask) {
			sayln(env.Stdout, "Not deleted; nothing was changed.")
			return ExitFailure
		}
		if err := a.Backup.Delete(ctx, e.ID); err != nil {
			return fail(err)
		}
		sayln(env.Stdout, done)
		return ExitOK
	}
	if !env.quiet && !e.Local {
		sayln(env.Stdout, app.ExplainBringBack)
	}
	if !confirm(env, "Bring it back?") {
		sayln(env.Stdout, "Nothing was changed.")
		return ExitFailure
	}
	m, err := a.Backup.BringBack(ctx, e.ID)
	if err != nil {
		return fail(err)
	}
	sayln(env.Stdout, app.Brought(m))
	return ExitOK
}
