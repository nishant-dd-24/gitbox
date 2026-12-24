//go:build !windows

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/recovery"
)

// recoverFixture makes a config whose workspace root is in a temporary
// directory, and one committed snapshot of octo/hello.
func recoverFixture(t *testing.T) (cfgPath, base string, m *recovery.Manifest) {
	t.Helper()
	base = t.TempDir()
	root := filepath.Join(base, "workspaces")
	cfgPath = filepath.Join(base, "c.json")
	if err := os.WriteFile(cfgPath, []byte(`{"workspace_root":"`+root+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(base, "ws")
	os.MkdirAll(filepath.Join(ws, "src"), 0o700)
	os.WriteFile(filepath.Join(ws, "src/main.go"), []byte("package main\n"), 0o644)
	os.WriteFile(filepath.Join(ws, ".env"), []byte("TOKEN=x\n"), 0o600)
	st, err := recovery.Open(filepath.Join(base, "state"), "hello")
	if err != nil {
		t.Fatal(err)
	}
	m, err = recovery.Capture(st, ws, []string{"src/main.go", ".env"}, recovery.CaptureOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m.Repo, m.Session, m.Reason, m.Consistency = "octo/hello", "1a2b3c4d5e6f7089", recovery.ReasonSessionEnd, recovery.Complete
	if err := st.Commit(m); err != nil {
		t.Fatal(err)
	}
	return cfgPath, base, m
}

func runIn(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Main(args, Env{Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb})
	return code, out.String(), errb.String()
}

func TestParseRecover(t *testing.T) {
	ok := map[string]RecoverArgs{
		"recover":                       {Action: "list"},
		"recover list octo/hello":       {Action: "list", Repo: "octo/hello"},
		"recover show 1":                {Action: "show", ID: "1"},
		"recover restore 1 --to /tmp/x": {Action: "restore", ID: "1", To: "/tmp/x"},
		"recover discard 1 --yes":       {Action: "discard", ID: "1", Yes: true},
	}
	for in, want := range ok {
		o, err := Parse(strings.Fields(in))
		if err != nil || o.Command != CmdRecover || o.Recover != want {
			t.Errorf("%q: %+v %v", in, o, err)
		}
	}
	for _, in := range []string{"recover show", "recover nope", "recover list a b", "recover show 1 --to x", "recover restore 1 --yes", "recover restore 1 --to"} {
		if _, err := Parse(strings.Fields(in)); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestRecoverListShowRestore(t *testing.T) {
	cfg, base, m := recoverFixture(t)
	c, out, e := runIn(t, "", "recover", "--config", cfg)
	if c != ExitOK || !strings.Contains(out, "hello\n") || !strings.Contains(out, m.ID) || !strings.Contains(out, "2 files") || !strings.Contains(out, "1 sensitive") {
		t.Fatalf("list: %d %q %q", c, out, e)
	}
	if c, out, _ := runIn(t, "", "recover", "list", "octo/other", "--config", cfg); c != ExitOK || strings.Contains(out, m.ID) {
		t.Fatalf("list filter: %d %q", c, out)
	}
	c, out, e = runIn(t, "", "recover", "show", m.ID, "--config", cfg)
	if c != ExitOK || !strings.Contains(out, "src/main.go") || !strings.Contains(out, ".env  [sensitive]") {
		t.Fatalf("show: %d %q %q", c, out, e)
	}
	if c, _, e := runIn(t, "", "recover", "show", "20991231T000000Z-00000000", "--config", cfg); c != ExitFailure || !strings.Contains(e, "no recovery snapshot") {
		t.Fatalf("unknown id: %d %q", c, e)
	}
	// Default destination, next to the workspace root.
	c, out, e = runIn(t, "", "recover", "restore", m.ID, "--config", cfg)
	want := filepath.Join(base, "restored", "hello-"+m.ID)
	if c != ExitOK || !strings.Contains(out, want) {
		t.Fatalf("restore: %d %q %q", c, out, e)
	}
	if b, err := os.ReadFile(filepath.Join(want, "src/main.go")); err != nil || string(b) != "package main\n" {
		t.Fatalf("restored %q %v", b, err)
	}
	c, out, e = runIn(t, "", "activity", "octo/hello", "--config", cfg)
	if c != ExitOK || !strings.Contains(out, "Restored recovery snapshot "+m.ID) || !strings.Contains(out, "can be undone") {
		t.Fatalf("restore not in the activity history: %d %q %q", c, out, e)
	}
	// Never over an existing directory.
	if c, _, e := runIn(t, "", "recover", "restore", m.ID, "--config", cfg); c != ExitFailure || !strings.Contains(e, "already exists") {
		t.Fatalf("restore twice: %d %q", c, e)
	}
}

func TestRecoverRefusesCorruptRestore(t *testing.T) {
	cfg, base, m := recoverFixture(t)
	// Damage one blob: the snapshot no longer verifies.
	blobs := filepath.Join(base, "state", "recovery", "hello", "blobs")
	var hit string
	filepath.WalkDir(blobs, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && hit == "" {
			hit = p
		}
		return nil
	})
	if hit == "" {
		t.Fatal("no blob found")
	}
	os.Chmod(hit, 0o600)
	if err := os.WriteFile(hit, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(base, "out")
	if c, _, e := runIn(t, "", "recover", "restore", m.ID, "--to", dest, "--config", cfg); c != ExitFailure || e == "" {
		t.Fatalf("restored a damaged snapshot: %d %q", c, e)
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatalf("destination left behind: %v", err)
	}
}

func TestRecoverDiscard(t *testing.T) {
	cfg, _, m := recoverFixture(t)
	if c, _, e := runIn(t, "no\n", "recover", "discard", m.ID, "--config", cfg); c != ExitFailure || !strings.Contains(e, "nothing was discarded") {
		t.Fatalf("unconfirmed: %d %q", c, e)
	}
	if c, out, _ := runIn(t, "", "recover", "--config", cfg); !strings.Contains(out, m.ID) || c != ExitOK {
		t.Fatal("snapshot gone without confirmation")
	}
	if c, out, e := runIn(t, m.ID+"\n", "recover", "discard", m.ID, "--config", cfg); c != ExitOK || !strings.Contains(out, "discarded") {
		t.Fatalf("confirmed: %d %q %q", c, out, e)
	}
	if _, out, _ := runIn(t, "", "recover", "--config", cfg); !strings.Contains(out, "no recovery snapshots") {
		t.Fatalf("still listed: %q", out)
	}
	_, out, _ := runIn(t, "", "activity", "octo/hello", "--config", cfg)
	if strings.Count(out, "Discarded recovery snapshot") != 1 || !strings.Contains(out, "Why not: A discarded snapshot cannot be brought back.") {
		t.Fatalf("discard not in the activity history once: %q", out)
	}
}

// --panic reads no configuration, so a broken file cannot stop it. The
// runtime base is a private one, so no real session is touched.
func TestPanicIgnoresConfig(t *testing.T) {
	dir, err := os.MkdirTemp("/dev/shm", "gbt-cli-")
	if err != nil {
		t.Skip("no /dev/shm")
	}
	defer os.RemoveAll(dir)
	os.Chmod(dir, 0o700)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	bad := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(bad, []byte("{not json"), 0o600)
	c, out, e := runIn(t, "", "--panic", "--config", bad)
	if c != ExitOK || !strings.Contains(out, "no running Gitbox session found") {
		t.Fatalf("%d %q %q", c, out, e)
	}
}

// TestSnapshotLineChanging: a copy taken while files kept changing says
// so in the list and in show (D-075, TR-REC-005).
func TestSnapshotLineChanging(t *testing.T) {
	m := &recovery.Manifest{ID: "20261216T050000Z-0123abcd", Repo: "/home/ada/app", Reason: "before-write", Consistency: "best-effort",
		Files: []recovery.Entry{{Path: "log.txt", Size: 3}}, Changing: []string{"log.txt"}}
	in := recovery.Info{ID: m.ID, Status: recovery.StatusOK, Manifest: m}
	if l := snapshotLine(in); !strings.Contains(l, "1 kept changing while copied") {
		t.Errorf("list line %q", l)
	}
	var b strings.Builder
	if err := recoverShow(recovery.TrustedPrefix+"0123456789abcdef", &in, &b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "kept changing while copied  1") || !strings.Contains(b.String(), "  log.txt\n") ||
		!strings.Contains(b.String(), "repository   /home/ada/app (Trusted Mode)") {
		t.Errorf("show:\n%s", b.String())
	}
}
