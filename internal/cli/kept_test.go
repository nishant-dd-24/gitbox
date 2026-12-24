//go:build !windows

package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
)

// Kept checkpoints are listed newest first, and forgetting one needs the
// count typed back; a wrong count or a missing number changes nothing.
func TestKeptCommands(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ada", "-c", "user.email=a@example.com"}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_COMMITTER_DATE=2020-01-02T00:00:00Z", "GIT_AUTHOR_DATE=2020-01-02T00:00:00Z")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x\n"), 0o644)
	run("add", "a.txt")
	run("commit", "-q", "-m", "Add a.txt")
	base := run("rev-parse", "HEAD")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("y\n"), 0o644)
	run("commit", "-q", "-am", "Old idea")
	old := run("rev-parse", "HEAD")
	run("reset", "-q", "--hard", base)
	run("update-ref", "refs/gitbox/reset/main/"+old, old)
	run("update-ref", "refs/gitbox/deleted/spare/"+base, base)

	a := &app.App{Repo: "octo/x", Runner: inProcess{dir: dir}}
	ctx := context.Background()
	var out, errb bytes.Buffer
	env := Env{Stdout: &out, Stderr: &errb, quiet: true}

	if code := runKept(ctx, a, "octo/x", env); code != ExitOK {
		t.Fatalf("kept: %d %s", code, errb.String())
	}
	for _, want := range []string{"Old idea", "went back from it", "deleted branch", "holds 1 checkpoint that no branch has", "forget-kept"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("kept list lacks %q:\n%s", want, out.String())
		}
	}
	refs := func() string { return run("for-each-ref", "--format=%(refname)", "refs/gitbox/") }

	for _, c := range []struct {
		g     GitArgs
		input string
	}{
		{GitArgs{Which: []int{3}}, "1\n"},          // no third checkpoint
		{GitArgs{Which: []int{1, 2}}, "1\n"},       // wrong count typed
		{GitArgs{All: true}, ""},                   // no answer
		{GitArgs{OlderThan: 24 * time.Hour}, "\n"}, // both match; empty answer
	} {
		before := refs()
		env.Stdin = strings.NewReader(c.input)
		if code := runForgetKept(ctx, a, "octo/x", c.g, env); code != ExitFailure || refs() != before {
			t.Fatalf("%+v forgot without the count: %d", c.g, code)
		}
	}

	out.Reset()
	env.Stdin = strings.NewReader("1\n")
	// Both share one date, so the order is by ref; find the reset one.
	n := 1
	if !strings.HasPrefix(firstKept(t, a), "refs/gitbox/reset/") {
		n = 2
	}
	if code := runForgetKept(ctx, a, "octo/x", GitArgs{Which: []int{n}}, env); code != ExitOK {
		t.Fatalf("forget: %d %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "cannot be brought back") || refs() != "refs/gitbox/deleted/spare/"+base {
		t.Fatalf("forget:\n%s\nrefs: %s", out.String(), refs())
	}
	out.Reset()
	env.Stdin = strings.NewReader("1\n")
	if code := runForgetKept(ctx, a, "octo/x", GitArgs{All: true}, env); code != ExitOK || refs() != "" {
		t.Fatalf("forget all: %d %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "no work is lost") {
		t.Fatalf("a checkpoint still on main was not called safe:\n%s", out.String())
	}
}

func firstKept(t *testing.T, a *app.App) string {
	t.Helper()
	l, _, err := a.Kept(context.Background())
	if err != nil || len(l) == 0 {
		t.Fatalf("kept: %v", err)
	}
	return l[0].Ref
}
