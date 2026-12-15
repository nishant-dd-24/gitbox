package sandboxfs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteEtc(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "etc")
	files, err := WriteEtc(dir, 30033, 30034, "/bin/bash")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/etc/group", "/etc/hostname", "/etc/hosts", "/etc/nsswitch.conf", "/etc/passwd", "/etc/resolv.conf"}
	if len(files) != len(want) {
		t.Fatalf("got %v", files)
	}
	for i, f := range files {
		if f.Target != want[i] || filepath.Dir(f.Source) != dir {
			t.Fatalf("file %d = %+v", i, f)
		}
		fi, err := os.Stat(f.Source)
		if err != nil || fi.Mode().Perm() != 0o444 {
			t.Fatalf("%s: %v %v", f.Source, fi, err)
		}
	}
	pw, _ := os.ReadFile(filepath.Join(dir, "passwd"))
	if !strings.Contains(string(pw), "gitbox:x:30033:30034:Gitbox:/home/gitbox:/bin/bash\n") {
		t.Fatalf("passwd:\n%s", pw)
	}
	host, _ := os.ReadFile("/etc/passwd")
	for _, line := range strings.Split(string(host), "\n") {
		name, _, _ := strings.Cut(line, ":")
		if name != "" && name != "root" && name != "nobody" && strings.Contains(string(pw), name+":") {
			t.Fatalf("host user %q leaked into generated passwd", name)
		}
	}
	rc, _ := os.ReadFile(filepath.Join(dir, "resolv.conf"))
	if strings.Contains(string(rc), "nameserver") {
		t.Fatal("resolv.conf must not name a resolver")
	}
	// Never overwrite: a second write into the same dir fails.
	if _, err := WriteEtc(dir, 1, 1, "/bin/sh"); err == nil {
		t.Fatal("WriteEtc overwrote existing files")
	}
	if _, err := WriteEtc(t.TempDir(), -1, 0, "/bin/sh"); err == nil {
		t.Fatal("negative uid accepted")
	}
}

func TestShellFor(t *testing.T) {
	root := t.TempDir()
	if got := ShellFor(root); got != "/bin/sh" {
		t.Fatal(got)
	}
	os.MkdirAll(filepath.Join(root, "bin"), 0o755)
	os.WriteFile(filepath.Join(root, "bin", "bash"), nil, 0o755)
	if got := ShellFor(root); got != "/bin/bash" {
		t.Fatal(got)
	}
}
