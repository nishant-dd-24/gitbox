//go:build !windows

package trusted

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/recovery"
)

// Snapshotter takes recovery snapshots of a native repository (D-075):
// when a Trusted session starts, before every operation that may write,
// and when it ends. Local only, and independent of sign-in.
type Snapshotter struct {
	Repo    *Repo
	Store   *recovery.Store
	Self    string // the gitbox binary
	Session string // the session id, 16 hex digits
	BootID  string
	// Journal, when set, records each snapshot (PLAN 9.10).
	Journal *recovery.Journal
	// ListTimeout bounds the file list; 0 is two minutes.
	ListTimeout time.Duration

	mu   sync.Mutex
	last string // tree digest of the last snapshot
}

// OpenSnapshotter opens r's store under stateDir.
func OpenSnapshotter(r *Repo, stateDir, self, session, bootID string) (*Snapshotter, error) {
	s, err := recovery.OpenTrusted(stateDir, recovery.TrustedKey(r.Dev, r.Ino, r.Path))
	if err != nil {
		return nil, err
	}
	return &Snapshotter{Repo: r, Store: s, Self: self, Session: session, BootID: bootID}, nil
}

// Take lists and copies the repository and commits a snapshot, unless
// nothing changed since the last one. It returns nil, nil then. Each
// file that kept changing while it was copied is named in the manifest.
func (s *Snapshotter) Take(ctx context.Context, reason string) (*recovery.Manifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Repo.Moved() {
		return nil, fmt.Errorf("%s is no longer the folder Gitbox opened", s.Repo.Path)
	}
	raw, err := s.list(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing %s: %w", s.Repo.Path, err)
	}
	l, err := recovery.ParseList(raw)
	if err != nil {
		return nil, fmt.Errorf("the file list of %s: %w", s.Repo.Path, err)
	}
	m, err := recovery.Capture(s.Store, s.Repo.Path, l.Files, recovery.CaptureOptions{Recheck: true})
	if err != nil {
		return nil, err
	}
	if len(m.Files) == 0 {
		return nil, nil
	}
	digest := recovery.TreeDigest(m.Files)
	if digest == s.last && len(m.Changing) == 0 {
		return nil, nil
	}
	// The user's tools may write at any moment: never "complete".
	m.Repo, m.Session, m.Reason, m.Consistency = s.Repo.Path, s.Session, reason, recovery.BestEffort
	m.BaseCommit, m.Branch, m.BootID = l.Commit, l.Branch, s.BootID
	if err := s.Store.Commit(m); err != nil {
		return nil, err
	}
	s.last = digest
	if s.Journal != nil {
		// A journal that cannot be written does not undo the snapshot.
		s.Journal.Append(recovery.Record{Type: recovery.JournalSnapshot, Snapshot: m.ID})
	}
	return m, nil
}

// BeforeWrite is Native.BeforeWrite: a snapshot before an operation that
// may change the repository. Any failure refuses the operation.
func (s *Snapshotter) BeforeWrite(ctx context.Context, name string) error {
	_, err := s.Take(ctx, recovery.ReasonBeforeGitOp)
	return err
}

// list runs `gitbox __snaplist --native PATH` as the user's Git.
func (s *Snapshotter) list(ctx context.Context) ([]byte, error) {
	t := s.ListTimeout
	if t == 0 {
		t = 2 * time.Minute
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	c := exec.CommandContext(ctx, s.Self, "__snaplist", "--native", s.Repo.Path)
	c.Dir = s.Repo.Path
	c.Env = NativeEnv(os.Environ())
	var out bytes.Buffer
	var errb strings.Builder
	lim := &capped{w: &out, n: recovery.MaxListBytes}
	c.Stdout, c.Stderr = lim, &capped{w: &errb, n: 4096}
	err := c.Run()
	switch {
	case parent.Err() != nil:
		return nil, fmt.Errorf("the file list was stopped: %w", parent.Err())
	case ctx.Err() != nil:
		return nil, fmt.Errorf("the file list took longer than %s", t)
	case err != nil:
		return nil, fmt.Errorf("%v: %s", err, strings.TrimSpace(errb.String()))
	case lim.over:
		return nil, fmt.Errorf("the file list is larger than %d bytes", recovery.MaxListBytes)
	}
	return out.Bytes(), nil
}
