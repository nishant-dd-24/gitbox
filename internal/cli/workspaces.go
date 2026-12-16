package cli

import (
	"bufio"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// runList implements `gitbox --list` (PLAN 11.4): each workspace with
// whether a session is using it and how many recovery snapshots it has.
// It reads; it takes no lock, so it never gets in a starting session's
// way.
func runList(cfg *config.Config, env Env) int {
	mgr, err := workspace.NewManager(cfg.WorkspaceRoot)
	var all []workspace.Listed
	if err == nil {
		all, err = mgr.List()
	}
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitFailure
	}
	if len(all) == 0 {
		sayln(env.Stdout, "no workspaces yet")
		return ExitOK
	}
	live := liveWorkspaces()
	stores, _ := recovery.Stores(mgr.StateDir)
	for _, w := range all {
		var notes []string
		switch {
		case w.Missing:
			notes = append(notes, "directory missing")
		case live[w.ID.String()]:
			notes = append(notes, "in use by a running Isolated session")
		}
		if st := stores[w.ID.Repo]; st != nil {
			if snaps, err := st.List(); err == nil && len(snaps) > 0 {
				notes = append(notes, plural(len(snaps), "recovery snapshot"))
			}
		}
		line := w.ID.String() + "  " + w.Path
		if !w.Created.IsZero() {
			line += "  created " + w.Created.Local().Format("2006-01-02")
		}
		if len(notes) > 0 {
			line += "  (" + strings.Join(notes, ", ") + ")"
		}
		sayln(env.Stdout, line)
	}
	return ExitOK
}

// liveWorkspaces returns the workspace names (as workspace.ID.String)
// of running sessions, from their runtime metadata.
func liveWorkspaces() map[string]bool {
	out := map[string]bool{}
	base, _, err := runtimedir.Base()
	if err != nil {
		return out
	}
	ids, _ := runtimedir.List(base)
	for _, id := range ids {
		if m, err := runtimedir.ReadMeta(base, id); err == nil && m.Workspace != "" && m.SupervisorAlive() {
			out[m.Workspace] = true
		}
	}
	return out
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}

// runDestroy implements `gitbox --destroy OWNER/REPO` (SRS §7.3): delete
// a workspace after the user types its repository name. A running
// session of it is refused by the workspace lock. Recovery snapshots are
// kept, and the user is told how to discard them; interrupted sessions
// of the workspace are forgotten, since their work went with it.
func runDestroy(opts *Options, cfg *config.Config, env Env) int {
	id, err := workspace.ParseID(opts.Repo)
	if err == nil && id.IsDefault() {
		err = errors.New("the default workspace is not deleted this way")
	}
	var mgr *workspace.Manager
	if err == nil {
		mgr, err = workspace.NewManager(cfg.WorkspaceRoot)
	}
	if err == nil {
		in := bufio.NewReader(env.Stdin)
		err = mgr.Destroy(id, func(prompt string) (string, error) {
			sayf(env.Stdout, "%s", prompt)
			line, err := in.ReadString('\n')
			if errors.Is(err, io.EOF) {
				err = nil
			}
			return line, err
		})
	}
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitFailure
	}
	sayf(env.Stdout, "deleted the workspace of %s\n", id)
	if found, err := recovery.ScanJournals(mgr.StateDir); err == nil {
		for _, i := range found {
			if k, err := repoKey(i.Repo); err == nil && k == id.Repo {
				i.Resolve()
			}
		}
	}
	if stores, err := recovery.Stores(mgr.StateDir); err == nil && stores[id.Repo] != nil {
		if snaps, err := stores[id.Repo].List(); err == nil && len(snaps) > 0 {
			sayf(env.Stdout, "Its recovery snapshots are kept (%d); see 'gitbox recover list %s'.\n", len(snaps), id)
		}
	}
	return ExitOK
}
