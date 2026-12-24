package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// place is where the recovery copies of one project belong: a workspace,
// a repository in Trusted Mode, or a project in Managed Mode.
type place struct {
	key      string // names its store, and folders with restored copies
	restored string // the folder that restored copies get a new folder in
	// note adds to the project's activity history.
	note func(activity.Entry)
	// lock keeps sessions of the project out while contents that no copy
	// needs any more are removed: a running session writes contents
	// before the copy that names them.
	lock func() (release func(), err error)
}

// restoreSnapshot writes snapshot in into dest, or a new folder in
// p.restored when dest is "", and records it; it never touches the
// project. It returns where the files went.
func restoreSnapshot(p place, in *recovery.Info, st *recovery.Store, dest string) (string, error) {
	if in.Status != recovery.StatusOK {
		return "", fmt.Errorf("snapshot %s is %s (%s); it cannot be restored", in.ID, in.Status, in.Problem)
	}
	if dest == "" {
		if err := os.MkdirAll(p.restored, 0o700); err != nil {
			return "", err
		}
		dest = filepath.Join(p.restored, strings.ReplaceAll(p.key, ":", "-")+"-"+in.ID)
	}
	abs, err := filepath.Abs(dest)
	if err != nil {
		return "", err
	}
	if err := st.Restore(in.Manifest, abs); err != nil {
		return "", fmt.Errorf("restore: %w", err)
	}
	if isTrustedKey(p.key) {
		// A Trusted repository has no workspace activity log.
		return abs, nil
	}
	p.note(activity.Entry{Op: "recover-restore",
		Summary: fmt.Sprintf("Restored recovery snapshot %s into a new folder, %s.", in.ID, abs),
		Where:   activity.Local, Reversible: activity.Reversible,
		Undo: "Nothing in the workspace changed. Delete the new folder when you no longer need it."})
	return abs, nil
}

func isTrustedKey(k string) bool { return strings.HasPrefix(k, recovery.TrustedPrefix) }

func snapshotLine(in recovery.Info) string {
	if in.Status != recovery.StatusOK {
		return fmt.Sprintf("%s  %s  %s", in.ID, strings.ToUpper(in.Status), in.Problem)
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
	at := textsafe.Line(m.Branch, 0)
	if m.BaseCommit != "" {
		if at == "" {
			at = "detached"
		}
		at += "@" + m.BaseCommit[:12]
	}
	line := fmt.Sprintf("%s  %-11s %-11s %d files, %s", m.ID, m.Reason, m.Consistency, len(m.Files), humanBytes(size))
	if at != "" {
		line += "  " + at
	}
	var notes []string
	if sensitive > 0 {
		notes = append(notes, fmt.Sprintf("%d sensitive", sensitive))
	}
	if n := unsavedIn(m); n > 0 {
		notes = append(notes, fmt.Sprintf("%d as typed, not saved in Visual Studio", n))
	}
	if len(m.Skipped) > 0 {
		notes = append(notes, fmt.Sprintf("%d left out", len(m.Skipped)))
	}
	if len(m.Changing) > 0 {
		notes = append(notes, fmt.Sprintf("%d kept changing while copied", len(m.Changing)))
	}
	if len(notes) > 0 {
		line += "  (" + strings.Join(notes, ", ") + ")"
	}
	return line
}

// unsavedIn is how many files m holds as an editor had them, unsaved.
func unsavedIn(m *recovery.Manifest) (n int) {
	for _, e := range m.Files {
		if e.Unsaved {
			n++
		}
	}
	return n
}

func recoverShow(key string, in *recovery.Info, w io.Writer) error {
	if in.Status != recovery.StatusOK {
		sayf(w, "snapshot %s of workspace %s is %s: %s\n", in.ID, key, strings.ToUpper(in.Status), in.Problem)
		return nil
	}
	m := in.Manifest
	where := fmt.Sprintf("workspace    %s (%s)", key, m.Repo)
	if isTrustedKey(key) {
		where = fmt.Sprintf("repository   %s (Trusted Mode)", textsafe.Line(m.Repo, 0))
	}
	sayf(w, "snapshot     %s\n%s\nsession      %s\ntaken        %s\nreason       %s\nconsistency  %s\n",
		m.ID, where, m.Session, m.Created.Local().Format("2006-01-02 15:04:05"), m.Reason, m.Consistency)
	if m.BaseCommit != "" {
		sayf(w, "base commit  %s\n", m.BaseCommit)
	}
	if m.Branch != "" {
		sayf(w, "branch       %s\n", textsafe.Line(m.Branch, 0))
	}
	sayf(w, "files        %d\n", len(m.Files))
	for _, e := range m.Files {
		flag := ""
		if e.Sensitive {
			flag = "  [sensitive]"
		}
		if e.Unsaved {
			flag += "  [as typed, not saved in Visual Studio]"
		}
		if e.Type == "symlink" {
			sayf(w, "  link  %s -> %s\n", textsafe.Line(e.Path, 0), textsafe.Line(e.Link, 0))
			continue
		}
		sayf(w, "  %04o  %8s  %s%s\n", e.Mode, humanBytes(e.Size), textsafe.Line(e.Path, 0), flag)
	}
	if len(m.Changing) > 0 {
		sayf(w, "kept changing while copied  %d (each copied up to three times; the last copy is kept)\n", len(m.Changing))
		for _, p := range m.Changing {
			sayf(w, "  %s\n", textsafe.Line(p, 0))
		}
	}
	if m.NoTyping != "" {
		sayf(w, "not saved in Visual Studio, and perhaps missing here: %s\n", textsafe.Line(m.NoTyping, 0))
	}
	if len(m.Skipped) > 0 {
		sayf(w, "left out      %d\n", len(m.Skipped))
		for _, s := range m.Skipped {
			sayf(w, "  %s: %s\n", textsafe.Line(s.Path, 0), textsafe.Line(s.Reason, 0))
		}
	}
	return nil
}

func recoverDiscard(r RecoverArgs, p place, in *recovery.Info, st *recovery.Store, env Env) error {
	if !r.Yes {
		what := in.Status
		if in.Manifest != nil {
			what = fmt.Sprintf("%d files from %s", len(in.Manifest.Files), in.Manifest.Repo)
		}
		sayf(env.Stdout, "Discard recovery snapshot %s (%s)? This cannot be undone.\nType the snapshot id to confirm: ", in.ID, what)
		line, err := bufio.NewReader(env.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if strings.TrimSpace(line) != in.ID {
			return errors.New("not confirmed; nothing was discarded")
		}
	}
	if err := st.Discard(in.Session, in.ID); err != nil {
		return err
	}
	sayf(env.Stdout, "discarded snapshot %s\n", in.ID)
	p.note(activity.Entry{Op: "recover-discard",
		Summary: fmt.Sprintf("Discarded recovery snapshot %s.", in.ID),
		Where:   activity.Local, Reversible: activity.No,
		Undo: "A discarded snapshot cannot be brought back."})
	// Unreferenced file contents are removed only when no session of
	// the workspace, or of the Trusted folder, is running (the store's
	// rule: a running session writes contents before their snapshot).
	release, err := p.lock()
	if err != nil {
		sayf(env.Stdout, "its files' contents are removed later: %v\n", err)
		return nil
	}
	defer release()
	if _, err := st.GC(); err != nil {
		return fmt.Errorf("removing unused contents: %w", err)
	}
	return nil
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// findSnapshot looks for id in every workspace's store.
func findSnapshot(stores map[string]*recovery.Store, id string) (string, *recovery.Info, error) {
	var key string
	var found *recovery.Info
	for k, s := range stores {
		in, err := s.Find(id)
		if err != nil {
			return "", nil, err
		}
		if in == nil {
			continue
		}
		if found != nil {
			return "", nil, fmt.Errorf("snapshot id %s is in more than one workspace", id)
		}
		key, found = k, in
	}
	if found == nil {
		return "", nil, fmt.Errorf("no recovery snapshot %s (see 'gitbox recover list')", id)
	}
	return key, found, nil
}
