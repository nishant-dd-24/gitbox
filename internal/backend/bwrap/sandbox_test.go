//go:build !windows

package bwrap

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/sandboxfs"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

func TestCheckInfo(t *testing.T) {
	info := &Info{ChildPID: 9, Cgroup: 1, IPC: 2, Mnt: 3, Net: 4, PID: 5, UTS: 6}
	r := &verify.Report{Namespaces: map[string]string{
		"cgroup": "cgroup:[1]", "ipc": "ipc:[2]", "mnt": "mnt:[3]", "net": "net:[4]", "pid": "pid:[5]", "uts": "uts:[6]",
	}}
	if f := checkInfo(r, info); !f.OK {
		t.Fatal(f)
	}
	// A report produced in some other namespace must not be accepted.
	r.Namespaces["net"] = "net:[4026531833]"
	if f := checkInfo(r, info); f.OK {
		t.Fatal("foreign report accepted")
	}
	if f := checkInfo(r, nil); f.OK {
		t.Fatal("missing info accepted")
	}
}

func TestExpect(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "gitbox")
	os.WriteFile(self, nil, 0o755)
	ws := filepath.Join(dir, "ws")
	os.Mkdir(ws, 0o700)
	sock := filepath.Join(dir, "git.sock")
	os.WriteFile(sock, nil, 0o600)
	etc, err := sandboxfs.WriteEtc(filepath.Join(dir, "etc"), 1000, 1000, "/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	e, err := Expect(Spec{Self: self, Workspace: ws, Etc: etc, TmpfsBytes: 1 << 20,
		Env: map[string]string{"HOME": "/home/gitbox"}, Sockets: map[string]string{"/run/gitbox/git.sock": sock}}, 512)
	if err != nil {
		t.Fatal(err)
	}
	if !e.Policy.Binds[WorkspaceDir].Writable || e.Policy.Binds[WorkspaceDir].HostPath != ws {
		t.Fatalf("%+v", e.Policy.Binds[WorkspaceDir])
	}
	if e.Policy.Binds["/etc/passwd"].HostPath != filepath.Join(dir, "etc", "passwd") {
		t.Fatal("generated passwd not identified")
	}
	if e.Policy.Binds["/run/gitbox/git.sock"].HostPath != sock {
		t.Fatal("socket bind not identified")
	}
	if _, ok := e.Policy.Writable["/run/gitbox/git.sock"]; ok || e.Policy.Binds["/run/gitbox/git.sock"].Writable {
		t.Fatal("socket may be writable")
	}
	for _, want := range []string{"/run/gitbox", "/run/gitbox/git.sock"} {
		if !slices.Contains(e.Policy.ReadOnly, want) || !slices.Contains(e.Policy.Required, want) {
			t.Errorf("%s not required read-only", want)
		}
	}
	for _, want := range masked("/") {
		if !slices.Contains(e.Policy.ReadOnly, want) || !slices.Contains(e.Policy.Required, want) {
			t.Errorf("%s not required masked", want)
		}
	}
	if e.Tmpfs["/tmp"] != 1<<20 || !e.Env["HOME"] || e.NoFile != 512 {
		t.Fatalf("%+v", e)
	}
	if _, err := Expect(Spec{Self: filepath.Join(dir, "missing"), Workspace: ws}, 1); err == nil {
		t.Fatal("missing binary accepted")
	}
}

func TestExpectWorkspaceReadOnly(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "gitbox")
	os.WriteFile(self, nil, 0o755)
	ws := filepath.Join(dir, "ws")
	os.Mkdir(ws, 0o700)
	e, err := Expect(Spec{Self: self, Workspace: ws, WorkspaceRO: true, TmpfsBytes: 1 << 20,
		Env: map[string]string{"HOME": "/home/gitbox"}}, 512)
	if err != nil {
		t.Fatal(err)
	}
	if e.Policy.Binds[WorkspaceDir].Writable {
		t.Fatal("read-only workspace expected writable")
	}
	if _, ok := e.Policy.Writable[WorkspaceDir]; ok {
		t.Fatal("read-only workspace in the writable list")
	}
	found := false
	for _, r := range e.Policy.ReadOnly {
		found = found || r == WorkspaceDir
	}
	if !found {
		t.Fatal("read-only workspace not required to be read-only")
	}
}
