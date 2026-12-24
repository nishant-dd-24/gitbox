//go:build !windows

package cli

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/trusted"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

// TestMain lets this test binary stand in for gitbox's own helpers, which
// a Trusted session runs as os.Executable (D-072).
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "__noop":
			return
		case "__probe": // what Gitbox runs in a sandbox to see if one works here
			os.Exit(verify.ProbeMain(os.Args[2:], bwrap.InsideBinary))
		case "__gitop":
			os.Exit(gitop.Main(os.Args[2:]))
		case "__snaplist":
			os.Exit(recovery.ListMain(os.Args[2:]))
		case "__main":
			os.Exit(Main(os.Args[2:], Env{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}))
		}
	}
	os.Exit(m.Run())
}

func trustedGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// trustedSetup makes a repository with no origin, a configuration whose
// state directory is private to the test, and a global Git identity that
// differs from the repository's own.
func trustedSetup(t *testing.T) (dir, cfg, state string) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("Gitbox refuses to run as root; run these tests as a normal user")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	base := t.TempDir()
	global := filepath.Join(base, "gitconfig")
	os.WriteFile(global, []byte("[user]\n\tname = Global Ada\n\temail = global@example.com\n[init]\n\tdefaultBranch = main\n"), 0o600)
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	dir = filepath.Join(base, "app")
	os.Mkdir(dir, 0o700)
	trustedGit(t, dir, "init", "-q")
	trustedGit(t, dir, "config", "user.name", "Local Ada")
	trustedGit(t, dir, "config", "user.email", "local@example.com")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644)
	trustedGit(t, dir, "add", ".")
	trustedGit(t, dir, "commit", "-q", "-m", "first")
	gb := filepath.Join(base, "gitbox")
	os.Mkdir(gb, 0o700)
	cfg = filepath.Join(gb, "c.json")
	if err := os.WriteFile(cfg, []byte(`{"workspace_root":"`+filepath.Join(gb, "workspaces")+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, cfg, filepath.Join(gb, "state")
}

func runTrusted(t *testing.T, stdin, cfg, dir string, op ...string) (int, string, string) {
	t.Helper()
	var out, errb strings.Builder
	args := append([]string{"git", "--config", cfg, "--mode", "trusted", dir}, op...)
	code := Main(args, Env{Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb})
	return code, out.String(), errb.String()
}

// TestTrustedGitLocal: `gitbox git --mode trusted PATH` (D-071, D-074,
// D-075). The first open asks; the answer is kept, so the next does not.
// Local steps run as the user's own Git, with the repository's own
// identity, and a recovery copy is kept at the start of each session
// whose files changed. Without an origin on GitHub, uploads are refused.
func TestTrustedGitLocal(t *testing.T) {
	dir, cfg, state := trustedSetup(t)
	code, out, errb := runTrusted(t, "y\n", cfg, dir, "status")
	if code != ExitOK || !strings.Contains(out, "has not opened") || !strings.Contains(errb, "local only") {
		t.Fatalf("first open: %d\n%s\n%s", code, out, errb)
	}
	if _, err := os.Stat(filepath.Join(state, trusted.RegistryFile)); err != nil {
		t.Fatal("the confirmed repository was not recorded")
	}
	// Asked once: the next open needs no answer.
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("two\n"), 0o644)
	code, out, errb = runTrusted(t, "y\n", cfg, dir, "save", "-m", "Add b", "--", "b.txt")
	if code != ExitOK || strings.Contains(out, "has not opened") {
		t.Fatalf("save: %d\n%s\n%s", code, out, errb)
	}
	if got := trustedGit(t, dir, "log", "-1", "--format=%s|%an|%ae"); got != "Add b|Local Ada|local@example.com" {
		t.Fatalf("last commit %q: not the repository's own identity", got)
	}
	keys, _ := os.ReadDir(filepath.Join(state, "recovery-trusted"))
	if len(keys) != 1 {
		t.Fatalf("recovery stores %v", keys)
	}
	store, err := recovery.OpenTrusted(state, keys[0].Name())
	if err != nil {
		t.Fatal(err)
	}
	all, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	// One copy at each session's start: the second holds b.txt, which
	// was new. The write and the end changed no file, so no copy of the
	// same work was taken again.
	if len(all) != 2 {
		t.Fatalf("%d snapshots", len(all))
	}
	for k, i := range all {
		has := false
		for _, f := range i.Manifest.Files {
			has = has || f.Path == "b.txt"
		}
		if i.Manifest.Reason != recovery.ReasonSessionStart || i.Manifest.Repo != dir || has != (k == 1) {
			t.Fatalf("snapshot %d: %+v", k, i.Manifest)
		}
	}
	// The session journal ended cleanly and named the mode.
	ints, err := recovery.ScanJournals(state)
	if err != nil || len(ints) != 0 {
		t.Fatalf("interrupted sessions %v %v", ints, err)
	}
	// No origin on GitHub: no upload.
	code, _, errb = runTrusted(t, "y\n", cfg, dir, "upload")
	if code == ExitOK || !strings.Contains(errb, "nothing was uploaded or fetched") {
		t.Fatalf("upload with no origin: %d\n%s", code, errb)
	}
}

// TestTrustedGitRefusals: a "no" opens nothing and records nothing; a
// repository another Trusted session holds is refused; Git's own lock
// files are reported, never removed.
func TestTrustedGitRefusals(t *testing.T) {
	dir, cfg, state := trustedSetup(t)
	code, _, errb := runTrusted(t, "n\n", cfg, dir, "status")
	if code == ExitOK || !strings.Contains(errb, "nothing was opened") {
		t.Fatalf("declined: %d\n%s", code, errb)
	}
	if _, err := os.Stat(filepath.Join(state, trusted.RegistryFile)); err == nil {
		t.Fatal("a declined repository was recorded")
	}
	if code, _, errb = runTrusted(t, "y\n", cfg, dir, "status"); code != ExitOK {
		t.Fatalf("%d %s", code, errb)
	}
	r, err := trusted.Open(dir, trusted.Places{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	l, err := trusted.Registry{StateDir: state}.LockRepo(r)
	if err != nil {
		t.Fatal(err)
	}
	code, _, errb = runTrusted(t, "", cfg, dir, "status")
	l.Release()
	if code == ExitOK || !strings.Contains(errb, "another Gitbox Trusted session") {
		t.Fatalf("busy: %d\n%s", code, errb)
	}
	lock := filepath.Join(dir, ".git", "index.lock")
	os.WriteFile(lock, nil, 0o644)
	code, _, errb = runTrusted(t, "", cfg, dir, "status")
	if code == ExitOK || !strings.Contains(errb, "index.lock") {
		t.Fatalf("git lock: %d\n%s", code, errb)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatal("Git's lock file was removed")
	}
}

func runMain(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb strings.Builder
	code := Main(args, Env{Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb})
	return code, out.String(), errb.String()
}

// TestTrustedRecover: a Trusted repository's recovery copies are listed
// by its path (`recover list --mode trusted PATH`, which only reads) and
// with everything else, and shown and restored by id like any snapshot;
// comparing one with a workspace is refused.
func TestTrustedRecover(t *testing.T) {
	dir, cfg, state := trustedSetup(t)
	// A repository Gitbox never opened: nothing listed, nothing made.
	code, out, errb := runMain(t, "", "recover", "list", "--config", cfg, "--mode", "trusted", dir)
	if code != ExitOK || !strings.Contains(out, "no recovery copies of "+dir) {
		t.Fatalf("never opened: %d\n%s\n%s", code, out, errb)
	}
	if _, err := os.Stat(filepath.Join(state, "recovery-trusted")); !os.IsNotExist(err) {
		t.Fatalf("listing made a store: %v", err)
	}
	if code, out, errb := runTrusted(t, "y\n", cfg, dir, "status"); code != ExitOK {
		t.Fatalf("session: %d\n%s\n%s", code, out, errb)
	}
	code, out, errb = runMain(t, "", "recover", "list", "--config", cfg, "--mode", "trusted", dir)
	if code != ExitOK || !strings.Contains(out, dir+"\n") || !strings.Contains(out, "session-start") {
		t.Fatalf("list: %d\n%s\n%s", code, out, errb)
	}
	id := strings.Fields(strings.Split(out, "\n")[1])[0]
	code, out, _ = runMain(t, "", "recover", "list", "--config", cfg)
	if code != ExitOK || !strings.Contains(out, dir+" (Trusted Mode)") || !strings.Contains(out, id) {
		t.Fatalf("list of everything: %d\n%s", code, out)
	}
	code, out, _ = runMain(t, "", "recover", "show", id, "--config", cfg)
	if code != ExitOK || !strings.Contains(out, "repository   "+dir+" (Trusted Mode)") || !strings.Contains(out, "a.txt") {
		t.Fatalf("show: %d\n%s", code, out)
	}
	to := filepath.Join(t.TempDir(), "back")
	code, out, errb = runMain(t, "", "recover", "restore", id, "--to", to, "--config", cfg)
	if got, _ := os.ReadFile(filepath.Join(to, "a.txt")); code != ExitOK || string(got) != "one\n" {
		t.Fatalf("restore: %d %q\n%s\n%s", code, got, out, errb)
	}
	if code, _, errb := runMain(t, "", "recover", "diff", id, "--config", cfg); code == ExitOK || !strings.Contains(errb, "Trusted Mode") {
		t.Fatalf("diff with a workspace: %d %s", code, errb)
	}
	// While a Trusted session of the folder holds its lock, a discard
	// keeps the contents; once none does, discarding every copy leaves
	// no contents behind.
	g := trusted.Registry{StateDir: state}
	entries, err := g.Entries()
	if err != nil || len(entries) != 1 {
		t.Fatalf("registry: %+v %v", entries, err)
	}
	if code, out, errb := runTrusted(t, "", cfg, dir, "status"); code != ExitOK {
		t.Fatalf("second session: %d\n%s\n%s", code, out, errb)
	}
	busy, err := g.LockEntry(entries[0])
	if err != nil {
		t.Fatal(err)
	}
	code, out, errb = runMain(t, id+"\n", "recover", "discard", id, "--config", cfg)
	if code != ExitOK || !strings.Contains(out, "discarded snapshot "+id) || !strings.Contains(out, "removed later") {
		t.Fatalf("discard: %d\n%s\n%s", code, out, errb)
	}
	busy.Release()
	if _, out, _ := runMain(t, "", "recover", "list", "--config", cfg, "--mode", "trusted", dir); strings.Contains(out, id) {
		t.Fatalf("still listed after discard:\n%s", out)
	}
	blobs := func() int {
		n := 0
		filepath.WalkDir(filepath.Join(state, "recovery-trusted"), func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() && strings.Contains(p, "/blobs/") {
				n++
			}
			return nil
		})
		return n
	}
	if blobs() == 0 {
		t.Fatal("contents went while a session held the lock")
	}
	_, out, _ = runMain(t, "", "recover", "list", "--config", cfg, "--mode", "trusted", dir)
	if strings.Count(out, "session-start") != 1 {
		t.Fatalf("want the second session's copy left:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n")[1:] {
		if f := strings.Fields(line); len(f) > 0 && strings.Contains(f[0], "T") && strings.Contains(f[0], "-") {
			if code, out, errb := runMain(t, f[0]+"\n", "recover", "discard", f[0], "--config", cfg); code != ExitOK || strings.Contains(out, "removed later") {
				t.Fatalf("discard %s: %d\n%s\n%s", f[0], code, out, errb)
			}
		}
	}
	if n := blobs(); n != 0 {
		t.Fatalf("%d contents left after every copy was discarded", n)
	}
}

// TestTrustedActivity: what a Trusted session changes goes into the
// repository's own history, apart from every workspace's, and `activity
// --mode trusted PATH` shows it; before any change it creates nothing.
func TestTrustedActivity(t *testing.T) {
	dir, cfg, state := trustedSetup(t)
	code, out, errb := runMain(t, "", "activity", "--config", cfg, "--mode", "trusted", dir)
	if code != ExitOK {
		t.Fatalf("empty: %d\n%s\n%s", code, out, errb)
	}
	if _, err := os.Stat(filepath.Join(state, "activity-trusted")); !os.IsNotExist(err) {
		t.Fatalf("reading made a history: %v", err)
	}
	if code, out, errb := runTrusted(t, "y\n", cfg, dir, "status"); code != ExitOK {
		t.Fatalf("open: %d\n%s\n%s", code, out, errb)
	}
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("two\n"), 0o644)
	if code, out, errb := runTrusted(t, "y\n", cfg, dir, "save", "-m", "Add b", "--", "b.txt"); code != ExitOK {
		t.Fatalf("save: %d\nout: %s\nerr: %s", code, out, errb)
	}
	code, out, errb = runMain(t, "", "activity", "--config", cfg, "--mode", "trusted", dir)
	if code != ExitOK || !strings.Contains(out, "Saved a checkpoint") || !strings.Contains(out, "Files: b.txt") {
		t.Fatalf("history: %d\nout: %s\nerr: %s", code, out, errb)
	}
	if _, err := os.Stat(filepath.Join(state, "activity")); !os.IsNotExist(err) {
		t.Errorf("a Trusted change went into the workspaces' histories: %v", err)
	}
}

// beforeAnswer runs hook when the answer is first read, that is while
// the review is on the screen, then gives the answer.
type beforeAnswer struct {
	hook   func()
	answer *strings.Reader
}

func (b *beforeAnswer) Read(p []byte) (int, error) {
	if b.hook != nil {
		b.hook()
		b.hook = nil
	}
	return b.answer.Read(p)
}

// TestTrustedPlanRefusedAfterOutsideChange (D-074, TR-REPO-004/005): a
// file edited by another program while the review is on the screen
// stops the reviewed discard, and the edit survives; reviewed again, the
// discard runs.
func TestTrustedPlanRefusedAfterOutsideChange(t *testing.T) {
	dir, cfg, _ := trustedSetup(t)
	if code, out, errb := runTrusted(t, "y\n", cfg, dir, "status"); code != ExitOK {
		t.Fatalf("open: %d\n%s\n%s", code, out, errb)
	}
	a := filepath.Join(dir, "a.txt")
	os.WriteFile(a, []byte("two\n"), 0o644)
	in := &beforeAnswer{answer: strings.NewReader("y\n"), hook: func() {
		os.WriteFile(a, []byte("two, and an hour of work typed in an editor\n"), 0o644)
	}}
	var out, errb strings.Builder
	code := Main([]string{"git", "--config", cfg, "--mode", "trusted", dir, "discard"}, Env{Stdin: in, Stdout: &out, Stderr: &errb})
	if code == ExitOK || !strings.Contains(errb.String(), "changed after the review") {
		t.Fatalf("discard after an outside edit: %d\n%s\n%s", code, out.String(), errb.String())
	}
	if b, _ := os.ReadFile(a); string(b) != "two, and an hour of work typed in an editor\n" {
		t.Fatalf("the edit was lost: %q", b)
	}
	if code, out, errb := runTrusted(t, "y\n", cfg, dir, "discard"); code != ExitOK {
		t.Fatalf("discard reviewed again: %d\n%s\n%s", code, out, errb)
	}
	if b, _ := os.ReadFile(a); string(b) != "one\n" {
		t.Fatalf("not discarded: %q", b)
	}
}

// memoryRuntime points the runtime base at a fresh private directory in
// memory, so that a sweep or --panic in the test sees only the test's own
// sessions.
func memoryRuntime(t *testing.T) string {
	t.Helper()
	x, err := os.MkdirTemp("/dev/shm", "gitbox-test-")
	if err != nil {
		t.Skip("no /dev/shm: ", err)
	}
	t.Cleanup(func() { os.RemoveAll(x) })
	t.Setenv("XDG_RUNTIME_DIR", x)
	base, _, err := runtimedir.Base()
	if err != nil || filepath.Dir(base) != x {
		t.Skipf("the test runtime directory is not usable: %v", err)
	}
	return base
}

// staleTrusted leaves behind what a Trusted session that crashed leaves:
// its runtime directory, its record and its transfer area.
func staleTrusted(t *testing.T, base, id, repo string) string {
	t.Helper()
	d, err := runtimedir.Create(base, id)
	if err != nil {
		t.Fatal(err)
	}
	m, err := runtimedir.NewMeta(id, "", "")
	if err != nil {
		t.Fatal(err)
	}
	m.SupervisorStart++ // not this process: a supervisor that is gone
	m.Mode, m.Repo = runtimedir.ModeTrusted, repo
	if err := d.WriteMeta(m); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(d.Join("transfer", "objects"), 0o700); err != nil {
		t.Fatal(err)
	}
	return d.Path
}

// TestTrustedCrashSweep (PLAN 18.10): what a crashed Trusted session
// left in memory, its transfer area included, goes at the next Trusted
// start and at --cleanup; the repository is left as Git left it, and the
// report names Git's lock file, the unfinished merge and where the
// snapshots are listed. A session that ends normally leaves nothing.
func TestTrustedCrashSweep(t *testing.T) {
	dir, cfg, _ := trustedSetup(t)
	base := memoryRuntime(t)
	if code, _, errb := runTrusted(t, "y\n", cfg, dir, "status"); code != ExitOK {
		t.Fatalf("first open: %d\n%s", code, errb)
	}
	if ids, _ := runtimedir.List(base); len(ids) != 0 {
		t.Fatalf("a session that ended left %v", ids)
	}

	gone := staleTrusted(t, base, "00000000000000a1", dir)
	code, _, errb := runTrusted(t, "", cfg, dir, "status")
	if code != ExitOK {
		t.Fatalf("status: %d\n%s", code, errb)
	}
	if _, err := os.Stat(gone); !os.IsNotExist(err) {
		t.Fatalf("the crashed session's directory is still there: %v", err)
	}
	if !strings.Contains(errb, "Trusted Mode session 00000000000000a1 on "+dir+" ended without finishing") ||
		!strings.Contains(errb, "gitbox recover list --mode trusted "+dir) || strings.Contains(errb, "lock file") {
		t.Fatalf("report at the next start:\n%s", errb)
	}

	gitDir := filepath.Join(dir, ".git")
	lock, merge := filepath.Join(gitDir, "index.lock"), filepath.Join(gitDir, "MERGE_HEAD")
	head := trustedGit(t, dir, "rev-parse", "HEAD")
	os.WriteFile(lock, nil, 0o644)
	os.WriteFile(merge, []byte(head+"\n"), 0o644)
	gone = staleTrusted(t, base, "00000000000000a2", dir)
	var out, eb strings.Builder
	if code := Main([]string{"--cleanup"}, Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &eb}); code != ExitOK {
		t.Fatalf("--cleanup: %d\n%s\n%s", code, out.String(), eb.String())
	}
	if _, err := os.Stat(gone); !os.IsNotExist(err) {
		t.Fatalf("--cleanup left the crashed session's directory: %v", err)
	}
	if r := eb.String(); !strings.Contains(r, "Git's lock file index.lock is still there; Gitbox does not remove it") ||
		!strings.Contains(r, "Git says a merge is unfinished there") {
		t.Fatalf("--cleanup report:\n%s\n%s", out.String(), r)
	}
	for _, f := range []string{lock, merge} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("Gitbox touched %s: %v", f, err)
		}
	}
}

// TestTrustedRestartIsNoInterruption (D-076): getting the network step's
// sandbox ready can restart Gitbox in a systemd scope, which replaces the
// process without any cleanup. Nothing of the session may exist by then,
// or the restarted Gitbox reports its own first half as interrupted.
func TestTrustedRestartIsNoInterruption(t *testing.T) {
	dir, cfg, state := trustedSetup(t)
	base := memoryRuntime(t)
	trustedGit(t, dir, "remote", "add", "origin", "https://github.com/ada/app.git")
	old := prepareSandbox
	t.Cleanup(func() { prepareSandbox = old })
	restarts := 0
	prepareSandbox = func(_ context.Context, o *Options, _ *config.Config, _ Env) (*session.Params, *backend.Selected, func(), int) {
		restarts++
		if o.Repo != "ada/app" {
			t.Errorf("prepared for %q", o.Repo)
		}
		if ids, _ := runtimedir.List(base); len(ids) != 0 {
			t.Errorf("runtime directories at the restart: %v", ids)
		}
		// Not ScanJournals: it passes over a journal that is still open.
		if found, _ := os.ReadDir(recovery.JournalDir(state)); len(found) != 0 {
			t.Errorf("journals at the restart: %v", found)
		}
		if _, err := os.Stat(filepath.Join(state, "recovery-trusted")); !os.IsNotExist(err) {
			t.Errorf("a recovery copy was kept before the restart: %v", err)
		}
		return nil, nil, nil, ExitFailure
	}
	if code, _, errb := runTrusted(t, "y\n", cfg, dir, "status"); code != ExitFailure || restarts != 1 {
		t.Fatalf("exit %d after %d restarts\n%s", code, restarts, errb)
	}
	// The question was answered before the restart and is not asked again.
	if _, _, errb := runTrusted(t, "", cfg, dir, "status"); restarts != 2 || strings.Contains(errb, "interrupted") {
		t.Fatalf("second start, %d restarts:\n%s", restarts, errb)
	}
}

// TestTrustedPanic (PLAN 18.10): --panic finds a running Trusted
// session by its record, kills its supervisor and removes its runtime
// directory, and leaves the repository and its uncommitted work alone.
// The next start says the session was interrupted, keeps the repository
// as it was left in a recovery copy, and resolves the journal.
func TestTrustedPanic(t *testing.T) {
	dir, cfg, state := trustedSetup(t)
	base := memoryRuntime(t)
	if code, _, errb := runTrusted(t, "y\n", cfg, dir, "status"); code != ExitOK {
		t.Fatalf("first open: %d\n%s", code, errb)
	}
	edited := filepath.Join(dir, "a.txt")
	os.WriteFile(edited, []byte("unsaved\n"), 0o644)
	// The session waits at the discard question, with its record written.
	c := exec.Command(os.Args[0], "__main", "git", "--config", cfg, "--mode", "trusted", dir, "discard")
	in, err := c.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	cerr := &syncBuf{}
	c.Stdout, c.Stderr = cerr, cerr
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	deadline := time.Now().Add(30 * time.Second)
	for {
		ids, _ := runtimedir.List(base)
		if len(ids) == 1 {
			if m, err := runtimedir.ReadMeta(base, ids[0]); err == nil && m.Repo == dir && m.SupervisorPID == c.Process.Pid {
				if strings.Contains(cerr.String(), "?") {
					break
				}
			}
		}
		if time.Now().After(deadline) {
			c.Process.Kill()
			t.Fatalf("the session never got to its question:\n%s", cerr.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	var out, eb strings.Builder
	if code := Main([]string{"--panic"}, Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &eb}); code != ExitOK {
		t.Fatalf("--panic: %d\n%s\n%s", code, out.String(), eb.String())
	}
	if !strings.Contains(out.String(), "killed session") {
		t.Fatalf("--panic did not stop the Trusted session:\n%s\n%s", out.String(), eb.String())
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("the session ended normally instead of being killed")
		}
	case <-time.After(10 * time.Second):
		c.Process.Kill()
		t.Fatal("the session is still running after --panic")
	}
	if ids, _ := runtimedir.List(base); len(ids) != 0 {
		t.Fatalf("--panic left %v", ids)
	}
	if b, _ := os.ReadFile(edited); string(b) != "unsaved\n" {
		t.Fatalf("the uncommitted edit is %q", b)
	}
	if ints, err := recovery.ScanJournals(state); err != nil || len(ints) != 1 || ints[0].Repo != dir {
		t.Fatalf("interrupted sessions after --panic: %+v %v", ints, err)
	}
	code, _, errb := runTrusted(t, "", cfg, dir, "status")
	if code != ExitOK || !strings.Contains(errb, "the last Trusted Mode session of "+dir) || !strings.Contains(errb, "was interrupted") ||
		!strings.Contains(errb, "Its work is in the repository as it was left") {
		t.Fatalf("next start: %d\n%s", code, errb)
	}
	if ints, err := recovery.ScanJournals(state); err != nil || len(ints) != 0 {
		t.Fatalf("still interrupted after the next start: %+v %v", ints, err)
	}
	keys, _ := os.ReadDir(filepath.Join(state, "recovery-trusted"))
	store, err := recovery.OpenTrusted(state, keys[0].Name())
	if err != nil {
		t.Fatal(err)
	}
	all, _ := store.List()
	last := all[len(all)-1].Manifest
	if last.Reason != recovery.ReasonInterrupted && !strings.Contains(errb, "matches its last recovery copy") {
		t.Fatalf("the next start's copy: %+v", last)
	}
	if b, _ := os.ReadFile(edited); string(b) != "unsaved\n" {
		t.Fatalf("the uncommitted edit is %q after the next start", b)
	}
}

// startTrusted runs `gitbox git --mode trusted DIR OP...` as a child
// process, with its input held open.
func startTrusted(t *testing.T, cfg, dir string, op ...string) (*exec.Cmd, io.Writer, *syncBuf, chan error) {
	t.Helper()
	c := exec.Command(os.Args[0], append([]string{"__main", "git", "--config", cfg, "--mode", "trusted", dir}, op...)...)
	in, err := c.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close() })
	out := &syncBuf{}
	c.Stdout, c.Stderr = out, out
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill() })
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	return c, in, out, done
}

func waitFor(t *testing.T, what string, out *syncBuf, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s never happened:\n%s", what, out.String())
		}
	}
}

func exitedWith(t *testing.T, done chan error, out *syncBuf, want int) {
	t.Helper()
	select {
	case err := <-done:
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != want {
			t.Fatalf("ended with %v, want exit code %d:\n%s", err, want, out.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("still running:\n%s", out.String())
	}
}

// TestTrustedSignals (PLAN 18.10, addendum §10): SIGTERM while Gitbox
// asks a question does nothing and ends the session normally; SIGINT
// while a Git step runs lets that step finish, then ends normally, and so
// does the SIGHUP of a closed terminal (F-12). Each
// time the runtime directory goes, the journal records a clean end, and
// the exit code is 128 plus the signal.
func TestTrustedSignals(t *testing.T) {
	dir, cfg, state := trustedSetup(t)
	base := memoryRuntime(t)
	if code, _, errb := runTrusted(t, "y\n", cfg, dir, "status"); code != ExitOK {
		t.Fatalf("first open: %d\n%s", code, errb)
	}
	clean := func(t *testing.T) {
		t.Helper()
		if ids, _ := runtimedir.List(base); len(ids) != 0 {
			t.Fatalf("runtime directories left: %v", ids)
		}
		if ints, err := recovery.ScanJournals(state); err != nil || len(ints) != 0 {
			t.Fatalf("the session did not end cleanly: %+v %v", ints, err)
		}
	}

	edited := filepath.Join(dir, "a.txt")
	os.WriteFile(edited, []byte("unsaved\n"), 0o644)
	c, _, out, done := startTrusted(t, cfg, dir, "discard")
	waitFor(t, "the discard question", out, func() bool { return strings.Contains(out.String(), "[y/N]") })
	c.Process.Signal(syscall.SIGTERM)
	exitedWith(t, done, out, 128+int(syscall.SIGTERM))
	if !strings.Contains(out.String(), "the question was not answered, so nothing was done") {
		t.Fatalf("SIGTERM at the question:\n%s", out.String())
	}
	if b, _ := os.ReadFile(edited); string(b) != "unsaved\n" {
		t.Fatalf("the edit is %q", b)
	}
	clean(t)

	c, _, out, done = startTrusted(t, cfg, dir, "discard")
	waitFor(t, "the discard question", out, func() bool { return strings.Contains(out.String(), "[y/N]") })
	c.Process.Signal(syscall.SIGHUP)
	exitedWith(t, done, out, 128+int(syscall.SIGHUP))
	if b, _ := os.ReadFile(edited); string(b) != "unsaved\n" {
		t.Fatalf("after SIGHUP the edit is %q", b)
	}
	clean(t)

	// A pre-commit hook that takes a moment: the signal comes while it
	// runs, and the commit still completes.
	hook := filepath.Join(dir, ".git", "hooks", "pre-commit")
	started := filepath.Join(t.TempDir(), "started")
	os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+started+"\nsleep 1\n"), 0o755)
	c, in, out, done := startTrusted(t, cfg, dir, "save", "-m", "Keep the edit", "--", "a.txt")
	waitFor(t, "the save question", out, func() bool { return strings.Contains(out.String(), "[y/N]") })
	io.WriteString(in, "y\n")
	waitFor(t, "the pre-commit hook", out, func() bool { _, err := os.Stat(started); return err == nil })
	c.Process.Signal(os.Interrupt)
	exitedWith(t, done, out, 128+int(syscall.SIGINT))
	if !strings.Contains(out.String(), "the Git step under way finishes first") {
		t.Fatalf("SIGINT during the commit:\n%s", out.String())
	}
	if got := trustedGit(t, dir, "log", "-1", "--format=%s"); got != "Keep the edit" {
		t.Fatalf("last commit %q: the step under way did not finish", got)
	}
	clean(t)
}

// TestTrustedOutsideRebase (addendum §10, compatibility): a rebase the
// user's own Git left stopped at a conflict is shown as one, and Gitbox
// can abort it, back to the branch as it was.
func TestTrustedOutsideRebase(t *testing.T) {
	dir, cfg, _ := trustedSetup(t)
	trustedGit(t, dir, "checkout", "-q", "-b", "side")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("side\n"), 0o644)
	trustedGit(t, dir, "commit", "-q", "-am", "side")
	side := trustedGit(t, dir, "rev-parse", "HEAD")
	trustedGit(t, dir, "checkout", "-q", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("main\n"), 0o644)
	trustedGit(t, dir, "commit", "-q", "-am", "main")
	trustedGit(t, dir, "checkout", "-q", "side")
	c := exec.Command("git", "-C", dir, "rebase", "main")
	if out, err := c.CombinedOutput(); err == nil {
		t.Fatalf("the rebase did not stop at a conflict:\n%s", out)
	}
	code, out, errb := runTrusted(t, "y\n", cfg, dir, "conflicts")
	if code != ExitOK || !strings.Contains(out, "a.txt") || !strings.Contains(out, "abort") {
		t.Fatalf("conflicts: %d\n%s\n%s", code, out, errb)
	}
	code, out, errb = runTrusted(t, "y\n", cfg, dir, "abort")
	if code != ExitOK || !strings.Contains(out, "Aborted") {
		t.Fatalf("abort: %d\n%s\n%s", code, out, errb)
	}
	if got := trustedGit(t, dir, "rev-parse", "--abbrev-ref", "HEAD") + " " + trustedGit(t, dir, "rev-parse", "HEAD"); got != "side "+side {
		t.Fatalf("after abort: %s", got)
	}
	if ops, _ := trusted.InProgress(filepath.Join(dir, ".git")); len(ops) != 0 {
		t.Fatalf("still in progress: %v", ops)
	}
}
