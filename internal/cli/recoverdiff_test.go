//go:build !windows

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/recovery"
)

func TestRecoverDiff(t *testing.T) {
	cfg, base, m := recoverFixture(t)
	// The workspace of octo/hello as it is now.
	ws := filepath.Join(base, "workspaces", "hello")
	os.MkdirAll(filepath.Join(ws, "src"), 0o700)
	os.WriteFile(filepath.Join(ws, "src/main.go"), []byte("package main\n\nfunc main() {} // \x1b[2J\n"), 0o644)
	os.WriteFile(filepath.Join(ws, ".env"), []byte("TOKEN=y\n"), 0o600)

	c, out, e := runIn(t, "", "recover", "diff", m.ID, "--config", cfg)
	if c != ExitOK {
		t.Fatalf("diff: %d %q", c, e)
	}
	for _, want := range []string{"changed  .env", "changed  src/main.go", "--- snapshot " + m.ID + "/src/main.go",
		"+++ workspace/src/main.go", "@@ -1 +1,3 @@", "+func main() {} // \\x1b[2J", "contents are shown only with --sensitive",
		"files created in the workspace after the snapshot are not listed"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") || strings.Contains(out, "TOKEN=") {
		t.Fatalf("raw escape or sensitive contents shown:\n%q", out)
	}
	_, out, _ = runIn(t, "", "recover", "diff", m.ID, "--sensitive", "--config", cfg)
	if !strings.Contains(out, "-TOKEN=x") || !strings.Contains(out, "+TOKEN=y") {
		t.Fatalf("--sensitive:\n%s", out)
	}
	_, out, _ = runIn(t, "", "recover", "diff", m.ID, "--files", "--config", cfg)
	if strings.Contains(out, "@@") || !strings.Contains(out, "changed  src/main.go") {
		t.Fatalf("--files:\n%s", out)
	}

	// Against a second snapshot of the same workspace.
	st, _ := recovery.Open(filepath.Join(base, "state"), "hello")
	m2, err := recovery.Capture(st, ws, []string{"src/main.go"}, recovery.CaptureOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m2.Repo, m2.Session, m2.Reason, m2.Consistency = "octo/hello", "1a2b3c4d5e6f7089", recovery.ReasonSessionEnd, recovery.Complete
	if err := st.Commit(m2); err != nil {
		t.Fatal(err)
	}
	c, out, e = runIn(t, "", "recover", "diff", m.ID, "--with", m2.ID, "--config", cfg)
	if c != ExitOK || !strings.Contains(out, "missing  .env") || !strings.Contains(out, "+++ snapshot "+m2.ID+"/src/main.go") ||
		strings.Contains(out, "not listed") {
		t.Fatalf("--with: %d %q\n%s", c, e, out)
	}

	// The workspace matches: nothing to show.
	os.WriteFile(filepath.Join(ws, "src/main.go"), []byte("package main\n"), 0o644)
	os.WriteFile(filepath.Join(ws, ".env"), []byte("TOKEN=x\n"), 0o600)
	_, out, _ = runIn(t, "", "recover", "diff", m.ID, "--config", cfg)
	if !strings.Contains(out, "no differences in the snapshot's 2 files") {
		t.Fatalf("same:\n%s", out)
	}
	for _, bad := range [][]string{{"recover", "show", m.ID, "--files"}, {"recover", "diff"}, {"recover", "list", "--with", "x"}} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// A file name or branch from the sandbox cannot act on the terminal or
// forge a line of the listing: sayf already escapes control characters,
// and textsafe.Line also escapes newlines.
func TestRecoverShowEscapesNames(t *testing.T) {
	cfg, base, _ := recoverFixture(t)
	ws := filepath.Join(base, "evil")
	os.MkdirAll(ws, 0o700)
	name := "a\x1b]0;pwned\x07.txt\nfiles        0"
	os.WriteFile(filepath.Join(ws, name), []byte("x"), 0o644)
	os.Symlink("\x1b[2Jt", filepath.Join(ws, "l"))
	st, _ := recovery.Open(filepath.Join(base, "state"), "hello")
	m, err := recovery.Capture(st, ws, []string{name, "l"}, recovery.CaptureOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m.Repo, m.Session, m.Reason, m.Consistency, m.Branch = "octo/hello", "1a2b3c4d5e6f7089", recovery.ReasonSessionEnd, recovery.Complete, "main\x1b[31m\nfake"
	if err := st.Commit(m); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"recover", "show", m.ID}, {"recover"}} {
		_, out, _ := runIn(t, "", append(args, "--config", cfg)...)
		if strings.ContainsAny(out, "\x1b\x07") || strings.Contains(out, "\nfiles        0") || strings.Contains(out, "\nfake") {
			t.Fatalf("%v printed a raw control character:\n%q", args, out)
		}
	}
}
