//go:build !windows

package bwrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseVersion(t *testing.T) {
	cases := map[string][3]int{
		"bubblewrap 0.9.0\n": {0, 9, 0},
		"bubblewrap 0.11.0":  {0, 11, 0},
		"bubblewrap 0.8":     {0, 8, 0},
	}
	for in, want := range cases {
		got, err := ParseVersion(in)
		if err != nil || got != want {
			t.Errorf("ParseVersion(%q) = %v, %v", in, got, err)
		}
	}
	if _, err := ParseVersion("nonsense"); err == nil {
		t.Error("garbage parsed")
	}
}

func TestVersionLess(t *testing.T) {
	if !versionLess([3]int{0, 7, 9}, MinVersion) || versionLess([3]int{0, 8, 0}, MinVersion) || versionLess([3]int{1, 0, 0}, MinVersion) {
		t.Fatal("version comparison wrong")
	}
}

func TestRuntimeLinks(t *testing.T) {
	r := t.TempDir()
	os.Symlink("usr/bin", filepath.Join(r, "bin"))
	os.Mkdir(filepath.Join(r, "lib"), 0o755)
	got := strings.Join(RuntimeLinks(r), " ")
	if got != "--symlink usr/bin /bin --ro-bind /lib /lib" {
		t.Fatalf("RuntimeLinks = %q", got)
	}
}

func TestProbeArgsAreLockedDown(t *testing.T) {
	b := &Backend{self: "/opt/gitbox"}
	a := strings.Join(b.probeArgs(), " ")
	for _, want := range []string{"--unshare-user", "--unshare-all", "--disable-userns", "--die-with-parent",
		"--new-session", "--cap-drop ALL", "--clearenv", "--remount-ro /", "--ro-bind /opt/gitbox " + InsideBinary} {
		if !strings.Contains(a, want) {
			t.Errorf("probe args missing %q: %s", want, a)
		}
	}
	for _, never := range []string{"--share-net", "--bind / ", "/home", os.Getenv("HOME")} {
		if never != "" && strings.Contains(a, never) {
			t.Errorf("probe args contain %q", never)
		}
	}
}
