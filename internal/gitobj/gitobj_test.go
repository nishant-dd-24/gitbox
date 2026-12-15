package gitobj

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func git(t *testing.T, dir, stdin string, env []string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Stdin = strings.NewReader(stdin)
	c.Env = append(append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "HOME="+dir), env...)
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// The ids match what git itself writes for the same files and commit.
func TestMatchesGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	git(t, dir, "", nil, "init", "-q", "--object-format=sha1")
	files := map[string]struct{ mode, body string }{
		"README":           {ModeFile, "hello\n"},
		"a/b/c.txt":        {ModeFile, ""},
		"a/b.txt":          {ModeFile, "sorted before the a/b directory\n"},
		"a-b":              {ModeFile, "x"},
		"a.c":              {ModeFile, "y"},
		"bin/run":          {ModeExec, "#!/bin/sh\n"},
		"link":             {ModeSymlink, "README"},
		"name with space":  {ModeFile, "z\n"},
		"ünïcode/файл.txt": {ModeFile, "u\n"},
	}
	var list []File
	var info strings.Builder
	for p, f := range files {
		id := Blob([]byte(f.body))
		got := git(t, dir, f.body, nil, "hash-object", "-w", "--no-filters", "--stdin")
		if got != string(id) {
			t.Fatalf("blob %q: %s, git says %s", p, id, got)
		}
		list = append(list, File{p, f.mode, id})
		info.WriteString(f.mode + " " + string(id) + "\t" + p + "\x00")
	}
	tree, objs, err := Tree(list)
	if err != nil {
		t.Fatal(err)
	}
	if objs[len(objs)-1].ID != tree {
		t.Fatal("root tree is not last")
	}
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "idx")}
	git(t, dir, info.String(), env, "update-index", "-z", "--add", "--index-info")
	if got := git(t, dir, "", env, "write-tree"); got != string(tree) {
		t.Fatalf("tree %s, git says %s", tree, got)
	}
	for _, o := range objs {
		if got := git(t, dir, "", nil, "cat-file", "tree", string(o.ID)); got == "" && len(o.Body) > 0 {
			t.Fatalf("tree %s missing", o.ID)
		}
	}
	when := time.Date(2026, 12, 15, 20, 47, 34, 0, time.FixedZone("x", 3600))
	sig := Signature{"Gitbox recovery", "recovery@gitbox.invalid", when}
	msg := "Recovery snapshot\n\nSecond paragraph.\n"
	root, _, err := Commit(tree, nil, sig, sig, msg)
	if err != nil {
		t.Fatal(err)
	}
	date := fmt.Sprintf("@%d +0000", when.Unix())
	cenv := []string{"GIT_AUTHOR_NAME=" + sig.Name, "GIT_AUTHOR_EMAIL=" + sig.Email, "GIT_AUTHOR_DATE=" + date,
		"GIT_COMMITTER_NAME=" + sig.Name, "GIT_COMMITTER_EMAIL=" + sig.Email, "GIT_COMMITTER_DATE=" + date}
	if got := git(t, dir, msg, cenv, "commit-tree", string(tree)); got != string(root) {
		t.Fatalf("root commit %s, git says %s", root, got)
	}
	child, _, err := Commit(tree, []ID{root}, sig, sig, msg)
	if err != nil {
		t.Fatal(err)
	}
	if got := git(t, dir, msg, cenv, "commit-tree", string(tree), "-p", string(root)); got != string(child) {
		t.Fatalf("commit %s, git says %s", child, got)
	}
}

func TestTreeRefuses(t *testing.T) {
	id := Blob(nil)
	for name, list := range map[string][]File{
		"twice":       {{"a", ModeFile, id}, {"a", ModeFile, id}},
		"file is dir": {{"a", ModeFile, id}, {"a/b", ModeFile, id}},
		"dir is file": {{"a/b", ModeFile, id}, {"a", ModeFile, id}},
		"dot dot":     {{"a/../b", ModeFile, id}},
		"empty part":  {{"a//b", ModeFile, id}},
		"absolute":    {{"/a", ModeFile, id}},
		"bad mode":    {{"a", "100664", id}},
		"bad id":      {{"a", ModeFile, "xyz"}},
	} {
		if _, _, err := Tree(list); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	sig := Signature{"a", "b", time.Unix(0, 0)}
	if _, _, err := Commit(id, nil, sig, sig, "no newline"); err == nil {
		t.Error("message without a newline accepted")
	}
	if _, _, err := Commit(id, nil, Signature{"a<", "b", time.Unix(0, 0)}, sig, "m\n"); err == nil {
		t.Error("bad name accepted")
	}
}
