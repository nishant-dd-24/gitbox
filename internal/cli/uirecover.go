package cli

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/tui"
)

// uiRecovery gives the terminal interface one workspace's recovery
// snapshots (PLAN 15.4) through the same functions as 'gitbox recover':
// what it restores, discards and records is what the command does.
type uiRecovery struct {
	place place
	env   Env // Stderr is the TUI's notes
	// store is the workspace's store, or nil while it has none.
	store func() (*recovery.Store, error)
	// interrupted are its sessions that ended without finishing.
	interrupted func() ([]recovery.Interrupted, error)
	// session, when set, is the one that works in the folder where an
	// interrupted session left off: only the copy it began with is news.
	session string
}

// whyWords says why a snapshot was taken.
var whyWords = map[string]string{
	recovery.ReasonSessionStart: "taken when a session started",
	recovery.ReasonSessionEnd:   "taken when a session ended",
	recovery.ReasonPeriodic:     "taken during a session",
	recovery.ReasonInterrupted:  tui.WhyInterrupted,
	recovery.ReasonBeforeGitOp:  "taken before a Git operation",
}

// beforeWords says what a copy was made before, where it is known.
func beforeWords(m *recovery.Manifest) string {
	files := func(n int) string {
		if n == 1 {
			return "1 file"
		}
		return fmt.Sprintf("%d files", n)
	}
	switch m.Action {
	case gitop.OpDiscard:
		return "before you undid changes to " + files(len(m.Chosen))
	case "bring-files":
		return "before you brought back " + files(len(m.Chosen))
	case "put-back":
		return "before you brought back what was not saved in " + files(len(m.Chosen))
	case gitop.OpResolve:
		return "before you chose what to keep in " + files(len(m.Chosen))
	case gitop.OpPull:
		return "before you got the latest"
	case gitop.OpMerge:
		return "before you combined your work with other work"
	case gitop.OpFinish:
		return "before you finished combining"
	case gitop.OpAbort:
		return "before you went back to before combining"
	case gitop.OpReset:
		return "before you went back to an earlier checkpoint"
	case gitop.OpRevert:
		return "before you undid a checkpoint"
	case gitop.OpBringBack:
		return "before you brought back work from elsewhere"
	case gitop.OpCommit:
		return "before you saved a checkpoint"
	}
	return ""
}

func (u *uiRecovery) State() (*tui.RecoveryState, error) {
	st, err := u.store()
	if err != nil {
		return nil, err
	}
	out := &tui.RecoveryState{}
	if st != nil {
		all, err := st.List()
		if err != nil {
			return nil, err
		}
		for i := len(all) - 1; i >= 0; i-- { // newest first
			s := uiSnapshot(all[i])
			if m := all[i].Manifest; u.session != "" && s.Why == tui.WhyInterrupted && m.Session != u.session {
				s.Why = "taken after a session was cut off"
			}
			out.Snapshots = append(out.Snapshots, s)
		}
	}
	interrupted, err := u.interrupted()
	if err != nil {
		return nil, err
	}
	for _, i := range interrupted {
		line := fmt.Sprintf("A session that started %s ended without finishing; it recorded %d snapshots.",
			i.Started.Local().Format("2006-01-02 15:04"), len(i.Snapshots))
		if i.Torn || i.Dirty {
			line += " Its cleanup did not finish."
		}
		out.Interrupted = append(out.Interrupted, line+" Gitbox reviews it the next time a full session of this workspace starts, and keeps its work.")
	}
	return out, nil
}

func uiSnapshot(in recovery.Info) tui.Snapshot {
	if in.Status != recovery.StatusOK {
		return tui.Snapshot{ID: in.ID, Problem: in.Status + ": " + textsafe.Line(in.Problem, 0)}
	}
	m := in.Manifest
	var size int64
	sensitive := 0
	for _, e := range m.Files {
		size += e.Size
		if e.Sensitive {
			sensitive++
		}
	}
	files := "files"
	if len(m.Files) == 1 {
		files = "file"
	}
	sum := fmt.Sprintf("%d %s, %s", len(m.Files), files, humanBytes(size))
	if b := textsafe.Line(m.Branch, 0); b != "" {
		sum += ", " + b
	}
	var notes []string
	if sensitive > 0 {
		notes = append(notes, fmt.Sprintf("%d look like secrets", sensitive))
	}
	if n := unsavedIn(m); n > 0 {
		notes = append(notes, fmt.Sprintf("%d as typed, not saved in Visual Studio", n))
	}
	if len(m.Skipped) > 0 {
		notes = append(notes, fmt.Sprintf("%d left out", len(m.Skipped)))
	}
	if len(notes) > 0 {
		sum += " (" + strings.Join(notes, ", ") + ")"
	}
	why := beforeWords(m)
	if why == "" {
		why = whyWords[m.Reason]
	}
	if why == "" {
		why = textsafe.Line(m.Reason, 0)
	}
	return tui.Snapshot{ID: m.ID, When: m.Created, Why: why, Summary: sum, Usable: true}
}

// find looks only in this workspace's store: the screen never reaches
// another workspace's snapshots.
func (u *uiRecovery) find(id string) (*recovery.Store, *recovery.Info, error) {
	st, err := u.store()
	if err != nil {
		return nil, nil, err
	}
	if st == nil {
		return nil, nil, fmt.Errorf("no recovery snapshot %s in this workspace", id)
	}
	in, err := st.Find(id)
	if err != nil {
		return nil, nil, err
	}
	if in == nil {
		return nil, nil, fmt.Errorf("no recovery snapshot %s in this workspace", id)
	}
	return st, in, nil
}

func (u *uiRecovery) Details(id string) ([]string, error) {
	_, in, err := u.find(id)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := recoverShow(u.place.key, in, &b); err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimRight(b.String(), "\n"), "\n"), nil
}

func (u *uiRecovery) Restore(id string) (string, error) {
	st, in, err := u.find(id)
	if err != nil {
		return "", err
	}
	return restoreSnapshot(u.place, in, st, "")
}

// Discard discards a snapshot the screen confirmed: the user typed the
// end of its id there.
func (u *uiRecovery) Discard(id string) error {
	st, in, err := u.find(id)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	env := u.env
	env.Stdout = &out
	if err := recoverDiscard(RecoverArgs{Yes: true}, u.place, in, st, env); err != nil {
		return err
	}
	// What it says beyond "discarded" (contents removed later) is a note.
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if l != "" && !strings.HasPrefix(l, "discarded snapshot ") {
			sayf(u.env.Stderr, "%s\n", l)
		}
	}
	return nil
}
