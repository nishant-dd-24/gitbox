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
