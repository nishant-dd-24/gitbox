package recovery

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

func TestParseList(t *testing.T) {
	commit := strings.Repeat("a", 40)
	var b bytes.Buffer
	in := &Listing{Mode: ListGit, Commit: commit, Branch: "feature/x", Files: []string{"a.go", "dir/b c.txt", "../escape"}}
	if err := WriteList(&b, in); err != nil {
		t.Fatal(err)
	}
	got, err := ParseList(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("got %+v", got)
	}
	ok := b.Bytes()
	for name, bad := range map[string][]byte{
		"empty":          nil,
		"cut short":      ok[:len(ok)-1],
		"wrong magic":    []byte("gitbox-snaplist-2\x00git\x00\x00\x00"),
		"unknown mode":   []byte(listMagic + "\x00tar\x00\x00\x00"),
		"bad commit":     []byte(listMagic + "\x00git\x00HEAD\x00\x00"),
		"short commit":   []byte(listMagic + "\x00git\x00abc123\x00\x00"),
		"walk commit":    []byte(listMagic + "\x00walk\x00" + commit + "\x00\x00"),
		"missing fields": []byte(listMagic + "\x00git\x00"),
	} {
		if _, err := ParseList(bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A branch name that is not safe to show is dropped, not trusted.
	got, err = ParseList([]byte(listMagic + "\x00git\x00" + commit + "\x00ma\x1bin\x00x\x00"))
	if err != nil || got.Branch != "" || len(got.Files) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	// Too many entries.
	var big bytes.Buffer
	big.WriteString(listMagic + "\x00walk\x00\x00\x00")
	for i := 0; i <= maxListEntries; i++ {
		big.WriteString("f\x00")
	}
	if _, err := ParseList(big.Bytes()); err == nil {
		t.Fatal("over-long list accepted")
	}
}

func TestListWalk(t *testing.T) {
	ws := t.TempDir()
	write := func(p string) {
		t.Helper()
		full := filepath.Join(ws, p)
		os.MkdirAll(filepath.Dir(full), 0o700)
		if err := os.WriteFile(full, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt")
	write("src/b.go")
	write(".git") // a .git file naming a repository elsewhere
	write("vendor/m/.git/config")
	write("vendor/m/c.go")
	fsafetest.Link(t, t.TempDir(), filepath.Join(ws, "link")) // listed, never walked into
	os.Mkdir(filepath.Join(ws, "empty"), 0o700)
	l, err := listWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(l.Files)
	want := []string{"a.txt", "link", "src/b.go", "vendor/m/c.go"}
	if l.Mode != ListWalk || !reflect.DeepEqual(l.Files, want) || l.Commit != "" {
		t.Fatalf("%+v", l)
	}
}

// The lister runs git on a repository the sandbox could have written, so
// it must not run what the repository configures.
func TestListGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ws := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", ws}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+t.TempDir(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(ws, "tracked.go"), []byte("package x"), 0o600)
	os.WriteFile(filepath.Join(ws, ".gitignore"), []byte("*.log\n"), 0o600)
	git("add", ".")
	git("commit", "-q", "-m", "one")
	os.WriteFile(filepath.Join(ws, "new.txt"), []byte("new"), 0o600)
	os.WriteFile(filepath.Join(ws, "debug.log"), []byte("ignored"), 0o600)
	marker := filepath.Join(t.TempDir(), "ran")
	git("config", "core.fsmonitor", "touch "+marker+"; false")
	l, err := listWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the repository's fsmonitor command ran")
	}
	sort.Strings(l.Files)
	want := []string{".gitignore", "new.txt", "tracked.go"}
	if l.Mode != ListGit || !reflect.DeepEqual(l.Files, want) || l.Branch != "main" || !commitRe.MatchString(l.Commit) {
		t.Fatalf("%+v", l)
	}
	// The written list parses back to the same thing.
	var b bytes.Buffer
	if err := WriteList(&b, l); err != nil {
		t.Fatal(err)
	}
	if back, err := ParseList(b.Bytes()); err != nil || !reflect.DeepEqual(back, l) {
		t.Fatalf("%+v %v", back, err)
	}
}

// A repository with no commit yet lists its files with no commit.
func TestListGitUnborn(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ws := t.TempDir()
	if out, err := exec.Command("git", "-C", ws, "init", "-q", "-b", "trunk").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	os.WriteFile(filepath.Join(ws, "a"), nil, 0o600)
	l, err := listWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	if l.Commit != "" || l.Branch != "trunk" || !reflect.DeepEqual(l.Files, []string{"a"}) {
		t.Fatalf("%+v", l)
	}
}
