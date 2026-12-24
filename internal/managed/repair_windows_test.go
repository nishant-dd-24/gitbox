package managed

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// other runs Git as another program would, on a repository in the project.
func other(t *testing.T, r *rig, dir string, args ...string) {
	t.Helper()
	c := exec.Command(r.p.git, append([]string{"-C", dir, "-c", "user.name=Visual Studio", "-c", "user.email=vs@example.invalid"}, args...)...)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func TestRepair(t *testing.T) {
	save := func(r *rig) error {
		_, err := r.do(gitop.Request{Op: gitop.OpCommit, Message: "x\n", Paths: []string{"WebShop/Default.aspx"}, Identity: ada})
		return err
	}
	for _, c := range []struct {
		name, at string
		commits  int
		packed   bool
		steps    int
	}{
		{"empty", ".git", 0, false, 0},
		{"with checkpoints", ".git", 2, false, 2},
		{"in a folder below", "WebShop/.git", 1, false, 1},
		{"without a log", ".git", 2, true, -1},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			r.write("WebShop/Default.aspx", "page")
			if err := save(r); err != nil {
				t.Fatal(err)
			}
			r.write("WebShop/Default.aspx", "page 2")
			dir := filepath.Join(r.p.Folder, filepath.Dir(filepath.FromSlash(c.at)))
			other(t, r, dir, "init", "-q")
			for range c.commits {
				other(t, r, dir, "commit", "-q", "--allow-empty", "-m", "Add project files.")
			}
			if c.packed {
				other(t, r, dir, "pack-refs", "--all")
				os.RemoveAll(filepath.Join(dir, ".git", "logs"))
			}
			if err := save(r); err == nil {
				t.Fatal("saved beside a second repository")
			}
			if near := r.p.SecondNear(); near != filepath.FromSlash(c.at) {
				t.Errorf("seen at a glance: %q", near)
			}
			all, err := r.p.Seconds()
			if err != nil || len(all) != 1 || all[0].Path != filepath.FromSlash(c.at) || all[0].Steps != c.steps || c.steps > 0 && time.Since(all[0].Newest) > time.Minute {
				t.Fatalf("what is there: %+v %v", all, err)
			}
			to, err := r.p.repair(time.Now())
			if err != nil || !strings.HasPrefix(to, r.p.dir) {
				t.Fatalf("moved to %q: %v", to, err)
			}
			if err := save(r); err != nil || r.p.SecondNear() != "" {
				t.Errorf("saving after it: %v, %q", err, r.p.SecondNear())
			}
			if b, err := os.ReadFile(filepath.Join(r.p.Folder, "WebShop", "Default.aspx")); err != nil || string(b) != "page 2" {
				t.Errorf("the project's file: %q %v", b, err)
			}
			// All of it is there, and whoever removes the project hears of it.
			moved := filepath.Join(to, filepath.FromSlash(c.at))
			if note, err := os.ReadFile(filepath.Join(filepath.Dir(moved), asideNote)); err != nil || !strings.Contains(string(note), r.p.Folder) {
				t.Errorf("the note: %q %v", note, err)
			}
			if only := r.p.asideOnly(); (len(only) == 1) != (c.steps != 0) {
				t.Errorf("only here: %q", only)
			}
			if got := r.p.Aside(); len(got) != 1 || got[0] != to {
				t.Errorf("set aside: %q", got)
			}
			if c.commits > 0 {
				other(t, r, filepath.Dir(moved), "fsck", "--strict")
				if err := os.Rename(moved, filepath.Join(dir, ".git")); err != nil {
					t.Fatal(err)
				}
				other(t, r, dir, "log", "-1", "--format=%s")
			}
		})
	}

	t.Run("in use", func(t *testing.T) {
		r := newRig(t)
		r.write("WebShop/Default.aspx", "page")
		other(t, r, r.p.Folder, "init", "-q")
		f, err := os.Open(filepath.Join(r.p.Folder, ".git", "config"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.p.repair(time.Now())
		var way *InTheWay
		if !errors.As(err, &way) || len(r.p.Aside()) != 0 {
			t.Errorf("while a program has it open: %v, %q", err, r.p.Aside())
		}
		other(t, r, r.p.Folder, "status")
		f.Close()
		if to, err := r.p.repair(time.Now()); err != nil || to == "" {
			t.Errorf("after that: %q %v", to, err)
		}
	})

	t.Run("to another disk", func(t *testing.T) {
		r := newRig(t)
		other(t, r, r.p.Folder, "init", "-q")
		other(t, r, r.p.Folder, "commit", "-q", "--allow-empty", "-m", "One")
		to := filepath.Join(t.TempDir(), ".git")
		if err := copyAll(filepath.Join(r.p.Folder, ".git"), to); err != nil {
			t.Fatal(err)
		}
		other(t, r, filepath.Dir(to), "fsck", "--strict")
		if n, _ := steps(to); n != 1 {
			t.Errorf("%d checkpoints in the copy", n)
		}
	})

	t.Run("nothing to repair", func(t *testing.T) {
		r := newRig(t)
		if to, err := r.p.repair(time.Now()); err != nil || to != "" || len(r.p.Aside()) != 0 {
			t.Errorf("%q %v", to, err)
		}
	})
}
