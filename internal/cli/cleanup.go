package cli

import (
	"fmt"

	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/session"
)

// runCleanup implements `gitbox --cleanup`: remove state left by sessions
// whose supervisor no longer runs. Live sessions and workspaces are never
// touched.
func runCleanup(env Env) int {
	base, _, err := runtimedir.Base()
	if err != nil {
		fmt.Fprintf(env.Stderr, "gitbox: %v\n", err)
		return ExitFailure
	}
	stale, err := session.SweepStale(base)
	if err != nil {
		fmt.Fprintf(env.Stderr, "gitbox: %v\n", err)
		return ExitFailure
	}
	failed := 0
	for _, st := range stale {
		if st.Err != nil {
			failed++
			fmt.Fprintf(env.Stderr, "gitbox: could not remove stale session %s (%s): %v\n", st.ID, st.Reason, st.Err)
			continue
		}
		fmt.Fprintf(env.Stdout, "removed stale session %s (%s)\n", st.ID, st.Reason)
	}
	if len(stale) == 0 {
		fmt.Fprintln(env.Stdout, "no stale session state found")
	}
	if failed > 0 {
		return ExitFailure
	}
	return ExitOK
}
