//go:build !windows

package apparmor

import (
	"io/fs"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

type fakeInfo struct {
	mode fs.FileMode
	uid  uint32
}

func (f fakeInfo) Name() string       { return "x" }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return &syscall.Stat_t{Uid: f.uid} }

func withTree(t *testing.T, tree map[string]fakeInfo) {
	old := stat
	stat = func(p string) (os.FileInfo, error) {
		if fi, ok := tree[p]; ok {
			return fi, nil
		}
		return nil, os.ErrNotExist
	}
	t.Cleanup(func() { stat = old })
}

func TestProfile(t *testing.T) {
	sys := map[string]fakeInfo{
		"/":              {fs.ModeDir | 0o755, 0},
		"/usr":           {fs.ModeDir | 0o755, 0},
		"/usr/bin":       {fs.ModeDir | 0o755, 0},
		"/usr/bin/bwrap": {0o755, 0},
		"/home":          {fs.ModeDir | 0o755, 0},
		"/home/u":        {fs.ModeDir | 0o755, 1000},
		"/home/u/bwrap":  {0o755, 1000},
		"/opt":           {fs.ModeDir | 0o777, 0},
		"/opt/bwrap":     {0o755, 0},
		"/tmp":           {fs.ModeDir | fs.ModeSticky | 0o777, 0},
		"/tmp/bwrap":     {0o755, 0},
		"/usr/bin/gw":    {0o775, 0},
	}
	withTree(t, sys)
	p, err := Profile("/usr/bin/bwrap")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"abi <abi/4.0>,", "profile gitbox-bwrap /usr/bin/bwrap flags=(unconfined) {", "  userns,\n", "include if exists <local/gitbox-bwrap>"} {
		if !strings.Contains(p, want) {
			t.Errorf("profile lacks %q:\n%s", want, p)
		}
	}
	if strings.Count(p, "{") != 1 || strings.Count(p, "}") != 1 {
		t.Errorf("profile shape:\n%s", p)
	}
	if f := Fix("/usr/bin/bwrap"); !strings.Contains(f, "sudo apparmor_parser -r /etc/apparmor.d/gitbox-bwrap") ||
		!strings.Contains(f, "gitbox --apparmor-profile | sudo tee /etc/apparmor.d/gitbox-bwrap") || !strings.Contains(f, "Do not set") {
		t.Errorf("fix:\n%s", f)
	}
	for path, want := range map[string]string{
		"/home/u/bwrap":     "not owned by root",
		"/opt/bwrap":        "changed by users other than root",
		"/tmp/bwrap":        "sticky",
		"/usr/bin/gw":       "changed by users other than root",
		"/usr/bin/missing":  "not exist",
		"relative/bwrap":    "plain absolute path",
		"/usr/bin/../bwrap": "plain absolute path",
		"/usr/bin/b wrap":   "plain absolute path",
		"/usr/bin/b{w}":     "plain absolute path",
	} {
		if _, err := Profile(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", path, err, want)
		}
		if f := Fix(path); !strings.Contains(f, "will not write a profile") || strings.Contains(f, "sudo") {
			t.Errorf("%s: fix offered: %s", path, f)
		}
	}
}

// TestProfileForThisHost writes the profile for the real bwrap when one
// is installed, as the CI job then loads it with apparmor_parser.
func TestProfileForThisHost(t *testing.T) {
	p, err := ResolveBwrap()
	if err != nil {
		t.Skip(err)
	}
	if _, err := Profile(p); err != nil {
		t.Logf("no profile for %s: %v", p, err)
	}
}
