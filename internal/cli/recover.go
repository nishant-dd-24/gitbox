package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// runRecover implements `gitbox recover` (PLAN 9.12): list, show,
// restore and discard recovery snapshots. Restore writes only into a new
// directory and only from a snapshot whose every blob matches its hash;
// discard asks first.
func runRecover(opts *Options, cfg *config.Config, env Env) int {
	if opts.Recover.Action == "upload" {
		return runRecoverUpload(context.Background(), opts, cfg, env)
	}
	mgr, err := workspace.NewManager(cfg.WorkspaceRoot)
	if err == nil {
		err = recoverAction(opts.Recover, mgr, env)
	}
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitFailure
	}
	return ExitOK
}

func recoverAction(r RecoverArgs, mgr *workspace.Manager, env Env) error {
	stores, err := recovery.Stores(mgr.StateDir)
	if err != nil {
		return err
	}
	if r.Action == "list" {
		return recoverList(r.Repo, mgr, stores, env.Stdout)
	}
	key, in, err := findSnapshot(stores, r.ID)
	if err != nil {
		return err
	}
	st := stores[key]
	switch r.Action {
	case "show":
		return recoverShow(key, in, env.Stdout)
	case "diff":
		return recoverDiff(r, key, in, stores, mgr, env.Stdout)
	case "restore":
		abs, err := restoreSnapshot(mgr, key, in, st, r.To, env)
		if err != nil {
			return err
		}
		sayf(env.Stdout, "restored %d files of snapshot %s (%s) to %s\n", len(in.Manifest.Files), in.ID, in.Manifest.Repo, abs)
		sayln(env.Stdout, "Nothing in the workspace was changed; compare and copy what you need.")
		return nil
	case "discard":
		return recoverDiscard(r, key, in, st, mgr, env)
	}
	return fmt.Errorf("unknown recover action %q", r.Action)
}

// restoreSnapshot writes snapshot in into dest, or a new folder beside
// the workspaces when dest is "", and records it; it never touches the
// workspace. It returns where the files went.
func restoreSnapshot(mgr *workspace.Manager, key string, in *recovery.Info, st *recovery.Store, dest string, env Env) (string, error) {
	if in.Status != recovery.StatusOK {
		return "", fmt.Errorf("snapshot %s is %s (%s); it cannot be restored", in.ID, in.Status, in.Problem)
	}
	if dest == "" {
		parent := filepath.Join(filepath.Dir(mgr.Root), "restored")
		if err := os.MkdirAll(parent, 0o700); err != nil {
			return "", err
		}
		dest = filepath.Join(parent, key+"-"+in.ID)
	}
	abs, err := filepath.Abs(dest)
	if err != nil {
		return "", err
	}
	if err := st.Restore(in.Manifest, abs); err != nil {
		return "", fmt.Errorf("restore: %w", err)
	}
	noteActivity(mgr.StateDir, key, activity.Entry{Op: "recover-restore",
		Summary: fmt.Sprintf("Restored recovery snapshot %s into a new folder, %s.", in.ID, abs),
		Where:   activity.Local, Reversible: activity.Reversible,
		Undo: "Nothing in the workspace changed. Delete the new folder when you no longer need it."}, env)
	return abs, nil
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

func recoverList(repo string, mgr *workspace.Manager, stores map[string]*recovery.Store, w io.Writer) error {
	only := ""
	if repo != "" {
		key, err := repoKey(repo)
		if err != nil {
			return err
		}
		only = key
	}
	keys := make([]string, 0, len(stores))
	for k := range stores {
		if only == "" || k == only {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	shown := 0
	for _, k := range keys {
		all, err := stores[k].List()
		if err != nil {
			return err
		}
		if len(all) == 0 {
			continue
		}
		sayf(w, "%s\n", k)
		for i := len(all) - 1; i >= 0; i-- { // newest first
			sayf(w, "  %s\n", snapshotLine(all[i]))
			shown++
		}
	}
	if shown == 0 {
		sayln(w, "no recovery snapshots")
	}
	interrupted, err := recovery.ScanJournals(mgr.StateDir)
	if err != nil {
		return err
	}
	for _, i := range interrupted {
		if k, err := repoKey(i.Repo); only != "" && (err != nil || k != only) {
			continue
		}
		sayf(w, "interrupted session %s of %s, started %s: %d snapshots; it is reviewed at the next start of that workspace\n",
			i.Session, i.Repo, i.Started.Local().Format("2006-01-02 15:04"), len(i.Snapshots))
	}
	return nil
}

// repoKey maps "OWNER/REPO" or "default" to the key that names the
// workspace's recovery store.
func repoKey(s string) (string, error) {
	if s == workspace.DefaultName {
		return s, nil
	}
	id, err := workspace.ParseID(s)
	if err != nil {
		return "", err
	}
	return id.Repo, nil
}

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
	if len(m.Skipped) > 0 {
		notes = append(notes, fmt.Sprintf("%d left out", len(m.Skipped)))
	}
	if len(notes) > 0 {
		line += "  (" + strings.Join(notes, ", ") + ")"
	}
	return line
}

func recoverShow(key string, in *recovery.Info, w io.Writer) error {
	if in.Status != recovery.StatusOK {
		sayf(w, "snapshot %s of workspace %s is %s: %s\n", in.ID, key, strings.ToUpper(in.Status), in.Problem)
		return nil
	}
	m := in.Manifest
	sayf(w, "snapshot     %s\nworkspace    %s (%s)\nsession      %s\ntaken        %s\nreason       %s\nconsistency  %s\n",
		m.ID, key, m.Repo, m.Session, m.Created.Local().Format("2006-01-02 15:04:05"), m.Reason, m.Consistency)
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
		if e.Type == "symlink" {
			sayf(w, "  link  %s -> %s\n", textsafe.Line(e.Path, 0), textsafe.Line(e.Link, 0))
			continue
		}
		sayf(w, "  %04o  %8s  %s%s\n", e.Mode, humanBytes(e.Size), textsafe.Line(e.Path, 0), flag)
	}
	if len(m.Skipped) > 0 {
		sayf(w, "left out      %d\n", len(m.Skipped))
		for _, s := range m.Skipped {
			sayf(w, "  %s: %s\n", textsafe.Line(s.Path, 0), textsafe.Line(s.Reason, 0))
		}
	}
	return nil
}

func recoverDiscard(r RecoverArgs, key string, in *recovery.Info, st *recovery.Store, mgr *workspace.Manager, env Env) error {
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
	noteActivity(mgr.StateDir, key, activity.Entry{Op: "recover-discard",
		Summary: fmt.Sprintf("Discarded recovery snapshot %s.", in.ID),
		Where:   activity.Local, Reversible: activity.No,
		Undo: "A discarded snapshot cannot be brought back."}, env)
	// Unreferenced file contents are removed only when no session of
	// the workspace is running (the store's rule).
	release, err := mgr.Lock(workspace.ID{Repo: key})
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
