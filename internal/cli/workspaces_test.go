//go:build !windows

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

func TestParseListAndDestroy(t *testing.T) {
	if o, err := Parse([]string{"--list"}); err != nil || o.Command != CmdList {
		t.Fatalf("--list: %+v %v", o, err)
	}
	for _, in := range [][]string{{"--list", "octo/x"}, {"--list", "--", "ls"}, {"--list", "--cleanup"}} {
		if _, err := Parse(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
	if o, err := Parse([]string{"--destroy", "octo/x"}); err != nil || o.Command != CmdDestroy || o.Repo != "octo/x" {
		t.Fatalf("--destroy: %+v %v", o, err)
	}
}

func TestListAndDestroy(t *testing.T) {
	cfg, base, m := recoverFixture(t)
	if c, out, e := runIn(t, "", "--list", "--config", cfg); c != ExitOK || out != "no workspaces yet\n" {
		t.Fatalf("empty list: %d %q %q", c, out, e)
	}
	mgr, err := workspace.NewManager(filepath.Join(base, "workspaces"))
	if err != nil {
		t.Fatal(err)
	}
	hello := workspace.ID{Owner: "octo", Repo: "hello"}
	ws, err := mgr.Open(hello)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(ws.Path, "work.txt"), []byte("x"), 0o600)
	if _, err := mgr.Open(workspace.ID{Owner: "octo", Repo: "other"}); err != nil {
		t.Fatal(err)
	}
	c, out, e := runIn(t, "", "--list", "--config", cfg)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if c != ExitOK || len(lines) != 2 || !strings.HasPrefix(lines[0], "octo/hello  "+ws.Path) ||
		!strings.Contains(lines[0], "(1 recovery snapshot)") || !strings.HasPrefix(lines[1], "octo/other") || strings.Contains(lines[1], "(") {
		t.Fatalf("list: %d %q %q", c, out, e)
	}

	// A wrong answer deletes nothing.
	if c, _, e := runIn(t, "nope\n", "--destroy", "octo/hello", "--config", cfg); c != ExitFailure || !strings.Contains(e, "nothing was deleted") {
		t.Fatalf("wrong confirm: %d %q", c, e)
	}
	if _, err := os.Stat(filepath.Join(ws.Path, "work.txt")); err != nil {
		t.Fatal(err)
	}
	// No answer at all deletes nothing either.
	if c, _, _ := runIn(t, "", "--destroy", "octo/hello", "--config", cfg); c != ExitFailure {
		t.Fatal("empty confirm accepted")
	}
	if c, _, e := runIn(t, "hello\n", "--destroy", "octo/nothere", "--config", cfg); c != ExitFailure || !strings.Contains(e, "no Gitbox workspace") {
		t.Fatalf("unknown: %d %q", c, e)
	}
	c, out, e = runIn(t, "hello\n", "--destroy", "octo/hello", "--config", cfg)
	if c != ExitOK || !strings.Contains(out, "deleted the workspace of octo/hello") || !strings.Contains(out, "recovery snapshots are kept (1)") {
		t.Fatalf("destroy: %d %q %q", c, out, e)
	}
	if _, err := os.Lstat(ws.Path); !os.IsNotExist(err) {
		t.Fatalf("workspace still there: %v", err)
	}
	if c, out, _ := runIn(t, "", "recover", "show", m.ID, "--config", cfg); c != ExitOK || !strings.Contains(out, "src/main.go") {
		t.Fatalf("snapshot lost: %d %q", c, out)
	}
	if c, out, _ := runIn(t, "", "--list", "--config", cfg); c != ExitOK || strings.Contains(out, "octo/hello") {
		t.Fatalf("list after destroy: %q", out)
	}
}

func TestDestroyRefusesDefault(t *testing.T) {
	cfg, _, _ := recoverFixture(t)
	for _, repo := range []string{"default", ""} {
		if c, _, _ := runIn(t, "default\n", "--destroy", repo, "--config", cfg); c == ExitOK {
			t.Errorf("--destroy %q accepted", repo)
		}
	}
}

func TestListShowsWorkspaceInUse(t *testing.T) {
	xdg, err := os.MkdirTemp("/dev/shm", "gbt-list-")
	if err != nil {
		t.Skip("no /dev/shm: ", err)
	}
	t.Cleanup(func() { os.RemoveAll(xdg) })
	os.Chmod(xdg, 0o700)
	t.Setenv("XDG_RUNTIME_DIR", xdg)
	base, _, err := runtimedir.Base()
	if err != nil {
		t.Skip("no runtime base: ", err)
	}
	cfg, root, _ := recoverFixture(t)
	mgr, _ := workspace.NewManager(filepath.Join(root, "workspaces"))
	for _, r := range []string{"busy", "idle"} {
		if _, err := mgr.Open(workspace.ID{Owner: "octo", Repo: r}); err != nil {
			t.Fatal(err)
		}
	}
	// This test process stands in for the supervisor of a session of
	// octo/busy.
	rt, err := runtimedir.Create(base, "00112233aabbccdd")
	if err != nil {
		t.Fatal(err)
	}
	meta, err := runtimedir.NewMeta("00112233aabbccdd", "octo/busy", "bwrap")
	if err == nil {
		err = rt.WriteMeta(meta)
	}
	if err != nil {
		t.Fatal(err)
	}
	c, out, e := runIn(t, "", "--list", "--config", cfg)
	if c != ExitOK || !strings.Contains(out, "octo/busy") || !strings.Contains(out, "(in use by a running Isolated session)") || strings.Count(out, "in use") != 1 {
		t.Fatalf("list: %d %q %q", c, out, e)
	}
	// And --destroy is refused while it runs: the session holds the
	// workspace lock.
	release, err := mgr.Lock(workspace.ID{Owner: "octo", Repo: "busy"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if c, _, e := runIn(t, "busy\n", "--destroy", "octo/busy", "--config", cfg); c != ExitFailure || e == "" {
		t.Fatalf("destroy while locked: %d %q", c, e)
	}
}
