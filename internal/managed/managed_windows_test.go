package managed

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/vstudio"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// The test binary plays gitbox.exe for the helpers.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "__gitop":
			os.Exit(gitop.Main(os.Args[2:]))
		case "__snaplist":
			os.Exit(recovery.ListMain(os.Args[2:]))
		case "__vs":
			os.Exit(vstudio.Main(os.Args[2:]))
		case "__bring":
			os.Exit(bringMain(os.Args[2:]))
		}
	}
	os.Exit(m.Run())
}

const session = "0123456789abcdef"

type rig struct {
	*testing.T
	root   string
	p      *Project
	copies *Copies
	run    *Runner
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{T: t, root: filepath.Join(t.TempDir(), "state", "managed")}
	var err error
	if r.p, err = Create(context.Background(), r.root, "octo/WebShop", filepath.Join(t.TempDir(), "WebShop"), ""); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if r.copies, err = r.p.OpenCopies(self, session); err != nil {
		t.Fatal(err)
	}
	r.run = &Runner{Project: r.p, Self: self, BeforeWrite: r.copies.BeforeWrite}
	return r
}

func (r *rig) write(name, body string) string {
	r.Helper()
	p := filepath.Join(r.p.Folder, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		r.Fatal(err)
	}
	return p
}

func (r *rig) do(req gitop.Request) (*gitop.Result, error) {
	r.Helper()
	req.Version = gitop.Version
	b, err := json.Marshal(req)
	if err != nil {
		r.Fatal(err)
	}
	write := req.Op != gitop.OpStatus && req.Op != gitop.OpLog && req.Op != gitop.OpDiff
	out, err := r.run.Run(context.Background(), req.Op, b, write, gitop.Network(req.Op))
	if err != nil {
		return nil, err
	}
	return gitop.ParseResult(&req, out)
}

// git runs git on the project as the tests' own hand.
func (r *rig) git(args ...string) string {
	r.Helper()
	c := exec.Command(r.p.git, args...)
	c.Dir = r.p.Folder
	c.Env = append(baseEnv(r.p.git), gitop.ManagedEnv(r.p.GitDir(), r.p.Folder)...)
	out, err := c.CombinedOutput()
	if err != nil {
		r.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

var ada = &gitop.Identity{Name: "Ada", Email: "ada@example.com"}

func TestCreateAndOpen(t *testing.T) {
	r := newRig(t)
	if ents, _ := os.ReadDir(r.p.Folder); len(ents) != 0 {
		t.Errorf("the project's folder holds %v; Visual Studio must find no repository there", ents)
	}
	for _, p := range []string{r.p.Dir(), r.p.GitDir(), filepath.Join(r.p.Dir(), recordFile), filepath.Join(r.p.GitDir(), "config"), filepath.Join(r.p.GitDir(), "info", "exclude")} {
		fsafetest.CheckPrivate(t, p)
	}
	if _, err := os.Stat(filepath.Join(r.p.GitDir(), "hooks")); !os.IsNotExist(err) {
		t.Errorf("there are hooks: %v", err)
	}
	if got := r.git("config", "remote.origin.url"); got != "https://github.com/octo/WebShop.git" {
		t.Errorf("origin %q", got)
	}
	if got := r.git("symbolic-ref", "HEAD"); got != "refs/heads/main" {
		t.Errorf("HEAD %q", got)
	}

	p, err := Open(r.root, r.p.ID)
	if err != nil || p.Folder != r.p.Folder || p.Repo != "octo/WebShop" {
		t.Fatalf("%+v %v", p, err)
	}
	all, bad, err := List(r.root)
	if err != nil || len(all) != 1 || len(bad) != 0 || all[0].ID != r.p.ID {
		t.Fatalf("%v %v %v", all, bad, err)
	}
	// Moved, and then another folder in its place.
	moved := r.p.Folder + "-old"
	if err := os.Rename(r.p.Folder, moved); err != nil {
		t.Fatal(err)
	}
	if p, err := Open(r.root, r.p.ID); !errors.Is(err, ErrFolderGone) || p == nil {
		t.Errorf("moved: %v", err)
	}
	if err := os.Mkdir(r.p.Folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if p, err := Open(r.root, r.p.ID); !errors.Is(err, ErrFolderReplaced) || p == nil {
		t.Errorf("replaced: %v", err)
	}
	os.Remove(r.p.Folder)
	fsafetest.Link(t, moved, r.p.Folder)
	if _, err := Open(r.root, r.p.ID); !errors.Is(err, ErrFolderReplaced) {
		t.Errorf("a link in its place: %v", err)
	}
	// Even a step that only reads asks again.
	if _, err := r.do(gitop.Request{Op: gitop.OpStatus}); !errors.Is(err, ErrFolderReplaced) {
		t.Errorf("status: %v", err)
	}
	// A record that was changed is not believed.
	rec := filepath.Join(r.p.Dir(), recordFile)
	b, _ := os.ReadFile(rec)
	os.WriteFile(rec, []byte(strings.Replace(string(b), "octo/WebShop", "../../x", 1)), 0o600)
	if _, bad, _ := List(r.root); !slices.Equal(bad, []string{r.p.ID}) {
		t.Errorf("a damaged record: %v", bad)
	}
}

func TestCreateRefuses(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Gitbox", "managed")
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	os.MkdirAll(filepath.Join(repo, ".git"), 0o755)
	os.MkdirAll(filepath.Join(repo, "sub"), 0o755)
	cloud := filepath.Join(base, "OneDrive - School")
	os.MkdirAll(filepath.Join(cloud, "Documents"), 0o755)
	t.Setenv("OneDriveCommercial", cloud)
	os.MkdirAll(filepath.Join(base, "real"), 0o755)
	fsafetest.Link(t, filepath.Join(base, "real"), filepath.Join(base, "link"))
	os.WriteFile(filepath.Join(base, "file"), nil, 0o644)

	for name, c := range map[string]struct{ repo, folder, want string }{
		"exists":           {"o/r", repo, "exists already"},
		"a file":           {"o/r", filepath.Join(base, "file"), "exists already"},
		"no parent":        {"o/r", filepath.Join(base, "none", "x"), "does not exist"},
		"in a repository":  {"o/r", filepath.Join(repo, "sub", "x"), "inside the Git repository"},
		"OneDrive":         {"o/r", filepath.Join(strings.ToUpper(cloud), "documents", "x"), "OneDrive uploads"},
		"through a link":   {"o/r", filepath.Join(base, "link", "x"), "link to another place"},
		"network":          {"o/r", `\\localhost\C$\x`, "not on a drive"},
		"Gitbox's own":     {"o/r", filepath.Join(filepath.Dir(root), "x"), "inside Gitbox's own folder"},
		"no such drive":    {"o/r", `Q:\x\y`, "not a built-in disk"},
		"no owner":         {"", filepath.Join(base, "x"), "OWNER/REPO"},
		"not a repository": {"o/r/x", filepath.Join(base, "x"), "want OWNER/REPO"},
	} {
		p, err := Create(context.Background(), root, c.repo, c.folder, "")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v %v, want %q", name, p, err, c.want)
		}
	}
	if _, err := Create(context.Background(), root, "o/r", filepath.Join(base, "y"), "bad..name"); err == nil {
		t.Error("a bad branch name was accepted")
	}
	if left, _ := os.ReadDir(root); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	for _, p := range []string{"x", "y"} {
		if _, err := os.Lstat(filepath.Join(base, p)); !os.IsNotExist(err) {
			t.Errorf("%s was made", p)
		}
	}
}

// openAlone opens path as Visual Studio does with its own files: nobody
// else can even read it.
func openAlone(t *testing.T, path string) {
	t.Helper()
	name, _ := syscall.UTF16PtrFromString(path)
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.CloseHandle(h) })
}

// The first commit of a Web Forms project while Visual Studio has it open
// (E12): the files that count go in, with LF as teammates have them, and
// what Visual Studio keeps for itself stays out.
func TestFirstCommitWithVisualStudioOpen(t *testing.T) {
	r := newRig(t)
	page := "<%@ Page Language=\"C#\" %>\r\n<html>\r\n</html>\r\n"
	r.write("WebShop.slnx", "<Solution />\r\n")
	r.write("WebShop/Default.aspx", page)
	r.write("WebShop/Default.aspx.cs", "class _Default { }\r\n")
	r.write("WebShop/Web.config", "<configuration />\r\n")
	r.write("WebShop/WebShop.csproj", "<Project />\r\n")
	r.write("WebShop/Release/notes.txt", "a folder that a person named\r\n")
	r.write("WebShop/WebShop.csproj.user", "mine")
	r.write("WebShop/bin/WebShop.dll", "MZ")
	r.write("WebShop/obj/Debug/x.cache", "x")
	r.write("packages/Some.1.0/lib/Some.dll", "MZ")
	openAlone(t, r.write(".vs/WebShop/FileContentIndex/a.vsidx", "index"))
	openAlone(t, r.write("WebShop/App_Data/Shop.mdf", "pages"))

	st, err := r.do(gitop.Request{Op: gitop.OpStatus})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range st.Status.Files {
		paths = append(paths, f.Path)
	}
	sort.Strings(paths)
	want := []string{"WebShop.slnx", "WebShop/Default.aspx", "WebShop/Default.aspx.cs", "WebShop/Release/notes.txt", "WebShop/Web.config", "WebShop/WebShop.csproj"}
	if !slices.Equal(paths, want) {
		t.Fatalf("status lists %q", paths)
	}
	c, err := r.do(gitop.Request{Op: gitop.OpCommit, Message: "First page\n", Paths: paths, Identity: ada})
	if err != nil {
		t.Fatal(err)
	}
	if c.Commit.Branch != "main" {
		t.Errorf("%+v", c.Commit)
	}
	if got := r.git("ls-tree", "-r", "--name-only", "HEAD"); got != strings.Join(want, "\n") {
		t.Errorf("committed %q", got)
	}
	if got := r.git("cat-file", "-s", "HEAD:WebShop/Default.aspx"); got != strconv.Itoa(len(page)-3) { // without the three CRs
		t.Errorf("the page has %s bytes in the repository, %d on the disk", got, len(page))
	}
	if b, _ := os.ReadFile(filepath.Join(r.p.Folder, "WebShop", "Default.aspx")); string(b) != page {
		t.Errorf("the file on the disk changed: %q", b)
	}
	if st, err = r.do(gitop.Request{Op: gitop.OpStatus}); err != nil || len(st.Status.Files) != 0 {
		t.Errorf("after the commit: %+v %v", st, err)
	}
	// A copy was made first, and Visual Studio finds no repository.
	if m, err := r.copies.Store.Latest(session); err != nil || m == nil || len(m.Files) != len(want) || m.Reason != recovery.ReasonBeforeGitOp {
		t.Errorf("recovery copy: %+v %v", m, err)
	}
	if _, err := os.Lstat(filepath.Join(r.p.Folder, ".git")); !os.IsNotExist(err) {
		t.Errorf(".git: %v", err)
	}
}

// S11: after "Create Git Repository" in Visual Studio nothing is saved to
// Git until that repository is gone, but the copies on this PC go on and
// hold all files.
func TestSecondRepository(t *testing.T) {
	for _, at := range []string{".git", "WebShop/.git"} {
		t.Run(at, func(t *testing.T) {
			r := newRig(t)
			r.write("WebShop/Default.aspx", "page")
			r.write("WebShop/bin/WebShop.dll", "MZ")
			if out, err := exec.Command(r.p.git, "init", "-q", filepath.Join(r.p.Folder, filepath.Dir(at))).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			_, err := r.do(gitop.Request{Op: gitop.OpCommit, Message: "x\n", Paths: []string{"WebShop/Default.aspx"}, Identity: ada})
			var tr *Trouble
			if !errors.As(err, &tr) || !slices.Equal(tr.Repositories, []string{filepath.FromSlash(at)}) || !strings.Contains(err.Error(), "Create Git Repository") {
				t.Fatalf("commit: %v", err)
			}
			m, err := r.copies.Take(context.Background(), recovery.ReasonPeriodic)
			if err != nil || m == nil || len(m.Files) != 1 || m.Files[0].Path != "WebShop/Default.aspx" {
				t.Fatalf("recovery copy: %+v %v", m, err)
			}
			os.RemoveAll(filepath.Join(r.p.Folder, filepath.FromSlash(at)))
			if _, err := r.do(gitop.Request{Op: gitop.OpCommit, Message: "x\n", Paths: []string{"WebShop/Default.aspx"}, Identity: ada}); err != nil {
				t.Fatalf("after it is gone: %v", err)
			}
		})
	}
}

// S13: no operation writes through a link that stands in the project.
func TestLinkInTheProject(t *testing.T) {
	for kind, link := range fsafetest.FolderLinks {
		t.Run(kind, func(t *testing.T) {
			r := newRig(t)
			r.write("sub/a.txt", "saved")
			if _, err := r.do(gitop.Request{Op: gitop.OpCommit, Message: "x\n", Paths: []string{"sub/a.txt"}, Identity: ada}); err != nil {
				t.Fatal(err)
			}
			outside := t.TempDir()
			os.WriteFile(filepath.Join(outside, "a.txt"), []byte("outside"), 0o644)
			os.RemoveAll(filepath.Join(r.p.Folder, "sub"))
			link(t, outside, filepath.Join(r.p.Folder, "sub"))
			for _, req := range []gitop.Request{
				{Op: gitop.OpDiscard, Paths: []string{"sub/a.txt"}},
				{Op: gitop.OpReset, Rev: "HEAD", Mode: gitop.ResetHard},
			} {
				_, err := r.do(req)
				var tr *Trouble
				if !errors.As(err, &tr) || !slices.Equal(tr.Links, []string{"sub"}) {
					t.Errorf("%s: %v", req.Op, err)
				}
			}
			if b, _ := os.ReadFile(filepath.Join(outside, "a.txt")); string(b) != "outside" {
				t.Errorf("written through the link: %q", b)
			}
		})
	}
}

// One Gitbox at a time, and what a crashed Git left does not stop the
// next session.
func TestLock(t *testing.T) {
	r := newRig(t)
	l, stale, err := r.p.Lock()
	if err != nil || len(stale) != 0 {
		t.Fatal(stale, err)
	}
	if _, _, err := r.p.Lock(); !errors.Is(err, ErrInUse) {
		t.Errorf("a second one: %v", err)
	}
	r.write("a.txt", "a")
	os.WriteFile(filepath.Join(r.p.GitDir(), "index.lock"), nil, 0o600)
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
	if _, stale, err = r.p.Lock(); err != nil || !slices.Equal(stale, []string{"index.lock"}) {
		t.Errorf("%v %v", stale, err)
	}
	if _, err := r.do(gitop.Request{Op: gitop.OpCommit, Message: "x\n", Paths: []string{"a.txt"}, Identity: ada}); err != nil {
		t.Error(err)
	}
}

func TestNothingWithoutACopy(t *testing.T) {
	r := newRig(t)
	r.write("a.txt", "a")
	commit := gitop.Request{Op: gitop.OpCommit, Message: "x\n", Paths: []string{"a.txt"}, Identity: ada}
	r.run.BeforeWrite = nil
	if _, err := r.do(commit); !errors.Is(err, ErrNoCopy) {
		t.Errorf("no way to copy: %v", err)
	}
	r.run.BeforeWrite = func(context.Context, string, []string) error { return errors.New("the disk is full") }
	if _, err := r.do(commit); !errors.Is(err, ErrNoCopy) || !strings.Contains(err.Error(), "the disk is full") {
		t.Errorf("a failed copy: %v", err)
	}
	if _, err := r.do(gitop.Request{Op: gitop.OpFetch}); !errors.Is(err, ErrNetwork) {
		t.Errorf("fetch: %v", err)
	}
	if out := r.git("status", "--porcelain"); out != "?? a.txt" {
		t.Errorf("something changed: %q", out)
	}
}

// What an earlier user of the shared account set up plays no part: their
// Git configuration, PATH and variables.
func TestForeignSettingsPlayNoPart(t *testing.T) {
	home := t.TempDir()
	marker := filepath.Join(home, "ran")
	os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[user]\n\tname = Mallory\n\temail = m@example.com\n[core]\n\tautocrlf = false\n\thooksPath = "+filepath.ToSlash(home)+"\n\tfsmonitor = touch "+filepath.ToSlash(marker)+"\n"), 0o644)
	os.WriteFile(filepath.Join(home, "pre-commit"), []byte("#!/bin/sh\ntouch "+filepath.ToSlash(marker)+"\n"), 0o755)
	os.WriteFile(filepath.Join(home, "git.exe"), []byte("not a program"), 0o755)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", home+";"+os.Getenv("PATH"))
	t.Setenv("GIT_DIR", home)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.autocrlf")
	t.Setenv("GIT_CONFIG_VALUE_0", "false")
	r := newRig(t)
	r.write("a.txt", "a\r\n")
	// No identity but the one asked for.
	if _, err := r.do(gitop.Request{Op: gitop.OpCommit, Message: "x\n", Paths: []string{"a.txt"}}); err == nil {
		t.Errorf("committed as %s", r.git("log", "-1", "--format=%an"))
	}
	if _, err := r.do(gitop.Request{Op: gitop.OpCommit, Message: "x\n", Paths: []string{"a.txt"}, Identity: ada}); err != nil {
		t.Fatal(err)
	}
	if who, size := r.git("log", "-1", "--format=%an"), r.git("cat-file", "-s", "HEAD:a.txt"); who != "Ada" || size != "2" {
		t.Errorf("by %s, %s bytes", who, size)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a program from the foreign settings ran")
	}
}

func TestVisualStudioAge(t *testing.T) {
	in := []string{`C:\P\Microsoft Visual Studio\2019\Community\g`, `C:\P\Microsoft Visual Studio\18\Community\g`, `C:\P\Microsoft Visual Studio\2022\Community\g`}
	sort.SliceStable(in, func(i, j int) bool { return vsAge(in[i]) > vsAge(in[j]) })
	if !strings.Contains(in[0], `\18\`) || !strings.Contains(in[2], `\2019\`) {
		t.Errorf("%q", in)
	}
	git, err := FindGit()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("uses %s", git)
}

// Windows lets no new program start while it shuts down (seen in the test
// VM), and Git can break in other ways: recovery copies go on without it.
func TestCopiesWithoutOtherPrograms(t *testing.T) {
	r := newRig(t)
	page := r.write("WebShop/Default.aspx", "one")
	r.write("WebShop/bin/WebShop.dll", "MZ")
	r.write("WebShop/App_Data/Shop.mdf", "a large database") // Git ignores it (S9)
	var said []string
	s, err := r.p.Start(context.Background(), StartOptions{Self: r.run.Self, Notice: func(m string) { said = append(said, m) }})
	if err != nil {
		t.Fatal(err)
	}
	newest := func() (reason, body string, files int) {
		t.Helper()
		all, err := s.Copies.Store.List()
		if err != nil || len(all) == 0 {
			t.Fatalf("copies: %v", err)
		}
		m := all[len(all)-1].Manifest
		b, _, err := s.Copies.Store.ReadBlob(&m.Files[0], 100)
		if err != nil {
			t.Fatal(err)
		}
		return m.Reason, string(b), len(m.Files)
	}
	s.Copies.Self = filepath.Join(t.TempDir(), "gone.exe")
	for _, body := range []string{"two", "three"} {
		os.WriteFile(page, []byte(body), 0o644)
		if err := s.CopyNow(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, got, n := newest(); got != body || n != 1 {
			t.Errorf("the copy has %q in %d files, want %q", got, n, body)
		}
	}
	if len(said) != 1 || !strings.Contains(said[0], "Git could not list") {
		t.Errorf("said %q", said)
	}
	os.WriteFile(page, []byte("four"), 0o644)
	r.write("WebShop/New.aspx", "made since Git was asked")
	if err := errors.Join(s.FinishAlone(context.Background()), s.End(context.Background())); err != nil {
		t.Fatal(err)
	}
	if reason, got, n := newest(); got != "four" || reason != recovery.ReasonSessionEnd || n != 2 {
		t.Errorf("the last copy: %s %q in %d files, want 2", reason, got, n)
	}
	if len(said) != 1 {
		t.Errorf("at the end it asked Git all the same: %q", said)
	}
	if left, err := r.p.Interrupted(); err != nil || len(left) != 0 {
		t.Errorf("journals left: %v %v", left, err)
	}
}

// Git may know a file by another spelling than the disk's: it is no file
// that Git left out.
func TestLeftOut(t *testing.T) {
	r := newRig(t)
	r.write("WebShop/Default.aspx", "x")
	r.write("WebShop/Größe.cs", "x")
	r.write("WebShop/App_Data/Shop.mdf", "x")
	got := r.p.leftOut([]string{"webshop/DEFAULT.aspx", "WebShop/GRÖßE.cs"})
	if len(got) != 1 || !got[winsys.UpperName("WebShop/App_Data/Shop.mdf")] {
		t.Errorf("left out: %v", got)
	}
}
