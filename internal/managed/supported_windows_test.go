package managed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// in runs git on the project's metadata with stdin.
func (r *rig) in(stdin string, args ...string) string {
	r.Helper()
	c := exec.Command(r.p.git, args...)
	c.Env = append(baseEnv(r.p.git), gitop.ManagedEnv(r.p.GitDir(), r.p.Folder)...)
	c.Stdin = strings.NewReader(stdin)
	out, err := c.Output()
	if err != nil {
		r.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// tree makes a tree with these files, whatever Windows thinks of their
// names; mktree is the one command that does not look at them. The body
// "submodule" makes one.
func (r *rig) tree(files map[string]string) string {
	r.Helper()
	var in strings.Builder
	folders := map[string]map[string]string{}
	for name, body := range files {
		if dir, rest, ok := strings.Cut(name, "/"); ok {
			if folders[dir] == nil {
				folders[dir] = map[string]string{}
			}
			folders[dir][rest] = body
		} else if body == "submodule" {
			fmt.Fprintf(&in, "160000 commit %s\t%s\x00", strings.Repeat("1", 40), name)
		} else {
			fmt.Fprintf(&in, "100644 blob %s\t%s\x00", r.in(body, "hash-object", "-w", "--stdin"), name)
		}
	}
	for dir, inside := range folders {
		fmt.Fprintf(&in, "040000 tree %s\t%s\x00", r.tree(inside), dir)
	}
	return r.in(in.String(), "mktree", "-z", "--missing")
}

func TestSupported(t *testing.T) {
	r := newRig(t)
	page := map[string]string{"WebShop.sln": "x", "WebShop/Default.aspx": "x", "WebShop/Größe – übung.cs": "x"}
	for _, c := range []struct {
		name  string
		files map[string]string
		needs []string // a part of each
	}{
		{"a plain project", nil, nil},
		{"line endings only", map[string]string{".gitattributes": "# filter=lfs in a comment\n* text=auto\n*.aspx text eol=crlf\n"}, nil},
		{"one folder in two spellings", map[string]string{"webshop/Other.aspx": "x"}, nil},
		{"a submodule", map[string]string{"libs/Shared": "submodule"}, []string{`submodules ("libs/Shared")`}},
		{"LFS", map[string]string{".gitattributes": "*.psd filter=lfs diff=lfs merge=lfs -text\r\n"}, []string{"Git LFS"}},
		{"LFS in a folder, oddly spelled", map[string]string{"WebShop/.GitAttributes": "*.psd\tfilter=lfs"}, []string{"Git LFS"}},
		{"LFS through a macro", map[string]string{".gitattributes": "[attr]big filter=lfs -text\n*.psd big\n"}, []string{"Git LFS"}},
		{"another filter", map[string]string{".gitattributes": "*.config filter=git-crypt\n"}, []string{`filter programs ("git-crypt")`}},
		{"no names for Windows", map[string]string{"aux.cs": "x", "a:b": "x", "dot./x": "x", "space ": "x"},
			[]string{`does not allow ("a:b", "aux.cs", "dot./x" and 1 more)`}},
		{"case only", map[string]string{"webshop/DEFAULT.aspx": "x", "größe": "x", "GRÖSSE": "x", "GRÖßE": "x"},
			[]string{`the same one ("GRÖßE and größe", "WebShop/Default.aspx and webshop/DEFAULT.aspx")`}},
		{"a file and a folder", map[string]string{"webshop": "x"}, []string{`"webshop and the folder WebShop"`}},
		{"all at once", map[string]string{"sub": "submodule", ".gitattributes": "*.psd filter=lfs\n", "con": "x"},
			[]string{"submodules", "Git LFS", "does not allow"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{}
			for k, v := range page {
				files[k] = v
			}
			for k, v := range c.files {
				files[k] = v
			}
			r.T = t
			err := r.p.Supported(context.Background(), r.tree(files))
			if len(c.needs) == 0 {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var u *Unsupported
			if !errors.As(err, &u) || len(u.Needs) != len(c.needs) {
				t.Fatalf("got %v, want %q", err, c.needs)
			}
			for i, want := range c.needs {
				if !strings.Contains(u.Needs[i], want) {
					t.Errorf("got %q, want %q in it", u.Needs[i], want)
				}
			}
			t.Log(err)
		})
	}
	if err := r.p.Supported(context.Background(), "refs/heads/missing"); err == nil || errors.As(err, new(*Unsupported)) {
		t.Errorf("a missing branch: %v", err)
	}
	if !slices.Equal(gitop.ManagedArgs()[:2], []string{"-c", "core.hooksPath=/dev/null"}) {
		t.Error("the settings come before the command")
	}
}

// Before a switch, a pull or combining, Gitbox looks at the version that
// would come into the folder.
func TestSwitchToWhatWindowsCannotHold(t *testing.T) {
	r := newRig(t)
	page := r.write("Default.aspx", "one")
	if _, err := r.do(gitop.Request{Op: gitop.OpCommit, Message: "First\n", Paths: []string{"Default.aspx"}, Identity: ada}); err != nil {
		t.Fatal(err)
	}
	for branch, files := range map[string]map[string]string{
		"with-submodule": {"Default.aspx": "two", "lib": "submodule"}, "with-aux": {"Default.aspx": "two", "aux.cs": "x"},
	} {
		id := r.in("", "-c", "user.name=Ada", "-c", "user.email=ada@example.com", "commit-tree", "-p", "HEAD", "-m", "x", r.tree(files))
		r.in("", "update-ref", "refs/heads/"+branch, id)
		for _, req := range []gitop.Request{
			{Op: gitop.OpSwitch, Branch: branch}, {Op: gitop.OpSwitch, Branch: "new", Create: true, Rev: branch}, {Op: gitop.OpMerge, Rev: branch},
		} {
			_, err := r.do(req)
			var u *Unsupported
			if !errors.As(err, &u) {
				t.Errorf("%s %s: %v", req.Op, branch, err)
				continue
			}
			if what, safe, next := u.Plain(); !strings.Contains(what, "does not have") || safe == "" || next == "" {
				t.Errorf("%q %q %q", what, safe, next)
			}
		}
	}
	if b, _ := os.ReadFile(page); string(b) != "one" {
		t.Errorf("the page now has %q", b)
	}
	if _, err := r.do(gitop.Request{Op: gitop.OpSwitch, Branch: "missing"}); err == nil || errors.As(err, new(*Unsupported)) {
		t.Errorf("a missing branch: %v", err)
	}
	if _, err := r.do(gitop.Request{Op: gitop.OpSwitch, Branch: "mine", Create: true}); err != nil {
		t.Errorf("a new branch: %v", err)
	}
}
