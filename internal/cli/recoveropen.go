//go:build !windows

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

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
		return recoverDiff(r, key, in, stores, mgr.Path(workspace.ID{Repo: key}), env.Stdout)
	case "restore":
		abs, err := restoreSnapshot(placeOf(mgr, key, env), in, st, r.To)
		if err != nil {
			return err
		}
		sayf(env.Stdout, "restored %d files of snapshot %s (%s) to %s\n", len(in.Manifest.Files), in.ID, in.Manifest.Repo, abs)
		sayln(env.Stdout, "Nothing in the workspace was changed; compare and copy what you need.")
		return nil
	case "discard":
		return recoverDiscard(r, placeOf(mgr, key, env), in, st, env)
	}
	return fmt.Errorf("unknown recover action %q", r.Action)
}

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

// placeOf is where the copies in store key belong.
func placeOf(mgr *workspace.Manager, key string, env Env) place {
	return place{key: key, restored: filepath.Join(filepath.Dir(mgr.Root), "restored"),
		note: func(e activity.Entry) { noteActivity(mgr.StateDir, key, e, env) },
		lock: func() (func(), error) {
			if !isTrustedKey(key) {
				return mgr.Lock(workspace.ID{Repo: key})
			}
			l, err := lockTrustedStore(mgr.StateDir, key)
			if err != nil {
				return nil, err
			}
			return func() { l.Release() }, nil
		}}
}

// uiRecoveryOf is the terminal and web interfaces' view of workspace
// key's copies.
func uiRecoveryOf(mgr *workspace.Manager, key string, env Env) *uiRecovery {
	return &uiRecovery{place: placeOf(mgr, key, env), env: env,
		store: func() (*recovery.Store, error) {
			stores, err := recovery.Stores(mgr.StateDir)
			if err != nil {
				return nil, err
			}
			return stores[key], nil
		},
		interrupted: func() ([]recovery.Interrupted, error) {
			all, err := recovery.ScanJournals(mgr.StateDir)
			if err != nil {
				return nil, err
			}
			var mine []recovery.Interrupted
			for _, i := range all {
				if k, err := repoKey(i.Repo); err == nil && k == key {
					mine = append(mine, i)
				}
			}
			return mine, nil
		}}
}
