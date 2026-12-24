//go:build !windows

package cli

import (
	"time"

	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/session"
)

// runCleanup implements `gitbox --cleanup`: remove state left by sessions
// whose supervisor no longer runs. Live sessions and workspaces are never
// touched.
func runCleanup(env Env) int {
	base, _, err := runtimedir.Base()
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitFailure
	}
	stale, err := session.SweepStale(base, StaleRemovers())
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitFailure
	}
	failed := 0
	for _, st := range stale {
		if st.Err != nil {
			failed++
			sayf(env.Stderr, "gitbox: could not remove stale session %s (%s): %v\n", st.ID, st.Reason, st.Err)
			continue
		}
		sayf(env.Stdout, "removed stale session %s (%s)\n", st.ID, st.Reason)
	}
	sayAdvice(env, stale)
	if len(stale) == 0 {
		sayln(env.Stdout, "no stale session state found")
	}
	if failed > 0 {
		return ExitFailure
	}
	return ExitOK
}

// runPanic implements `gitbox --panic` (D-016): kill every running
// session of this user at once and remove all runtime state. Workspaces,
// recovery snapshots and session journals are kept.
func runPanic(env Env) int {
	base, _, err := runtimedir.Base()
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitFailure
	}
	killed, stale, err := session.Panic(base, StaleRemovers())
	failed := 0
	for _, k := range killed {
		if k.Err != nil {
			failed++
			sayf(env.Stderr, "gitbox: session %s NOT stopped: %v\n", k.ID, k.Err)
			continue
		}
		sayf(env.Stdout, "killed session %s (supervisor %d)\n", k.ID, k.PID)
	}
	for _, st := range stale {
		if st.Err != nil {
			failed++
			sayf(env.Stderr, "gitbox: could not remove the state of session %s: %v\n", st.ID, st.Err)
		}
	}
	if err != nil {
		failed++
		sayf(env.Stderr, "gitbox: %v\n", err)
	}
	sayAdvice(env, stale)
	if len(killed) == 0 {
		sayln(env.Stdout, "no running Gitbox session found")
	}
	sayf(env.Stdout, "removed the runtime state of %d session(s)\n", len(stale)-countErr(stale))
	if len(killed) > 0 {
		sayln(env.Stdout, "Workspaces, Trusted Mode repositories and recovery snapshots were not touched. The next start of each workspace keeps the interrupted work (see 'gitbox recover list').")
	}
	if failed > 0 {
		return ExitFailure
	}
	return ExitOK
}

// sayAdvice tells, for every session that ended while signed in to
// GitHub, what GitHub still accepts (D-081).
func sayAdvice(env Env, stale []runtimedir.Stale) {
	now := time.Now()
	for _, st := range stale {
		if a := session.CrashAdvice(st, now); a != "" {
			sayf(env.Stderr, "gitbox: %s\n", a)
		}
		if a := session.TrustedAdvice(st); a != "" {
			sayf(env.Stderr, "gitbox: %s\n", a)
		}
	}
}

func countErr(stale []runtimedir.Stale) int {
	n := 0
	for _, st := range stale {
		if st.Err != nil {
			n++
		}
	}
	return n
}
