//go:build !windows

package workspace

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

// F-07: a state directory or workspace root below a directory others can
// write in could be renamed away and replaced by them.
func TestRefusesOpenParent(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("run as a normal user")
	}
	m := newMgr(t)
	id, _ := ParseID("octo/hello")
	if _, err := m.Open(id); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(m.Root)
	if err := os.Chmod(parent, 0o777); err != nil {
		t.Fatal(err)
	}
	want := "chmod go-w " + parent
	if _, err := m.Open(id); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Open below a world-writable directory: %v", err)
	}
	if _, err := m.Existing(id); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Existing below a world-writable directory: %v", err)
	}
	if rel, err := m.Lock(id); err == nil || !strings.Contains(err.Error(), want) {
		if rel != nil {
			rel()
		}
		t.Errorf("Lock below a world-writable directory: %v", err)
	}
	// One level further up counts as well.
	os.Chmod(parent, 0o700)
	os.Chmod(filepath.Dir(parent), 0o777)
	if _, err := m.Open(id); err == nil {
		t.Error("a world-writable directory two levels up accepted")
	}
	// Sticky, as /tmp is: others cannot rename what is not theirs.
	os.Chmod(filepath.Dir(parent), 0o777|os.ModeSticky)
	if _, err := m.Open(id); err != nil {
		t.Errorf("below a sticky directory: %v", err)
	}
	// A link of one's own is fine in a closed directory, not in an open one.
	open := filepath.Join(t.TempDir(), "open")
	os.Mkdir(open, 0o700)
	link := filepath.Join(open, "link")
	if err := os.Symlink(parent, link); err != nil {
		t.Fatal(err)
	}
	if err := CheckAncestors(filepath.Join(link, "state")); err != nil {
		t.Errorf("through a link: %v", err)
	}
	os.Chmod(open, 0o777)
	if err := CheckAncestors(filepath.Join(link, "state")); err == nil {
		t.Error("through a link others can replace: accepted")
	}
}

func TestOwnGroupOnly(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	defer func(f string) { groupFile = f }(groupFile)
	groupFile = filepath.Join(t.TempDir(), "group")
	dir := filepath.Join(t.TempDir(), "d")
	os.Mkdir(dir, 0o700)
	if err := os.Chmod(dir, 0o770); err != nil {
		t.Fatal(err)
	}
	gid := os.Getgid()
	for line, own := range map[string]bool{
		u.Username + ":x:" + u.Gid + ":":                           true,
		u.Username + ":x:" + u.Gid + ":" + u.Username:              true,
		u.Username + ":x:" + u.Gid + ":" + u.Username + ",mallory": false,
		u.Username + ":x:" + u.Gid + ":mallory":                    false,
		"users:x:" + u.Gid + ":":                                   false,
		"":                                                         false,
	} {
		os.WriteFile(groupFile, []byte("root:x:0:\n"+line+"\n"), 0o600)
		if ownGroup(gid) != own {
			t.Errorf("%q: own group %v", line, !own)
		}
		if err := CheckAncestors(filepath.Join(dir, "state")); (err == nil) != own {
			t.Errorf("%q: %v", line, err)
		}
	}
	if ownGroup(gid + 1) {
		t.Error("another group taken as the user's own")
	}
}

func TestShellPath(t *testing.T) {
	for in, want := range map[string]string{"/a/b-c_1.x": "/a/b-c_1.x", "/a b": "'/a b'", "/it's": `'/it'\''s'`} {
		if got := shellPath(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
}
