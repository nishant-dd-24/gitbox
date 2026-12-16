package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/cgroup"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/logx"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// Recovery snapshots (D-021, D-045, D-046; PLAN 9.6–9.8). The file list
// is made inside a second sandbox that sees the workspace read-only and
// has no network, no sockets and no terminal; the host then copies the
// listed files into the recovery store without following a link.

const (
	// listerTimeout bounds one run of the lister sandbox.
	listerTimeout = 60 * time.Second
	// snapshotStepTimeout bounds the session-end snapshot as a cleanup
	// step: the lister, then copying at most 200 MiB.
	snapshotStepTimeout = 150 * time.Second
	maxListerStderr     = 4096
	// periodicSnapshotEvery is how often the workspace is copied while
	// the command runs (D-046).
	periodicSnapshotEvery = config.DefaultSnapshotInterval
)

// snapshotter takes the recovery snapshots of one session.
type snapshotter struct {
	backend   backend.SessionBackend
	cg        *cgroup.Session // nil when the backend applies limits
	store     *recovery.Store
	workspace string // host path
	repo      string // OWNER/REPO or "default", recorded in manifests
	session   string
	runDir    string            // the session's runtime directory
	journal   *recovery.Journal // nil without one
	log       *logx.Logger
	// template is the session's launch; each lister run copies it.
	template backend.Launch

	mu   sync.Mutex // one snapshot at a time
	runs int
	last string // tree digest of this session's last snapshot
}

// take lists and copies the workspace and commits a snapshot of this
// session. It returns nil, nil when there is nothing new to keep.
func (s *snapshotter) take(ctx context.Context, reason, consistency string) (*recovery.Manifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, digest, err := s.snapshot(ctx, s.session, reason, consistency, s.last)
	if err != nil || m == nil {
		return nil, err
	}
	s.last = digest
	if s.journal != nil {
		if err := s.journal.Append(recovery.Record{Type: recovery.JournalSnapshot, Snapshot: m.ID}); err != nil {
			s.log.Errorf("session journal: %v", err)
		}
	}
	return m, nil
}

// snapshot lists and copies the workspace and commits it as a snapshot
// of session, unless the workspace has no files or its tree digest is
// prev. It returns the digest either way. The caller holds s.mu.
func (s *snapshotter) snapshot(ctx context.Context, session, reason, consistency, prev string) (*recovery.Manifest, string, error) {
	raw, err := s.list(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("listing the workspace: %w", err)
	}
	l, err := recovery.ParseList(raw)
	if err != nil {
		return nil, "", fmt.Errorf("the workspace's file list: %w", err)
	}
	m, err := recovery.Capture(s.store, s.workspace, l.Files, recovery.CaptureOptions{})
	if err != nil {
		return nil, "", err
	}
	if len(m.Files) == 0 {
		return nil, "", nil
	}
	digest := recovery.TreeDigest(m.Files)
	if digest == prev {
		return nil, digest, nil
	}
	m.Repo, m.Session, m.Reason, m.Consistency = s.repo, session, reason, consistency
	m.BaseCommit, m.Branch, m.BootID = l.Commit, l.Branch, bootID()
	if err := s.store.Commit(m); err != nil {
		return nil, "", err
	}
	return m, digest, nil
}

// list runs `gitbox __snaplist` in a sandbox and returns what it wrote.
func (s *snapshotter) list(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, listerTimeout)
	defer cancel()
	s.runs++
	l := s.template
	l.ID = fmt.Sprintf("%s-list%d", s.session, s.runs)
	l.RunDir = filepath.Join(s.runDir, fmt.Sprintf("list%d", s.runs))
	if err := os.Mkdir(l.RunDir, 0o700); err != nil {
		return nil, err
	}
	defer os.RemoveAll(l.RunDir)
	l.WorkspaceReadOnly = true
	l.Sockets, l.Forward, l.PTY, l.Debugging = nil, nil, false, false
	l.Env = backend.SandboxEnv(s.session, l.Env["SHELL"], "", nil)
	l.Command = []string{s.backend.Identity().InsideBinary, "__snaplist"}
	if s.cg != nil {
		l.Cgroup = s.cg.Dir()
	}

	null, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	defer null.Close()
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer outR.Close()
	errR, errW, err := os.Pipe()
	if err != nil {
		outW.Close()
		return nil, err
	}
	defer errR.Close()
	l.Stdin, l.Stdout, l.Stderr = null, outW, errW
	sb, err := s.backend.Start(ctx, l)
	outW.Close()
	errW.Close()
	if err != nil {
		return nil, err
	}
	out, errOut := make(chan capped, 1), make(chan capped, 1)
	go func() { out <- readCapped(outR, recovery.MaxListBytes) }()
	go func() { errOut <- readCapped(errR, maxListerStderr) }()
	code, runErr := s.runLister(ctx, sb)
	if terr := sb.Terminate(); terr != nil {
		runErr = errors.Join(runErr, fmt.Errorf("the lister's sandbox was not confirmed gone: %w", terr))
	}
	o, e := <-out, <-errOut
	if runErr != nil {
		return nil, runErr
	}
	if code != 0 {
		return nil, fmt.Errorf("the lister exited with status %d: %s", code, textsafe.Line(strings.TrimSpace(string(e.b)), 300))
	}
	if o.over {
		return nil, fmt.Errorf("the file list is larger than %d bytes", recovery.MaxListBytes)
	}
	return o.b, nil
}

// runLister verifies the lister's sandbox, lets it run and waits for it
// within the context's deadline.
func (s *snapshotter) runLister(ctx context.Context, sb backend.Sandbox) (int, error) {
	if s.cg != nil {
		if in, err := s.cg.Contains(sb.PID()); err != nil || !in {
			return -1, fmt.Errorf("the lister's sandbox did not start in the session cgroup (%v)", err)
		}
	}
	findings, err := sb.Verify()
	if err != nil {
		return -1, fmt.Errorf("the lister's sandbox did not pass verification: %w\n%s", err, backend.Describe(findings))
	}
	if err := sb.Proceed(); err != nil {
		return -1, err
	}
	type result struct {
		code int
		err  error
	}
	done := make(chan result, 1)
	go func() {
		c, err := sb.Wait()
		done <- result{c, err}
	}()
	select {
	case r := <-done:
		return r.code, r.err
	case <-ctx.Done():
		// The caller terminates the sandbox; Wait then returns.
		return -1, fmt.Errorf("the lister did not finish: %w", context.Cause(ctx))
	}
}

type capped struct {
	b    []byte
	over bool
}

// readCapped reads r to its end, keeping at most n bytes, so the writer
// is never blocked by a reader that stopped.
func readCapped(r io.Reader, n int) capped {
	var buf bytes.Buffer
	k, _ := io.CopyN(&buf, r, int64(n)+1)
	if k <= int64(n) {
		return capped{b: buf.Bytes()}
	}
	_, _ = io.Copy(io.Discard, r)
	return capped{b: buf.Bytes()[:n], over: true}
}

// bootID identifies this boot of the host, so a later start can tell an
// interrupted session from one that ended with a power loss (D-046).
// BootID identifies this boot of the host (D-046), "" when unknown.
func BootID() string { return bootID() }

func bootID() string {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	id := strings.TrimSpace(string(b))
	if len(id) != 36 {
		return ""
	}
	return id
}

// periodic takes a snapshot every period while ctx lasts. Its files may
// come from slightly different moments, since the command keeps running
// (consistency best-effort); one equal to the previous is not written.
// Failures are logged, not printed, because the session may own the
// terminal. It returns the function that stops it and waits for a
// snapshot in progress to end.
func (s *snapshotter) periodic(ctx context.Context, every time.Duration) func() error {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			m, err := s.take(ctx, recovery.ReasonPeriodic, recovery.BestEffort)
			switch {
			case ctx.Err() != nil:
				return
			case err != nil:
				s.log.Errorf("periodic recovery snapshot: %v", err)
			case m != nil:
				s.log.Infof("recovery snapshot %s (periodic): %d files, %d left out", m.ID, len(m.Files), len(m.Skipped))
			}
		}
	}()
	return func() error {
		cancel()
		<-done
		return nil
	}
}

// openJournal starts the session's journal (PLAN 9.10). Without one the
// session still runs, but if it is interrupted the next start cannot
// tell; the user is told.
func openJournal(p Params, stateDir, id string, wid workspace.ID, log *logx.Logger) *recovery.Journal {
	if p.Upload != nil || p.GitOp != nil || p.Courier != nil {
		return nil // nothing of the user's runs; there is nothing to recover
	}
	j, err := recovery.OpenJournal(stateDir, id)
	if err == nil {
		err = j.Append(recovery.Record{Type: recovery.JournalStart, Repo: wid.String(), Mode: runtimedir.ModeIsolated, BootID: bootID(), PID: os.Getpid()})
		if err != nil {
			j.Discard()
		}
	}
	if err != nil {
		log.Errorf("session journal: %v", err)
		fmt.Fprintf(p.Stderr, "gitbox: if this session is interrupted, the next start will not notice it: %s\n", textsafe.Line(err.Error(), 300))
		return nil
	}
	return j
}

// newSnapshotter opens the workspace's recovery store. Without one the
// session still runs: its work stays in the workspace, and the user is
// told that no recovery copies will be kept.
func newSnapshotter(p Params, stateDir string, wid workspace.ID, wsPath, id, runDir string, cg *cgroup.Session, j *recovery.Journal, log *logx.Logger) *snapshotter {
	if p.Upload != nil || p.Transfer != nil || p.Courier != nil || (p.GitOp != nil && !p.GitOp.Write) {
		return nil
	}
	if p.Config != nil && !p.Config.Recovery.Enabled {
		log.Infof("recovery snapshots are off in the configuration (recovery.enabled)")
		if p.GitOp == nil {
			fmt.Fprintln(p.Stderr, "gitbox: recovery snapshots are OFF for this session: recovery.enabled is false in the configuration.")
		}
		return nil
	}
	store, err := recovery.Open(stateDir, wid.Repo)
	if err != nil {
		log.Errorf("recovery store: %v", err)
		fmt.Fprintf(p.Stderr, "gitbox: recovery snapshots are OFF for this session: %s\n", textsafe.Line(err.Error(), 300))
		return nil
	}
	return &snapshotter{
		backend: p.Backend, cg: cg, store: store, workspace: wsPath,
		repo: wid.String(), session: id, runDir: runDir, journal: j, log: log,
	}
}

// snapshotAtEnd is the cleanup step that keeps the workspace's work after
// the sandbox is gone (D-021: between "terminate sandbox" and "release
// workspace lock"). A failure is reported and the step is skipped: the
// work itself is still in the workspace, so it never fails the cleanup.
func snapshotAtEnd(s *snapshotter, started func() bool, stderr io.Writer) func() error {
	return func() error {
		if !started() {
			return skip("the sandbox never ran")
		}
		ctx, cancel := context.WithTimeout(context.Background(), snapshotStepTimeout-10*time.Second)
		defer cancel()
		m, err := s.take(ctx, recovery.ReasonSessionEnd, recovery.Complete)
		if err != nil {
			s.log.Errorf("recovery snapshot: %v", err)
			fmt.Fprintf(stderr, "gitbox: recovery snapshot NOT saved: %s\n", textsafe.Line(err.Error(), 300))
			return skip("not saved: " + err.Error())
		}
		if m == nil {
			return skip("nothing new to keep")
		}
		s.log.Infof("recovery snapshot %s: %d files, %d left out", m.ID, len(m.Files), len(m.Skipped))
		if len(m.Skipped) > 0 {
			fmt.Fprintf(stderr, "gitbox: recovery snapshot saved; %d files were left out (too large, or not regular files or links).\n", len(m.Skipped))
		}
		return nil
	}
}

// reconcile keeps the work of this workspace's interrupted sessions
// (PLAN 9.11). It runs once the new session holds the workspace lock and
// before its sandbox starts, so no session of this workspace can be
// writing; a container whose supervisor was killed can outlive it, so the
// copy is marked best-effort. The newest interrupted session gets one
// snapshot of the workspace as it is now, unless its last snapshot
// already matches. A journal is resolved only once its work is safe; on
// a failure it stays, and the next start tries again.
func (s *snapshotter) reconcile(ctx context.Context, stateDir, key string, stderr io.Writer) {
	found, err := recovery.ScanJournals(stateDir)
	if err != nil {
		s.log.Errorf("session journals: %v", err)
		fmt.Fprintf(stderr, "gitbox: could not check for interrupted sessions: %s\n", textsafe.Line(err.Error(), 300))
		return
	}
	var mine []recovery.Interrupted
	for _, i := range found {
		if i.Session != s.session && workspaceKey(i.Repo) == key {
			mine = append(mine, i)
		}
	}
	if len(mine) == 0 {
		return
	}
	sort.Slice(mine, func(a, b int) bool { return mine[a].Started.Before(mine[b].Started) })
	for _, i := range mine[:len(mine)-1] {
		s.log.Infof("interrupted session %s (started %s, %d snapshots) superseded by a later one", i.Session, i.Started.Format(time.RFC3339), len(i.Snapshots))
		if err := i.Resolve(); err != nil {
			s.log.Errorf("session journal %s: %v", i.Session, err)
		}
	}
	i := mine[len(mine)-1]
	what := "was interrupted"
	switch {
	case i.Dirty:
		what = "ended without finishing its cleanup"
	case i.BootID != "" && !i.SameBoot(bootID()):
		what = "was interrupted before this computer restarted"
	}
	s.log.Infof("session %s %s (torn journal: %v)", i.Session, what, i.Torn)
	head := fmt.Sprintf("gitbox: the last session of %s (started %s) %s.", textsafe.Line(i.Repo, 200), i.Started.Local().Format("2006-01-02 15:04"), what)

	s.mu.Lock()
	defer s.mu.Unlock()
	var prev, prevID string
	if last, err := s.store.Latest(i.Session); err == nil && last != nil {
		prev, prevID = last.TreeDigest, last.ID
	}
	ctx, cancel := context.WithTimeout(ctx, snapshotStepTimeout)
	defer cancel()
	m, digest, err := s.snapshot(ctx, i.Session, recovery.ReasonInterrupted, recovery.BestEffort, prev)
	if err != nil {
		s.log.Errorf("recovery snapshot of interrupted session %s: %v", i.Session, err)
		fmt.Fprintf(stderr, "%s Its work is still in the workspace, but a recovery snapshot was NOT saved: %s\n", head, textsafe.Line(err.Error(), 300))
		return
	}
	switch {
	case m != nil:
		fmt.Fprintf(stderr, "%s Its work is kept in recovery snapshot %s; see 'gitbox recover show %s'.\n", head, m.ID, m.ID)
	case digest != "":
		fmt.Fprintf(stderr, "%s The workspace matches its last recovery snapshot, %s.\n", head, prevID)
	default:
		fmt.Fprintf(stderr, "%s The workspace has no files to keep.\n", head)
	}
	// This session's own snapshots start from what is already kept.
	s.last = digest
	if err := i.Resolve(); err != nil {
		s.log.Errorf("session journal %s: %v", i.Session, err)
	}
}

// workspaceKey maps a journal's "OWNER/REPO" or "default" to the name of
// its workspace, or "" when it names none.
func workspaceKey(repo string) string {
	if repo == workspace.DefaultName {
		return repo
	}
	id, err := workspace.ParseID(repo)
	if err != nil {
		return ""
	}
	return id.Repo
}
