//go:build !windows

package hostcheck

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGatherBasics(t *testing.T) {
	f := Gather()
	if f.Arch != runtime.GOARCH {
		t.Fatalf("arch %s", f.Arch)
	}
	if f.Kernel == "" {
		t.Fatal("kernel release not read")
	}
	if f.UID != os.Getuid() {
		t.Fatal("uid mismatch")
	}
	if f.Arch == "amd64" && !f.ArchSupported {
		t.Fatal("amd64 must be supported")
	}
}

func TestReadInt(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "v")
	os.WriteFile(p, []byte("15000\n"), 0o644)
	if readInt(p) != 15000 {
		t.Fatal("parse")
	}
	os.WriteFile(p, []byte("x"), 0o644)
	if readInt(p) != -1 {
		t.Fatal("garbage must be -1")
	}
	if readInt(filepath.Join(d, "missing")) != -1 {
		t.Fatal("missing must be -1")
	}
}

func TestUserNSHint(t *testing.T) {
	f := &Facts{MaxUserNS: 0, UnprivUsernsClone: -1, AppArmorRestrictsNS: 1}
	h := f.UserNSHint()
	if !strings.Contains(h, "max_user_namespaces") || !strings.Contains(h, "apparmor") {
		t.Fatalf("hint %q", h)
	}
	f = &Facts{MaxUserNS: 1000, UnprivUsernsClone: -1, AppArmorRestrictsNS: -1}
	if f.UserNSHint() != "" {
		t.Fatal("no hint expected")
	}
}
