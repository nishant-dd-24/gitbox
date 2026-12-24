// Package uiview holds what both interfaces show, in words: the
// isolation contract, each sandbox's teardown and the recovery
// snapshots. The command line fills them; the terminal and web
// interfaces draw them. Nothing here enforces anything.
package uiview

import (
	"time"

	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// Trusted is what an interface shows of a Trusted Mode session (D-071):
// the user's own repository and the addendum's §6 statements.
type Trusted struct {
	Path  string
	Facts []string
	// Managed: it is Managed Mode on Windows (D-086), which is shown the
	// same way under its own name.
	Managed bool
}

// Name is the mode's name on the screen.
func (t *Trusted) Name() string {
	if t.Managed {
		return "Managed Mode"
	}
	return "Trusted Mode"
}

// GitRuns says how Git runs in this mode.
func (t *Trusted) GitRuns() string {
	if t.Managed {
		return "Managed: Gitbox's own Git on " + t.Path
	}
	return "Trusted: Git on " + t.Path + " as you"
}

// Contract is what the chosen backend and profile promise on this host,
// as the host check found it when Gitbox started.
type Contract struct {
	Backend, Profile string
	Checked          time.Time
	// Rows are the profile's protections in words, each "enforced" or
	// "NOT ENFORCED" (a best-effort one this host lacks).
	Rows []ContractRow
	// Limits are the configured limits, in words.
	Limits []string
}

// ContractRow is one protection.
type ContractRow struct {
	What     string
	Enforced bool
}

// Teardown is how one sandbox was taken apart.
type Teardown struct {
	What      string // the operation
	Ended     time.Time
	Steps     []TeardownStep
	Destroyed bool
}

// TeardownStep is one cleanup step: State is "done", "SKIPPED",
// "FAILED" or "TIMED OUT"; Err says why for any but done.
type TeardownStep struct {
	Name, State, Err string
	Tries            int
}

// Clean returns t with its words made safe to show.
func (t Teardown) Clean() Teardown {
	t.What = textsafe.Line(t.What, 80)
	steps := make([]TeardownStep, len(t.Steps))
	for i, s := range t.Steps {
		s.Name = textsafe.Line(s.Name, 120)
		s.Err = textsafe.Line(s.Err, 200)
		steps[i] = s
	}
	t.Steps = steps
	return t
}

// Recovery reaches one workspace's recovery snapshots through the same
// functions as 'gitbox recover'.
type Recovery interface {
	State() (*RecoveryState, error)
	Details(id string) ([]string, error)
	Restore(id string) (dest string, err error)
	Discard(id string) error
}

// RecoveryState is what the recovery screens list.
type RecoveryState struct {
	Snapshots []Snapshot // newest first
	// Interrupted are sessions of this workspace that ended without
	// finishing, in words; their work is reviewed at the next session.
	Interrupted []string
}

// Snapshot is one recovery snapshot, in words.
type Snapshot struct {
	ID      string
	When    time.Time
	Why     string // why it was taken
	Summary string // its files, size and branch
	Usable  bool   // its manifest reads; Problem says why not
	Problem string
}

// WhyInterrupted is the Why of a snapshot kept from an interrupted
// session.
const WhyInterrupted = "kept from an interrupted session"

// Outstanding is how much interrupted work the state holds: sessions
// not yet reviewed and snapshots kept from them.
func (r *RecoveryState) Outstanding() int {
	if r == nil {
		return 0
	}
	n := len(r.Interrupted)
	for _, s := range r.Snapshots {
		if s.Why == WhyInterrupted {
			n++
		}
	}
	return n
}
