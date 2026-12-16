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
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/trusted"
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
		if opts.ModeName() == ModeTrusted {
			err = recoverListTrusted(opts.TrustedPath, mgr, env.Stdout)
		} else {
			err = recoverAction(opts.Recover, mgr, env)
		}
	}
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitFailure
	}
	return ExitOK
}

func recoverAction(r RecoverArgs, mgr *workspace.Manager, env Env) error {
	stores, err := recovery.AllStores(mgr.StateDir)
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
		if isTrustedKey(key) || isTrustedKey(withKey(stores, r.With)) {
			return fmt.Errorf("snapshot %s is a copy of a repository on this computer (Trusted Mode); restore it into a new folder and compare it there with your own tools", in.ID)
		}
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
		dest = filepath.Join(parent, strings.ReplaceAll(key, ":", "-")+"-"+in.ID)
	}
	abs, err := filepath.Abs(dest)
	if err != nil {
		return "", err
	}
	if err := st.Restore(in.Manifest, abs); err != nil {
		return "", fmt.Errorf("restore: %w", err)
	}
	if isTrustedKey(key) {
		// A Trusted repository has no workspace activity log.
		return abs, nil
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

func isTrustedKey(k string) bool { return strings.HasPrefix(k, recovery.TrustedPrefix) }

// trustedRepoOf is the folder a Trusted store's newest readable copy
// was taken of.
func trustedRepoOf(all []recovery.Info) string {
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Manifest != nil && all[i].Manifest.Repo != "" {
			return all[i].Manifest.Repo
		}
	}
	return "a repository on this computer"
}

// withKey is the store key of the snapshot named by --with, or "".
func withKey(stores map[string]*recovery.Store, id string) string {
	if id == "" {
		return ""
	}
	k, _, err := findSnapshot(stores, id)
	if err != nil {
		return ""
	}
	return k
}

// recoverListTrusted lists the recovery copies of the repository at
// path (`gitbox recover list --mode trusted PATH`). It only reads: the
// repository is opened with Trusted Mode's checks, never locked, and no
// store is made for it.
func recoverListTrusted(path string, mgr *workspace.Manager, w io.Writer) error {
	home, _ := os.UserHomeDir()
	r, err := trusted.Open(path, trusted.Places{Home: home, WorkspaceRoot: mgr.Root, StateDir: mgr.StateDir})
	if err != nil {
		return err
	}
	defer r.Close()
	key := recovery.TrustedKey(r.Dev, r.Ino, r.Path)
	shown := 0
	if recovery.TrustedStoreExists(mgr.StateDir, key) {
		st, err := recovery.OpenTrusted(mgr.StateDir, key)
		if err != nil {
			return err
		}
		all, err := st.List()
		if err != nil {
			return err
		}
		if len(all) > 0 {
			sayf(w, "%s\n", textsafe.Line(r.Path, 0))
		}
		for i := len(all) - 1; i >= 0; i-- { // newest first
			sayf(w, "  %s\n", snapshotLine(all[i]))
			shown++
		}
	}
	if shown == 0 {
		sayf(w, "no recovery copies of %s; copies of it from before it was moved or replaced are listed by 'gitbox recover list'\n", textsafe.Line(r.Path, 0))
	}
	interrupted, err := recovery.ScanJournals(mgr.StateDir)
	if err != nil {
		return err
	}
	for _, i := range interrupted {
		if i.Mode != runtimedir.ModeTrusted || i.Repo != r.Path {
			continue
		}
		sayf(w, "interrupted session %s, started %s: %d copies; it is reviewed at the next start\n",
			i.Session, i.Started.Local().Format("2006-01-02 15:04"), len(i.Snapshots))
	}
	return nil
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
		if isTrustedKey(k) {
			// Named by the folder it copied, as it was then.
			sayf(w, "%s (Trusted Mode)\n", textsafe.Line(trustedRepoOf(all), 0))
		} else {
			sayf(w, "%s\n", k)
		}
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
	if len(m.Changing) > 0 {
		notes = append(notes, fmt.Sprintf("%d kept changing while copied", len(m.Changing)))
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
	// the workspace, or of the Trusted folder, is running (the store's
	// rule: a running session writes contents before their snapshot).
	var release func()
	if isTrustedKey(key) {
		l, err := lockTrustedStore(mgr.StateDir, key)
		if err != nil {
			sayf(env.Stdout, "its files' contents are removed later: %v\n", err)
			return nil
		}
		release = func() { l.Release() }
	} else {
		r, err := mgr.Lock(workspace.ID{Repo: key})
		if err != nil {
			sayf(env.Stdout, "its files' contents are removed later: %v\n", err)
			return nil
		}
		release = r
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

// lockTrustedStore takes the lock that a Trusted session of the store's
// folder holds. A store whose folder is no longer in the registry is not
// locked: a later open of the same folder would write to it without
// Gitbox knowing which lock to wait for, so its contents are kept.
func lockTrustedStore(stateDir, key string) (*trusted.Lock, error) {
	g := trusted.Registry{StateDir: stateDir}
	entries, err := g.Entries()
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if recovery.TrustedPrefix+recovery.TrustedKey(e.Dev, e.Ino, e.Path) == key {
			return g.LockEntry(e)
		}
	}
	return nil, errors.New("the folder it was taken from is no longer known to Gitbox, so its contents are kept")
}
