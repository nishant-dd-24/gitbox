package cli

import (
	"bytes"
	"errors"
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
