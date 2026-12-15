package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/textdiff"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

const (
	diffFileLimit  = 1 << 20 // bytes read from each side of one file
	diffLinesLimit = 2000    // diff lines shown for one file
)

// recoverDiff implements `gitbox recover diff` (PLAN 12.6): what differs
// between a snapshot and the workspace now, or another snapshot, with a
// line diff of text files. It only reads. Everything it prints from the
// files passes through textsafe, so a file cannot act on the terminal.
func recoverDiff(r RecoverArgs, key string, in *recovery.Info, stores map[string]*recovery.Store, mgr *workspace.Manager, w io.Writer) error {
	if in.Status != recovery.StatusOK {
		return fmt.Errorf("snapshot %s is %s (%s); it cannot be compared", in.ID, in.Status, in.Problem)
	}
	a := in.Manifest
	st := stores[key]
	var (
		changes []recovery.Change
		other   string
		readB   func(c recovery.Change) ([]byte, bool, error)
	)
	if r.With != "" {
		key2, in2, err := findSnapshot(stores, r.With)
		if err != nil {
			return err
		}
		if in2.Status != recovery.StatusOK {
			return fmt.Errorf("snapshot %s is %s (%s); it cannot be compared", in2.ID, in2.Status, in2.Problem)
		}
		st2 := stores[key2]
		changes = recovery.CompareSnapshots(a, in2.Manifest)
		other = "snapshot " + in2.ID
		sayf(w, "snapshot %s (%s) compared with snapshot %s (%s)\n", a.ID, key, in2.ID, key2)
		readB = func(c recovery.Change) ([]byte, bool, error) { return st2.ReadBlob(c.B, diffFileLimit) }
	} else {
		path := mgr.Path(workspace.ID{Repo: key})
		var err error
		changes, err = recovery.CompareWorkspace(a, path)
		if err != nil {
			return err
		}
		other = "workspace"
		sayf(w, "snapshot %s compared with the workspace %s\n", a.ID, path)
		readB = func(c recovery.Change) ([]byte, bool, error) {
			return recovery.ReadWorkspaceFile(path, c.Path, diffFileLimit)
		}
	}
	same := 0
	var shown []recovery.Change
	for _, c := range changes {
		if c.Kind == recovery.Same {
			same++
			continue
		}
		line := fmt.Sprintf("  %-8s %s", c.Kind, textsafe.Line(c.Path, 0))
		if c.Detail != "" {
			line += " (" + textsafe.Line(c.Detail, 0) + ")"
		}
		sayln(w, line)
		shown = append(shown, c)
	}
	switch {
	case len(shown) == 0:
		sayf(w, "  no differences in the snapshot's %d files\n", len(changes))
	case same > 0:
		sayf(w, "  %d other files are the same\n", same)
	}
	if r.With == "" {
		sayln(w, "  (files created in the workspace after the snapshot are not listed)")
	}
	if r.Files {
		return nil
	}
	for _, c := range shown {
		if c.Kind != recovery.Changed && c.Kind != recovery.Missing && c.Kind != recovery.Added {
			continue
		}
		if (c.A != nil && c.A.Type != "file") || (c.B != nil && c.B.Type != "file") {
			continue // links: the list above says enough
		}
		name := textsafe.Line(c.Path, 0)
		sayf(w, "\n--- snapshot %s/%s\n+++ %s/%s\n", a.ID, name, other, name)
		if (c.A != nil && c.A.Sensitive) || (c.B != nil && c.B.Sensitive) || recovery.Sensitive(c.Path) {
			if !r.Sensitive {
				sayln(w, "(a sensitive file; its contents are shown only with --sensitive)")
				continue
			}
		}
		var da, db []byte
		okA, okB := true, true
		var err error
		if c.A != nil {
			if da, okA, err = st.ReadBlob(c.A, diffFileLimit); err != nil {
				sayf(w, "(the snapshot's copy cannot be read: %s)\n", textsafe.Line(err.Error(), 0))
				continue
			}
		}
		if c.B != nil || c.Kind == recovery.Changed {
			if db, okB, err = readB(c); err != nil {
				sayf(w, "(the %s's copy cannot be read: %s)\n", other, textsafe.Line(err.Error(), 0))
				continue
			}
		}
		if !okA || !okB {
			sayf(w, "(larger than %d KiB; not compared line by line)\n", diffFileLimit>>10)
			continue
		}
		lines, ok := textdiff.Unified(da, db, 3)
		if !ok {
			sayln(w, "(not text, or too long to compare line by line)")
			continue
		}
		for i, l := range lines {
			if i == diffLinesLimit {
				sayf(w, "(%d more lines not shown)\n", len(lines)-i)
				break
			}
			sayln(w, textsafe.Line(strings.TrimSuffix(l, "\n"), textsafe.MaxText))
		}
	}
	return nil
}
