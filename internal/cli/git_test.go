package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

func TestParseGit(t *testing.T) {
	good := map[string]GitArgs{
		"git octo/x status":                    {Action: "status"},
		"git default branches":                 {Action: "branches"},
		"git octo/x log main~2 --limit 5":      {Action: "log", Rev: "main~2", Limit: 5},
		"git octo/x diff --staged -- a.txt -b": {Action: "diff", Staged: true, Paths: []string{"a.txt", "-b"}},
		"git octo/x save -m Fix -- a.txt":      {Action: "save", Message: "Fix", Paths: []string{"a.txt"}},
	}
	for line, want := range good {
		o, err := Parse(strings.Fields(line))
		if err != nil || o.Command != CmdGit || !reflect.DeepEqual(o.Git, want) {
			t.Errorf("%s: %+v %v", line, o, err)
		}
	}
	if o, _ := Parse(strings.Fields("git default status")); o.Repo != "" {
		t.Errorf("default workspace repo = %q", o.Repo)
	}
	for _, line := range []string{
		"git", "git octo/x", "git octo/x push", "git octo/x status extra", "git octo/x log a b",
		"git octo/x log --limit 0", "git octo/x status --limit 3", "git octo/x status --staged",
		"git octo/x diff a.txt", "git octo/x log -- a", "git octo/x status --force",
		"git octo/x status -m x", "git octo/x save a.txt",
	} {
		if _, err := Parse(strings.Fields(line)); !errors.Is(err, ErrUsage) {
			t.Errorf("%s: %v", line, err)
		}
	}
}

// Names from the repository are shown on one line with control
// characters escaped, so a file or commit cannot forge output.
func TestGitOutputEscapes(t *testing.T) {
	var b bytes.Buffer
	evil := "a\x1b]0;pwned\x07\nOn branch main"
	showStatus(&b, &gitop.Status{Branch: "main", Files: []gitop.File{{Path: evil, Kind: gitop.KindChanged, Index: ".", Worktree: "M"}}})
	showLog(&b, &gitop.Log{Commits: []gitop.Commit{{ID: strings.Repeat("a", 40), Author: evil, Subject: evil}}})
	showDiff(&b, &gitop.Diff{Files: []gitop.DiffFile{{Path: evil}}, Patch: "+x\x1b[2J\n"}, false)
	showProblem(&b, &app.Problem{What: "Git could not read the history.", Details: evil})
	out := b.String()
	if strings.ContainsAny(out, "\x1b\x07") || strings.Count(out, "\nOn branch main") != 0 {
		t.Fatalf("output not escaped:\n%s", out)
	}
}

type inProcess struct{ dir string }

func (r inProcess) RunGit(ctx context.Context, name string, req []byte, write bool) ([]byte, error) {
	return json.Marshal(gitop.Run(r.dir, bytes.NewReader(req)))
}

func TestSaveAsksFirst(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "Ada"}, {"config", "user.email", "a@example.com"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x\n"), 0o644)
	a := &app.App{Repo: "octo/x", Runner: inProcess{dir}}
	head := func() string {
		out, _ := exec.Command("git", "-C", dir, "log", "--format=%s").Output()
		return strings.TrimSpace(string(out))
	}
	var out, errb bytes.Buffer
	env := Env{Stdin: strings.NewReader("\nn\n"), Stdout: &out, Stderr: &errb}
	if code := runSave(context.Background(), a, GitArgs{Action: "save"}, env); code != ExitFailure || head() != "" {
		t.Fatalf("saved without a yes: %d %q", code, head())
	}
	if !strings.Contains(out.String(), "[Add a.txt]") || !strings.Contains(errb.String(), "nothing was changed") {
		t.Fatalf("review:\n%s\n%s", out.String(), errb.String())
	}
	env.Stdin = strings.NewReader("\ny\n")
	if code := runSave(context.Background(), a, GitArgs{Action: "save"}, env); code != ExitOK || head() != "Add a.txt" {
		t.Fatalf("saved: %d %q\n%s", code, head(), errb.String())
	}
}
