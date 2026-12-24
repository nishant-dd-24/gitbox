//go:build !windows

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
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

func TestParseGit(t *testing.T) {
	good := map[string]GitArgs{
		"git octo/x status":                        {Action: "status"},
		"git default branches":                     {Action: "branches"},
		"git octo/x log main~2 --limit 5":          {Action: "log", Rev: "main~2", Limit: 5},
		"git octo/x diff --staged -- a.txt -b":     {Action: "diff", Staged: true, Paths: []string{"a.txt", "-b"}},
		"git octo/x save -m Fix -- a.txt":          {Action: "save", Message: "Fix", Paths: []string{"a.txt"}},
		"git octo/x upload":                        {Action: "upload"},
		"git octo/x upload --replace":              {Action: "upload", Replace: true},
		"git octo/x amend -m Better":               {Action: "amend", Message: "Better"},
		"git octo/x amend -- a.txt":                {Action: "amend", Paths: []string{"a.txt"}},
		"git octo/x copy abc --parent 2":           {Action: "copy", Rev: "abc", Parent: 2},
		"git octo/x rearrange abc":                 {Action: "rearrange", Rev: "abc", Steps: []string{}},
		"git octo/x rearrange abc 2 keep:1 drop:3": {Action: "rearrange", Rev: "abc", Steps: []string{"2", "keep:1", "drop:3"}},
		"git octo/x get":                           {Action: "get"},
		"git octo/x new-branch idea --from v1":     {Action: "new-branch", Branch: "idea", From: "v1"},
		"git default switch main":                  {Action: "switch", Branch: "main"},
		"git octo/x delete-branch idea":            {Action: "delete-branch", Branch: "idea"},
		"git octo/x combine idea":                  {Action: "combine", Rev: "idea"},
		"git octo/x conflicts":                     {Action: "conflicts"},
		"git octo/x conflicts a.txt":               {Action: "conflicts", Paths: []string{"a.txt"}},
		"git octo/x resolve --keep mine a b":       {Action: "resolve", Keep: "mine", Paths: []string{"a", "b"}},
		"git octo/x resolve a --keep edited -- -c": {Action: "resolve", Keep: "edited", Paths: []string{"a", "-c"}},
		"git default finish":                       {Action: "finish"},
		"git default abort":                        {Action: "abort"},
		"git octo/x kept":                          {Action: "kept"},
		"git octo/x forget-kept 3 1":               {Action: "forget-kept", Which: []int{3, 1}},
		"git octo/x forget-kept --older-than 30d":  {Action: "forget-kept", OlderThan: 30 * 24 * time.Hour},
		"git octo/x forget-kept --older-than 90m":  {Action: "forget-kept", OlderThan: 90 * time.Minute},
		"git octo/x forget-kept --all":             {Action: "forget-kept", All: true},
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
		"git octo/x status -m x", "git octo/x save a.txt", "git octo/x upload main",
		"git octo/x upload -m x", "git octo/x get --limit 2", "git octo/x upload -- a.txt", "git octo/x get --force",
		"git octo/x switch", "git octo/x switch a b", "git octo/x new-branch", "git octo/x switch x --from y",
		"git octo/x delete-branch", "git octo/x log --from x",
		"git octo/x combine", "git octo/x combine a b", "git octo/x conflicts a b", "git octo/x resolve a",
		"git octo/x resolve --keep mine", "git octo/x resolve --keep ours a", "git octo/x save --keep mine",
		"git octo/x finish x", "git octo/x abort --keep mine",
		"git octo/x discard a", "git octo/x revert", "git octo/x revert a --parent 0", "git octo/x revert a --hard",
		"git octo/x reset", "git octo/x reset a --soft --hard", "git octo/x reset a --parent 1", "git octo/x reset a -- f",
		"git octo/x log --hard", "git octo/x get --replace", "git octo/x reset a --replace",
		"git octo/x amend", "git octo/x amend a.txt -m x", "git octo/x amend --replace -m x",
		"git octo/x rearrange", "git octo/x rearrange a bogus:1", "git octo/x rearrange a 0", "git octo/x rearrange a fold:x", "git octo/x copy", "git octo/x copy a b", "git octo/x copy a -m x", "git octo/x amend -m x --parent 1",
		"git octo/x kept 1", "git octo/x forget-kept", "git octo/x forget-kept 0", "git octo/x forget-kept x",
		"git octo/x forget-kept 501", "git octo/x forget-kept 1 --all", "git octo/x forget-kept --all --older-than 1d",
		"git octo/x forget-kept --older-than 30s", "git octo/x forget-kept --older-than 4000d", "git octo/x forget-kept --older-than soon",
		"git octo/x status --all", "git octo/x kept --older-than 1d",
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

type inProcess struct{ dir, remote string }

func (r inProcess) RunGit(ctx context.Context, c app.Call) ([]byte, error) {
	remote := ""
	if c.Network {
		remote = r.remote
	}
	return json.Marshal(gitop.Run(r.dir, remote, bytes.NewReader(c.Request)))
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
	a := &app.App{Repo: "octo/x", Runner: inProcess{dir: dir}}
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

func TestUploadAsksFirstAndGetListsArrivals(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	run := func(dir string, args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ada", "-c", "user.email=a@example.com"}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	remote, dir, other := t.TempDir(), t.TempDir(), t.TempDir()
	run(remote, "init", "-q", "--bare", "-b", "main")
	run(dir, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x\n"), 0o644)
	run(dir, "add", "a.txt")
	run(dir, "commit", "-q", "-m", "Add a.txt")
	a := &app.App{Repo: "octo/x", Runner: inProcess{dir: dir, remote: remote}}
	var out, errb bytes.Buffer
	env := Env{Stdin: strings.NewReader("n\n"), Stdout: &out, Stderr: &errb}
	if code := runUpload(context.Background(), a, env); code != ExitFailure {
		t.Fatalf("uploaded without a yes: %d", code)
	}
	if !strings.Contains(out.String(), "not on GitHub yet") || !strings.Contains(out.String(), "Add a.txt") {
		t.Fatalf("review:\n%s", out.String())
	}
	if c := exec.Command("git", "-C", remote, "rev-parse", "-q", "--verify", "main"); c.Run() == nil {
		t.Fatal("uploaded without a yes")
	}
	env.Stdin = strings.NewReader("y\n")
	if code := runUpload(context.Background(), a, env); code != ExitOK {
		t.Fatalf("upload: %d\n%s", code, errb.String())
	}
	if run(remote, "rev-parse", "main") != run(dir, "rev-parse", "HEAD") {
		t.Fatal("GitHub does not have main")
	}

	run(other, "clone", "-q", remote, ".")
	os.WriteFile(filepath.Join(other, "b.txt"), []byte("b\n"), 0o644)
	run(other, "add", "b.txt")
	run(other, "commit", "-q", "-m", "Add b\x1b[31m")
	run(other, "push", "-q", "origin", "main")
	out.Reset()
	if code := runGet(context.Background(), a, env); code != ExitOK {
		t.Fatalf("get: %d\n%s", code, errb.String())
	}
	if !strings.Contains(out.String(), "Got 1 new checkpoint on main") || strings.Contains(out.String(), "\x1b") {
		t.Fatalf("get:\n%q", out.String())
	}
	out.Reset()
	if code := runGet(context.Background(), a, env); code != ExitOK || !strings.Contains(out.String(), "up to date") {
		t.Fatalf("get again: %d\n%s", code, out.String())
	}
}

func TestBranchCommands(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ada", "-c", "user.email=a@example.com"}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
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
	run("checkout", "-q", "-b", "idea")
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b\n"), 0o644)
	run("add", "b.txt")
	run("commit", "-q", "-m", "Idea")
	idea := run("rev-parse", "HEAD")
	a := &app.App{Repo: "octo/x", Runner: inProcess{dir: dir}}
	ctx := context.Background()
	var out, errb bytes.Buffer
	env := Env{Stdout: &out, Stderr: &errb}

	// Switching with an unsaved change asks; no means nothing changes.
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("edited\n"), 0o644)
	env.Stdin = strings.NewReader("n\n")
	if code := runSwitch(ctx, a, "main", env); code != ExitFailure || run("branch", "--show-current") != "idea" {
		t.Fatalf("switched without a yes: %d", code)
	}
	if !strings.Contains(out.String(), "a.txt") {
		t.Fatalf("unsaved change not listed:\n%s", out.String())
	}
	env.Stdin = strings.NewReader("y\n")
	if code := runSwitch(ctx, a, "main", env); code != ExitOK || run("branch", "--show-current") != "main" {
		t.Fatalf("switch: %d\n%s", code, errb.String())
	}

	// Deleting idea: a yes, then its name typed, both from one stream.
	env.Stdin = strings.NewReader("y\nwrong\n")
	if code := runDeleteBranch(ctx, a, "octo/x", "idea", env); code != ExitFailure || run("branch", "--list", "idea") == "" {
		t.Fatalf("deleted with the wrong name: %d", code)
	}
	out.Reset()
	env.Stdin = strings.NewReader("y\nidea\n")
	if code := runDeleteBranch(ctx, a, "octo/x", "idea", env); code != ExitOK || run("branch", "--list", "idea") != "" {
		t.Fatalf("delete: %d\n%s", code, errb.String())
	}
	if !strings.Contains(out.String(), "new-branch idea --from "+idea) {
		t.Fatalf("no way back shown:\n%s", out.String())
	}
}

// Combining asks first, lists conflicts with the next steps, shows both
// versions with each line escaped, and finishes or aborts after a yes.
func TestCombineCommands(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ada", "-c", "user.email=a@example.com"}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(name, text, msg string) {
		t.Helper()
		os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644)
		run("add", name)
		run("commit", "-q", "-m", msg)
	}
	run("init", "-q", "-b", "main")
	commit("a.txt", "x\n", "Add a.txt")
	run("checkout", "-q", "-b", "idea")
	commit("a.txt", "theirs \x1b[31mred\n", "Idea")
	run("checkout", "-q", "main")
	commit("a.txt", "mine\n", "Main")
	start := run("rev-parse", "HEAD")
	a := &app.App{Repo: "octo/x", Runner: inProcess{dir: dir}, Identity: &gitop.Identity{Name: "Ada", Email: "a@example.com"}}
	ctx := context.Background()
	var out, errb bytes.Buffer
	env := Env{Stdout: &out, Stderr: &errb}

	env.Stdin = strings.NewReader("n\n")
	if code := runCombine(ctx, a, "octo/x", "idea", env); code != ExitFailure || run("rev-parse", "HEAD") != start {
		t.Fatalf("combined without a yes: %d", code)
	}
	if !strings.Contains(out.String(), "Idea") {
		t.Fatalf("incoming checkpoint not listed:\n%s", out.String())
	}
	out.Reset()
	env.Stdin = strings.NewReader("y\n")
	if code := runCombine(ctx, a, "octo/x", "idea", env); code != ExitOK || !strings.Contains(out.String(), "conflicts PATH") {
		t.Fatalf("combine: %d\n%s%s", code, out.String(), errb.String())
	}
	out.Reset()
	if code := runConflicts(ctx, a, "octo/x", []string{"a.txt"}, env); code != ExitOK {
		t.Fatalf("conflicts: %d %s", code, errb.String())
	}
	if s := out.String(); strings.Contains(s, "\x1b") || !strings.Contains(s, "│ mine") || !strings.Contains(s, "│ theirs") {
		t.Fatalf("versions:\n%q", s)
	}

	// Abort asks; yes goes back.
	env.Stdin = strings.NewReader("n\n")
	if code := runAbort(ctx, a, env); code != ExitFailure {
		t.Fatalf("aborted without a yes: %d", code)
	}
	env.Stdin = strings.NewReader("y\n")
	if code := runAbort(ctx, a, env); code != ExitOK || run("rev-parse", "HEAD") != start || run("status", "--porcelain") != "" {
		t.Fatalf("abort: %d %s", code, errb.String())
	}

	// Again, settled with mine, then finished after a yes.
	env.Stdin = strings.NewReader("y\n")
	runCombine(ctx, a, "octo/x", "idea", env)
	out.Reset()
	if code := runResolve(ctx, a, "octo/x", GitArgs{Keep: "mine", Paths: []string{"a.txt"}}, env); code != ExitOK || !strings.Contains(out.String(), "finish") {
		t.Fatalf("resolve: %d\n%s%s", code, out.String(), errb.String())
	}
	env.Stdin = strings.NewReader("y\n")
	if code := runFinish(ctx, a, "octo/x", env); code != ExitOK || run("rev-list", "--count", "HEAD") != "4" {
		t.Fatalf("finish: %d %s", code, errb.String())
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "mine\n" {
		t.Fatalf("a.txt = %q", b)
	}
}

// Undo commands ask first; a hard reset that throws changes away also
// needs the branch's name typed; a merge commit's sides are listed.
func TestUndoCommands(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ada", "-c", "user.email=a@example.com"}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(name, text, msg string) {
		t.Helper()
		os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644)
		run("add", name)
		run("commit", "-q", "-m", msg)
	}
	run("init", "-q", "-b", "main")
	commit("a.txt", "one\n", "One")
	first := run("rev-parse", "HEAD")
	commit("a.txt", "two\n", "Two")
	a := &app.App{Repo: "octo/x", Runner: inProcess{dir: dir}, Identity: &gitop.Identity{Name: "Ada", Email: "a@example.com"}}
	ctx := context.Background()
	var out, errb bytes.Buffer
	env := Env{Stdout: &out, Stderr: &errb}
	read := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return string(b)
	}

	// Discard.
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("oops\n"), 0o644)
	env.Stdin = strings.NewReader("n\n")
	if code := runDiscard(ctx, a, nil, env); code != ExitFailure || read("a.txt") != "oops\n" {
		t.Fatalf("discarded without a yes: %d", code)
	}
	env.Stdin = strings.NewReader("y\n")
	if code := runDiscard(ctx, a, nil, env); code != ExitOK || read("a.txt") != "two\n" {
		t.Fatalf("discard: %d %s", code, errb.String())
	}

	// Revert shows the change, then records the undo.
	out.Reset()
	env.Stdin = strings.NewReader("y\n")
	if code := runRevert(ctx, a, "octo/x", GitArgs{Rev: "HEAD"}, env); code != ExitOK || read("a.txt") != "one\n" {
		t.Fatalf("revert: %d %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "-one") || !strings.Contains(out.String(), "+two") {
		t.Fatalf("change not shown:\n%s", out.String())
	}

	// A merge lists its sides and stops.
	run("checkout", "-q", "-b", "idea", first)
	commit("b.txt", "b\n", "Idea")
	run("checkout", "-q", "main")
	run("merge", "-q", "--no-edit", "idea")
	out.Reset()
	if code := runRevert(ctx, a, "octo/x", GitArgs{Rev: "HEAD"}, env); code != ExitFailure || !strings.Contains(out.String(), "--parent N") || !strings.Contains(out.String(), "2  ") {
		t.Fatalf("merge revert: %d\n%s", code, out.String())
	}

	// Hard reset with unsaved changes needs the branch name typed.
	head := run("rev-parse", "HEAD")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("unsaved\n"), 0o644)
	env.Stdin = strings.NewReader("y\nmaster\n")
	if code := runReset(ctx, a, "octo/x", GitArgs{Rev: first, Mode: "hard"}, env); code != ExitFailure || run("rev-parse", "HEAD") != head || read("a.txt") != "unsaved\n" {
		t.Fatalf("hard reset with the wrong name: %d", code)
	}
	out.Reset()
	env.Stdin = strings.NewReader("y\nmain\n")
	if code := runReset(ctx, a, "octo/x", GitArgs{Rev: first, Mode: "hard"}, env); code != ExitOK || run("rev-parse", "HEAD") != first || read("a.txt") != "one\n" {
		t.Fatalf("hard reset: %d %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "reset "+head) || !strings.Contains(out.String(), "would leave the branch") {
		t.Fatalf("reset output:\n%s", out.String())
	}
}

// Replacing GitHub's copy needs the branch name typed, lists what leaves
// GitHub, and says where it is kept.
func TestReplaceCommand(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	run := func(dir string, args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ada", "-c", "user.email=a@example.com"}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(dir, name, msg string) {
		t.Helper()
		os.WriteFile(filepath.Join(dir, name), []byte(msg+"\n"), 0o644)
		run(dir, "add", name)
		run(dir, "commit", "-q", "-m", msg)
	}
	remote, dir, other := t.TempDir(), t.TempDir(), t.TempDir()
	run(remote, "init", "-q", "--bare", "-b", "main")
	run(dir, "init", "-q", "-b", "main")
	commit(dir, "a.txt", "Start")
	run(dir, "push", "-q", remote, "main:main")
	run(other, "clone", "-q", remote, ".")
	commit(other, "b.txt", "Their work")
	run(other, "push", "-q", "origin", "main")
	theirs := run(other, "rev-parse", "HEAD")
	commit(dir, "c.txt", "My work")

	a := &app.App{Repo: "octo/x", Runner: inProcess{dir: dir, remote: remote}}
	ctx := context.Background()
	var out, errb bytes.Buffer
	env := Env{Stdout: &out, Stderr: &errb, Stdin: strings.NewReader("y\n")}
	if code := runReplace(ctx, a, "octo/x", env); code != ExitFailure || run(remote, "rev-parse", "main") != theirs {
		t.Fatalf("replaced on a y: %d\n%s%s", code, out.String(), errb.String())
	}
	if !strings.Contains(out.String(), "Their work") || !strings.Contains(out.String(), "My work") ||
		!strings.Contains(out.String(), gitop.ReplacedRef("main", theirs)) {
		t.Fatalf("review:\n%s", out.String())
	}
	out.Reset()
	env.Stdin = strings.NewReader("main\n")
	if code := runReplace(ctx, a, "octo/x", env); code != ExitOK {
		t.Fatalf("replace: %d\n%s%s", code, out.String(), errb.String())
	}
	if run(remote, "rev-parse", "main") != run(dir, "rev-parse", "HEAD") || run(dir, "rev-parse", gitop.ReplacedRef("main", theirs)) != theirs {
		t.Fatal("not replaced, or their work not kept")
	}
	if !strings.Contains(out.String(), "combine "+theirs) {
		t.Fatalf("no way back shown:\n%s", out.String())
	}
}

func TestAmendCommand(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ada", "-c", "user.email=a@example.com"}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644)
	run("add", "a.txt")
	run("commit", "-q", "-m", "Frist")
	old := run("rev-parse", "HEAD")
	a := &app.App{Repo: "octo/x", Runner: inProcess{dir: dir}, Identity: &gitop.Identity{Name: "Ada", Email: "a@example.com"}}
	ctx := context.Background()
	var out, errb bytes.Buffer
	env := Env{Stdout: &out, Stderr: &errb, Stdin: strings.NewReader("n\n")}
	g := GitArgs{Action: "amend", Message: "First"}
	if code := runAmend(ctx, a, g, "octo/x", env); code != ExitFailure || run("rev-parse", "HEAD") != old {
		t.Fatalf("amended without a yes: %d", code)
	}
	env.Stdin = strings.NewReader("y\n")
	if code := runAmend(ctx, a, g, "octo/x", env); code != ExitOK {
		t.Fatalf("amend: %d %s", code, errb.String())
	}
	if run("log", "-1", "--format=%s") != "First" || !strings.Contains(out.String(), "reset "+old) || !strings.Contains(out.String(), "Frist") {
		t.Fatalf("output:\n%s", out.String())
	}
}

func TestCopyCommand(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ada", "-c", "user.email=a@example.com"}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(name, msg string) {
		os.WriteFile(filepath.Join(dir, name), []byte(msg+"\n"), 0o644)
		run("add", name)
		run("commit", "-q", "-m", msg)
	}
	run("init", "-q", "-b", "main")
	commit("a.txt", "Start")
	run("checkout", "-q", "-b", "idea")
	commit("b.txt", "Idea")
	idea := run("rev-parse", "HEAD")
	run("checkout", "-q", "main")
	run("merge", "-q", "--no-ff", "-m", "Merge idea", "idea")
	merge := run("rev-parse", "HEAD")
	run("reset", "-q", "--hard", "HEAD~1")
	a := &app.App{Repo: "octo/x", Runner: inProcess{dir: dir}, Identity: &gitop.Identity{Name: "Ada", Email: "a@example.com"}}
	ctx := context.Background()
	var out, errb bytes.Buffer
	env := Env{Stdout: &out, Stderr: &errb, Stdin: strings.NewReader("y\n")}
	if code := runCopy(ctx, a, "octo/x", GitArgs{Action: "copy", Rev: merge}, env); code != ExitFailure || !strings.Contains(out.String(), "--parent N") {
		t.Fatalf("copy a merge without a side: %d\n%s", code, out.String())
	}
	out.Reset()
	if code := runCopy(ctx, a, "octo/x", GitArgs{Action: "copy", Rev: idea}, env); code != ExitOK {
		t.Fatalf("copy: %d %s", code, errb.String())
	}
	if run("log", "-1", "--format=%s") != "Idea" || !strings.Contains(out.String(), "b.txt") {
		t.Fatalf("output:\n%s", out.String())
	}
}

func TestRearrangeCommand(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ada", "-c", "user.email=a@example.com"}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(name, body, msg string) {
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
		run("add", name)
		run("commit", "-q", "-m", msg)
	}
	run("init", "-q", "-b", "main")
	commit("a.txt", "a\n", "Start")
	base := run("rev-parse", "HEAD")
	commit("b.txt", "1\n", "Add b")
	commit("c.txt", "c\n", "Add c")
	commit("b.txt", "2\n", "Change b")
	old := run("rev-parse", "HEAD")
	a := &app.App{Repo: "octo/x", Runner: inProcess{dir: dir}, Identity: &gitop.Identity{Name: "Ada", Email: "a@example.com"}}
	ctx := context.Background()
	var out, errb bytes.Buffer
	env := Env{Stdout: &out, Stderr: &errb, Stdin: strings.NewReader("y\n")}

	if code := runRearrange(ctx, a, "octo/x", GitArgs{Rev: base}, env); code != ExitOK ||
		!strings.Contains(out.String(), "  1  ") || !strings.Contains(out.String(), "Change b") || !strings.Contains(out.String(), "rearrange "+base[:12]+" 2 1 3") {
		t.Fatalf("list: %d\n%s", code, out.String())
	}
	if code := runRearrange(ctx, a, "octo/x", GitArgs{Rev: base, Steps: []string{"1", "2"}}, env); code != ExitUsage {
		t.Fatalf("a number left out: %d", code)
	}
	if code := runRearrange(ctx, a, "octo/x", GitArgs{Rev: base, Steps: []string{"1", "1", "2"}}, env); code != ExitUsage {
		t.Fatalf("a number twice: %d", code)
	}
	env.Stdin = strings.NewReader("n\n")
	if code := runRearrange(ctx, a, "octo/x", GitArgs{Rev: base, Steps: []string{"2", "1", "3"}}, env); code != ExitFailure || run("rev-parse", "HEAD") != old {
		t.Fatalf("declined: %d", code)
	}

	// Drop "Add c" and fold "Change b" into "Add b".
	out.Reset()
	env.Stdin = strings.NewReader("y\n")
	if code := runRearrange(ctx, a, "octo/x", GitArgs{Rev: base, Steps: []string{"1", "fold:3", "drop:2"}}, env); code != ExitOK {
		t.Fatalf("rearrange: %d %s", code, errb.String())
	}
	if got := run("log", "--format=%s", base+"..HEAD"); got != "Add b" || !strings.Contains(out.String(), "reset "+old+" --hard") || !strings.Contains(out.String(), "leave out") {
		t.Fatalf("after: %q\n%s", got, out.String())
	}

	// A conflict: settle, finish into the next, settle, finish.
	run("reset", "-q", "--hard", old)
	out.Reset()
	env.Stdin = strings.NewReader("y\n")
	if code := runRearrange(ctx, a, "octo/x", GitArgs{Rev: base, Steps: []string{"3", "2", "1"}}, env); code != ExitOK || !strings.Contains(out.String(), "the checkpoint being placed") {
		t.Fatalf("conflict: %d\n%s%s", code, out.String(), errb.String())
	}
	out.Reset()
	if code := runConflicts(ctx, a, "octo/x", []string{"b.txt"}, env); code != ExitOK || !strings.Contains(out.String(), "arranged so far") {
		t.Fatalf("conflicts: %d\n%s", code, out.String())
	}
	runResolve(ctx, a, "octo/x", GitArgs{Keep: "theirs", Paths: []string{"b.txt"}}, env)
	out.Reset()
	env.Stdin = strings.NewReader("y\n")
	if code := runFinish(ctx, a, "octo/x", env); code != ExitFailure || !strings.Contains(out.String(), "b.txt") {
		t.Fatalf("finish into the next conflict: %d\n%s%s", code, out.String(), errb.String())
	}
	runResolve(ctx, a, "octo/x", GitArgs{Keep: "mine", Paths: []string{"b.txt"}}, env)
	out.Reset()
	env.Stdin = strings.NewReader("y\n")
	if code := runFinish(ctx, a, "octo/x", env); code != ExitOK || !strings.Contains(out.String(), "Rearranged") {
		t.Fatalf("finish: %d\n%s%s", code, out.String(), errb.String())
	}
	// Settled with mine, "Add b" changes nothing any more, so it is left out.
	if got := run("log", "--format=%s", base+"..HEAD"); got != "Add c\nChange b" {
		t.Fatalf("after settling: %q", got)
	}
}

func TestExplainRespectsSetting(t *testing.T) {
	var b bytes.Buffer
	explain(Env{}, &b, "save")
	if b.String() != app.ExplainCheckpoint+"\n" {
		t.Fatalf("on: %q", b.String())
	}
	b.Reset()
	explain(Env{quiet: true}, &b, "save")
	if b.Len() != 0 {
		t.Fatalf("off: %q", b.String())
	}
	explain(Env{quiet: true}, &b, "reset")
	if b.String() != app.ExplainReset+"\n" {
		t.Fatalf("a warning was left out: %q", b.String())
	}
}
