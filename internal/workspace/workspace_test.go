package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

func TestParseID(t *testing.T) {
	good := map[string]ID{
		"":                                    {Repo: DefaultName},
		"octo/hello":                          {"octo", "hello"},
		"nishant-dd-24/course-management-api": {"nishant-dd-24", "course-management-api"},
		"a/b.git":                             {"a", "b"},
		"A1/.github":                          {"A1", ".github"},
		"o/x_y.z":                             {"o", "x_y.z"},
	}
	for in, want := range good {
		got, err := ParseID(in)
		if err != nil || got != want {
			t.Errorf("ParseID(%q) = %v, %v", in, got, err)
		}
	}
	for _, in := range []string{"noslash", "a/b/c", "../x", "a/..", "a/.", "-a/b", "a-/b", "a--b/c",
		"a/b c", "a/", "/b", "a/b;rm", "a/" + string(make([]byte, 101)), "a\x00/b", "a/..hidden"} {
		if _, err := ParseID(in); err == nil {
			t.Errorf("ParseID(%q) accepted", in)
		}
	}
}

func newMgr(t *testing.T) *Manager {
	t.Helper()
	base := t.TempDir()
	fsafetest.Allow(t, base, 0)
	m, err := NewManager(filepath.Join(base, "gitbox", "workspaces"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestOpenCreatesAndReopens(t *testing.T) {
	m := newMgr(t)
	id, _ := ParseID("octo/hello")
	ws, err := m.Open(id)
	if err != nil {
		t.Fatal(err)
	}
	if ws.Existed || ws.IsRepo || filepath.Base(ws.Path) != "hello" {
		t.Fatalf("%+v", ws)
	}
	fsafetest.CheckPrivate(t, ws.Path)
	os.Mkdir(filepath.Join(ws.Path, ".git"), 0o700)
	os.WriteFile(filepath.Join(ws.Path, "uncommitted.txt"), []byte("keep"), 0o600)
	ws2, err := m.Open(id)
	if err != nil || !ws2.Existed || !ws2.IsRepo {
		t.Fatalf("reopen: %+v %v", ws2, err)
	}
	if b, _ := os.ReadFile(filepath.Join(ws2.Path, "uncommitted.txt")); string(b) != "keep" {
		t.Fatal("uncommitted work lost")
	}
}

func TestConflicts(t *testing.T) {
	m := newMgr(t)
	a, _ := ParseID("alice/tool")
	b, _ := ParseID("bob/tool")
	if _, err := m.Open(a); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Open(b); !errors.Is(err, ErrConflict) {
		t.Fatalf("same name, other owner: %v", err)
	}
	def, _ := ParseID("")
	if _, err := m.Open(def); err != nil {
		t.Fatal(err)
	}
	c, _ := ParseID("carol/default")
	if _, err := m.Open(c); !errors.Is(err, ErrConflict) {
		t.Fatalf("repo named default must conflict with default workspace: %v", err)
	}
}

func TestRefusesForeignDirectoryAndSymlink(t *testing.T) {
	m := newMgr(t)
	os.MkdirAll(m.Root, 0o700)
	os.Mkdir(filepath.Join(m.Root, "preexisting"), 0o700)
	id, _ := ParseID("x/preexisting")
	if _, err := m.Open(id); !errors.Is(err, ErrConflict) {
		t.Fatalf("directory not created by gitbox must not be adopted: %v", err)
	}
	// A symlink planted where a workspace would be created.
	target := t.TempDir()
	fsafetest.Link(t, target, filepath.Join(m.Root, "evil"))
	ev, _ := ParseID("x/evil")
	if _, err := m.Open(ev); err == nil {
		t.Fatal("symlinked workspace accepted")
	}
}

func TestRefusesSymlinkInsideStateForExistingWorkspace(t *testing.T) {
	m := newMgr(t)
	id, _ := ParseID("x/repo")
	ws, err := m.Open(id)
	if err != nil {
		t.Fatal(err)
	}
	// Replace the workspace with a symlink to elsewhere after registration.
	os.Remove(ws.Path)
	fsafetest.Link(t, t.TempDir(), ws.Path)
	if _, err := m.Open(id); err == nil {
		t.Fatal("workspace replaced by symlink accepted on reopen")
	}
}

func TestRefusesWorldWritableRoot(t *testing.T) {
	m := newMgr(t)
	os.MkdirAll(m.Root, 0o777)
	fsafetest.Allow(t, m.Root, fsafe.Read|fsafe.Write)
	id, _ := ParseID("x/y")
	if _, err := m.Open(id); err == nil {
		t.Fatal("world-writable root accepted")
	}
}

func TestLockIsExclusive(t *testing.T) {
	m := newMgr(t)
	id, _ := ParseID("x/y")
	rel, err := m.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Lock(id); err == nil {
		t.Fatal("second lock succeeded")
	}
	rel()
	rel2, err := m.Lock(id)
	if err != nil {
		t.Fatal("lock not released")
	}
	rel2()
}

func TestDestroyRequiresExactConfirmation(t *testing.T) {
	m := newMgr(t)
	id, _ := ParseID("x/proj")
	ws, _ := m.Open(id)
	os.WriteFile(filepath.Join(ws.Path, "f"), []byte("x"), 0o600)
	for _, wrong := range []string{"", "yes", "x/proj", "proj2"} {
		err := m.Destroy(id, func(string) (string, error) { return wrong, nil })
		if err == nil {
			t.Fatalf("answer %q destroyed the workspace", wrong)
		}
		if _, err := os.Stat(ws.Path); err != nil {
			t.Fatalf("workspace gone after wrong answer %q", wrong)
		}
	}
	if err := m.Destroy(id, func(string) (string, error) { return "proj\n", nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
		t.Fatal("workspace survived destroy")
	}
	other, _ := ParseID("y/proj")
	if _, err := m.Open(other); err != nil {
		t.Fatalf("name should be free after destroy: %v", err)
	}
	if err := m.Destroy(ID{Owner: "nobody", Repo: "none"}, func(string) (string, error) { return "none", nil }); err == nil {
		t.Fatal("destroy of unknown workspace succeeded")
	}
}

func TestConcurrentOpensKeepAllRecords(t *testing.T) {
	m := newMgr(t)
	done := make(chan error)
	for i := 0; i < 20; i++ {
		go func(i int) {
			id, _ := ParseID("o/r" + string(rune('a'+i)))
			_, err := m.Open(id)
			done <- err
		}(i)
	}
	for i := 0; i < 20; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	st, err := m.loadState()
	if err != nil || len(st) != 20 {
		t.Fatalf("%d records, %v", len(st), err)
	}
}

func TestList(t *testing.T) {
	m := newMgr(t)
	if l, err := m.List(); err != nil || len(l) != 0 {
		t.Fatalf("empty: %v %v", l, err)
	}
	for _, id := range []ID{{"octo", "zeta"}, {Repo: DefaultName}, {"octo", "alpha"}} {
		if _, err := m.Open(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(m.Path(ID{"octo", "zeta"})); err != nil {
		t.Fatal(err)
	}
	l, err := m.List()
	if err != nil || len(l) != 3 {
		t.Fatalf("list: %v %v", l, err)
	}
	if l[1].ID != (ID{"octo", "alpha"}) || l[2].ID != (ID{"octo", "zeta"}) || !l[2].Missing || l[1].Missing || l[1].Created.IsZero() {
		t.Fatalf("list: %+v", l)
	}
	if l[0].ID != (ID{Repo: DefaultName}) || l[0].Path != m.Path(l[0].ID) {
		t.Fatalf("default: %+v", l[0])
	}
}

// Existing serves a Git operation: it never creates or records a
// workspace, and refuses one Gitbox did not make for this repository.
func TestExistingNeverAdopts(t *testing.T) {
	m := newMgr(t)
	alice, _ := ParseID("alice/tool")
	bob, _ := ParseID("bob/tool")
	if _, err := m.Existing(alice); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("no workspace: %v", err)
	}
	if _, err := os.Stat(m.Path(alice)); !os.IsNotExist(err) {
		t.Fatal("Existing made a workspace")
	}
	ws, err := m.Open(alice)
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.Existing(alice)
	if err != nil || got.Path != ws.Path || !got.Existed {
		t.Fatalf("Gitbox's own workspace: %+v %v", got, err)
	}
	if _, err := m.Existing(bob); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "alice/tool") {
		t.Fatalf("same name, other owner: %v", err)
	}
	os.Mkdir(filepath.Join(m.Root, "planted"), 0o700)
	pl, _ := ParseID("x/planted")
	if _, err := m.Existing(pl); !errors.Is(err, ErrConflict) {
		t.Fatalf("a folder Gitbox did not make: %v", err)
	}
	if _, err := m.Open(pl); !errors.Is(err, ErrConflict) {
		t.Fatalf("Existing recorded the planted folder: %v", err)
	}
	fsafetest.Allow(t, ws.Path, fsafe.Read|fsafe.Write)
	if _, err := m.Existing(alice); err == nil {
		t.Fatal("a group-writable workspace accepted")
	}
	fsafetest.Allow(t, ws.Path, 0)
	// A symlink in place of a recorded workspace.
	os.Rename(ws.Path, ws.Path+".moved")
	fsafetest.Link(t, t.TempDir(), ws.Path)
	if _, err := m.Existing(alice); err == nil {
		t.Fatal("a symlinked workspace accepted")
	}
}
