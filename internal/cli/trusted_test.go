package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/trusted"
)

// TestMain lets this test binary stand in for gitbox's own helpers, which
// a Trusted session runs as os.Executable (D-072).
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "__gitop":
			os.Exit(gitop.Main(os.Args[2:]))
		case "__snaplist":
			os.Exit(recovery.ListMain(os.Args[2:]))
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
	code, out, errb = runMain(t, id+"\n", "recover", "discard", id, "--config", cfg)
	if code != ExitOK || !strings.Contains(out, "discarded snapshot "+id) || !strings.Contains(out, "stay in the store") {
		t.Fatalf("discard: %d\n%s\n%s", code, out, errb)
	}
	if _, out, _ := runMain(t, "", "recover", "list", "--config", cfg, "--mode", "trusted", dir); strings.Contains(out, id) {
		t.Fatalf("still listed after discard:\n%s", out)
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
