package managed

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// chosen is a student's folder that was looked at, and where it goes.
type chosen struct {
	*online
	src    *Source
	folder string
	before folderState
}

func choose(t *testing.T) *chosen {
	t.Helper()
	o := newOnline(t)
	o.Cleanup(func() { o.gh.Close() })
	o.root = ownFolder(t)
	dir := studentWeb(t)
	fill(t, dir, map[string]string{"!odd [1] #x.pfx": "a key"})
	c := &chosen{online: o, folder: filepath.Join(t.TempDir(), "StudentWeb"), before: stateOf(t, dir)}
	c.look()
	return c
}

func (c *chosen) look() {
	c.Helper()
	var err error
	if c.src, err = lookIn(c.T, c.root, c.before.dir); err != nil {
		c.Fatal(err)
	}
}

func (c *chosen) bring(ctx context.Context, progress func(int, int64)) (*Project, error) {
	return Bring(ctx, c.root, "octo/WebShop", c.folder, c.src, c.gh, progress)
}

// nothing is what a copy that did not work leaves.
func (c *chosen) nothing() {
	c.Helper()
	if there(c.folder) {
		c.Error("the new folder is still there")
	}
	if ents, err := os.ReadDir(c.root); err != nil && !errors.Is(err, fs.ErrNotExist) || len(ents) != 0 {
		c.Errorf("Gitbox kept %v %v", ents, err)
	}
	sameFolder(c.T, c.before)
}

func TestBring(t *testing.T) {
	c := choose(t)
	files, bytes := 0, int64(0)
	p, err := c.bring(t.Context(), func(n int, b int64) {
		if n != files+1 || b < bytes {
			t.Errorf("%d files and %d bytes after %d and %d", n, b, files, bytes)
		}
		files, bytes = n, b
	})
	if err != nil {
		t.Fatal(err)
	}
	if files != c.src.All || bytes != c.src.Bytes {
		t.Errorf("%d files and %d bytes were counted, of %d and %d", files, bytes, c.src.All, c.src.Bytes)
	}
	sameFolder(t, c.before)

	in := func(dir string) map[string]string {
		out := map[string]string{}
		for name, is := range stateOf(t, dir).names {
			top, _, _ := strings.Cut(strings.TrimPrefix(name, `\`), `\`)
			if top == ".git" || top == ".vs" || top == "elsewhere" || top == "" {
				continue
			}
			fi, err := os.Lstat(dir + name)
			if err != nil {
				t.Fatal(err)
			}
			out[name] = "folder"
			if !fi.IsDir() {
				out[name] = fmt.Sprint(fi.ModTime().UnixNano(), is[strings.LastIndex(is, " "):])
			}
		}
		return out
	}
	want, got := in(c.before.dir), in(c.folder)
	for name, is := range want {
		if got[name] != is {
			t.Errorf("%s is %q in the copy, not %q", name, got[name], is)
		}
	}
	for _, name := range []string{".git", ".vs", "elsewhere"} {
		if there(filepath.Join(c.folder, name)) {
			t.Errorf("%s came along", name)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d names in the copy, of %d", len(got), len(want))
	}

	if there(filepath.Join(p.Dir(), copying)) {
		t.Error("the mark is still there")
	}
	c.p = p
	c.begin(nil)
	for range 2 {
		var names []string
		st := c.must(gitop.Request{Op: gitop.OpStatus}).Status
		for _, f := range st.Files {
			names = append(names, f.Path)
		}
		if st.Branch != "main" || !slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, "StudentWeb") }) {
			t.Errorf("on %q, with %q", st.Branch, names)
		}
		for _, n := range names {
			if strings.HasSuffix(n, ".pfx") || strings.HasSuffix(n, ".mp4") {
				t.Errorf("Git would take %s", n)
			}
		}
		// It stays so when they are written again.
		fill(t, c.folder, map[string]string{"!odd [1] #x.pfx": "another", "StudentWeb/signing.pfx": "another", "demo.mp4": "short"})
	}
}

func TestBringNotEmpty(t *testing.T) {
	c := choose(t)
	c.teammate("gitbox/recovery/v1/x", map[string]string{"a.txt": "1\n"})
	if _, err := c.bring(t.Context(), nil); err != nil {
		t.Errorf("only a backup is there: %v", err)
	}
	c.teammate("work", map[string]string{"a.txt": "1\n"})
	c.root, c.folder = ownFolder(t), filepath.Join(t.TempDir(), "StudentWeb")
	_, err := c.bring(t.Context(), nil)
	var said interface {
		Plain() (string, string, string)
	}
	if !errors.Is(err, ErrNotEmpty) || !errors.As(err, &said) {
		t.Fatalf("%v", err)
	}
	if what, safe, next := said.Plain(); what != "WebShop on GitHub has files already." || safe != asItWas || next == "" {
		t.Errorf("%q %q %q", what, safe, next)
	}
	c.nothing()
}

func TestBringStopped(t *testing.T) {
	c := choose(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	_, err := c.bring(ctx, func(n int, _ int64) {
		if n == 3 {
			stop()
		} else if n > 3 {
			t.Errorf("file %d was copied", n)
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	c.nothing()
}

// bringMain copies three files of a folder and waits for its end.
func bringMain(args []string) int {
	self, _ := os.Executable()
	src, err := LookIn(context.Background(), args[0], self, args[2])
	if err == nil {
		_, err = bring(context.Background(), args[0], "octo/WebShop", args[1], src, func(n int, _ int64) {
			if n == 3 {
				fmt.Println("three")
				time.Sleep(time.Minute)
			}
		})
	}
	fmt.Println(err)
	return 1
}

// cutOff has another Gitbox begin with the copy, and ends it. during runs
// before that.
func (c *chosen) cutOff(during func()) *Project {
	c.Helper()
	self, _ := os.Executable()
	cmd := exec.Command(self, "__bring", c.root, c.folder, c.before.dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		c.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		c.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	if strings.TrimSpace(line) == "three" {
		during()
	}
	cmd.Process.Kill()
	cmd.Wait()
	all, _, err := List(c.root)
	if strings.TrimSpace(line) != "three" || err != nil || len(all) != 1 {
		c.Fatalf("it said %q; %v %v", line, all, err)
	}
	return all[0]
}

func TestBringCutOff(t *testing.T) {
	c := choose(t)
	self, _ := os.Executable()
	p := c.cutOff(func() {
		if Tidy(c.root); !there(filepath.Join(c.folder, ".gitignore")) {
			t.Error("another Gitbox is at it")
		}
	})
	if s, err := p.Start(t.Context(), StartOptions{Self: self}); err == nil {
		s.End(t.Context())
		t.Error("half a copy was opened")
	}
	// It can also end in the middle of a file.
	fill(t, c.folder, map[string]string{partName: "hal"})
	Tidy(c.root)
	c.nothing()
	Tidy(c.root)
	c.nothing()
	if _, err := c.bring(t.Context(), nil); err != nil {
		t.Error(err)
	}
	if Tidy(c.root); !there(filepath.Join(c.folder, "StudentWeb.sln")) {
		t.Error("a whole copy was tidied away")
	}
}

// Somebody finds the half copy in File Explorer and works in it: then it is
// theirs.
func TestBringCutOffAndUsed(t *testing.T) {
	for name, use := range map[string]map[string]string{
		"changed": {".gitignore": "mine"},
		"new":     {"New.cs": "class New { }"},
		"opened":  {".vs/StudentWeb/v17/.suo": "state"},
	} {
		t.Run(name, func(t *testing.T) {
			c := choose(t)
			c.cutOff(func() {})
			fill(t, c.folder, use)
			before := stateOf(t, c.folder)
			Tidy(c.root)
			sameFolder(t, before)
			if ents, _ := os.ReadDir(c.root); len(ents) != 0 {
				t.Errorf("Gitbox kept %v", ents)
			}
		})
	}
}

// What is moved there keeps its old time, and must not go with the copy.
func TestBringCutOffAndMovedInto(t *testing.T) {
	old := time.Now().AddDate(-1, 0, 0)
	for name, use := range map[string]func(dir string) error{
		"file":   func(dir string) error { return os.WriteFile(filepath.Join(dir, "Essay.docx"), []byte("mine"), 0o644) },
		"folder": func(dir string) error { return os.Mkdir(filepath.Join(dir, "Pictures"), 0o755) },
	} {
		t.Run(name, func(t *testing.T) {
			c := choose(t)
			c.cutOff(func() {})
			if err := use(c.folder); err != nil {
				t.Fatal(err)
			}
			for _, n := range []string{"Essay.docx", "Pictures"} {
				if p := filepath.Join(c.folder, n); there(p) {
					if err := os.Chtimes(p, old, old); err != nil {
						t.Fatal(err)
					}
				}
			}
			before := stateOf(t, c.folder)
			Tidy(c.root)
			sameFolder(t, before)
		})
	}
}

// A file from a PC whose clock was ahead does not make a half copy somebody's.
func TestBringCutOffFromTheFuture(t *testing.T) {
	c := choose(t)
	next := time.Now().AddDate(1, 0, 0)
	if err := os.Chtimes(filepath.Join(c.before.dir, ".gitignore"), next, next); err != nil {
		t.Fatal(err)
	}
	c.before = stateOf(t, c.before.dir)
	c.look()
	c.cutOff(func() {})
	Tidy(c.root)
	c.nothing()
}

func TestBringChanged(t *testing.T) {
	for name, change := range map[string]func(dir string) error{
		"a copied file": func(dir string) error { return os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*.bak"), 0o644) },
		"a later file": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "StudentWeb.sln"), []byte("other"), 0o644)
		},
		"a new file":   func(dir string) error { return os.WriteFile(filepath.Join(dir, ".a"), nil, 0o644) },
		"a new folder": func(dir string) error { return os.Mkdir(filepath.Join(dir, "new"), 0o755) },
		"one less":     func(dir string) error { return os.Remove(filepath.Join(dir, ".gitignore")) },
	} {
		t.Run(name, func(t *testing.T) {
			c := choose(t)
			_, err := c.bring(t.Context(), func(n int, _ int64) {
				if n == 3 {
					if err := change(c.before.dir); err != nil {
						t.Error(err)
					}
					c.before = stateOf(t, c.before.dir)
				}
			})
			if err == nil || !strings.Contains(err.Error(), "changed while Gitbox copied it") {
				t.Errorf("%v", err)
			}
			c.nothing()
		})
	}
}

// A backup that came before the first upload would be the only branch
// there, and so what GitHub shows of the project.
func TestBackupHold(t *testing.T) {
	for name, backUp := range map[string]func(*Session, context.Context) error{
		"the clock's": (*Session).CopyNow, "one asked for": (*Session).BackUpNow,
	} {
		t.Run(name, func(t *testing.T) {
			o := newOnline(t)
			o.clone()
			o.write("a.txt", "1\r\n")
			o.signIn()
			self, _ := os.Executable()
			hold := make(chan struct{})
			s, err := o.p.Start(context.Background(), StartOptions{Self: self, Every: time.Hour, GitHub: o.gh, Backup: true, Hold: hold})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.End(context.Background()) })
			if err := backUp(s, t.Context()); err != nil {
				t.Error(err)
			}
			time.Sleep(300 * time.Millisecond)
			sent := slices.ContainsFunc(o.hub.Requests(), func(r string) bool { return strings.Contains(r, "git-receive-pack") })
			if !s.Backups.Waiting() || sent {
				t.Errorf("waiting %v; %q", s.Backups.Waiting(), o.hub.Requests())
			}
			close(hold)
			for end := time.Now().Add(20 * time.Second); len(o.onGitHub()) == 0; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("no backup came: %+v", s.Backups.State())
				}
			}
		})
	}
}
