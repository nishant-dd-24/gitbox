package managed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/courier/couriertest"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// online is a rig whose GitHub is a hub, with a teammate who works on the
// same repository.
type online struct {
	*rig
	hub     *couriertest.Hub
	gh      *GitHub
	there   string // GitHub's repository
	notices []string
	codes   int
}

func newOnline(t *testing.T) *online {
	t.Helper()
	exe, err := FindGit()
	if err != nil {
		t.Fatal(err)
	}
	t.Parallel()
	o := &online{hub: couriertest.New(t, exe)}
	o.there = filepath.Join(o.hub.Root, "octo", "WebShop.git")
	o.gh = o.github()
	o.rig = &rig{T: t}
	o.at(o.hub.Root, "init", "--quiet", "--bare", "--initial-branch=main", o.there)
	return o
}

func (o *online) github() *GitHub {
	return &GitHub{Start: o.hub.Start, Settings: courier.Settings{Owner: "octo", Repo: "WebShop", ClientID: "Iv1.test"},
		Show: func(c *courier.Code) {
			if c != nil {
				o.codes++
			}
		},
		Notice: func(s string) { o.notices = append(o.notices, s) }}
}

// at runs git in dir as somebody else than Gitbox.
func (o *online) at(dir string, args ...string) string {
	o.Helper()
	exe, err := FindGit()
	if err != nil {
		o.Fatal(err)
	}
	c := exec.Command(exe, append([]string{"-c", "user.name=Tim", "-c", "user.email=tim@example.com", "-c", "core.autocrlf=false"}, args...)...)
	c.Dir = dir
	c.Env = append(baseEnv(exe), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(o.hub.Root, "none"))
	out, err := c.CombinedOutput()
	if err != nil {
		o.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// teammate commits files to branch on GitHub.
func (o *online) teammate(branch string, files map[string]string) string {
	o.Helper()
	dir := o.TempDir()
	o.at(dir, "init", "--quiet", "--initial-branch="+branch)
	if o.at(o.there, "branch", "--list", branch) != "" {
		o.at(dir, "pull", "--quiet", o.there, branch)
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			o.Fatal(err)
		}
	}
	o.at(dir, "add", "-A")
	o.at(dir, "commit", "--quiet", "-m", "from Tim")
	o.at(dir, "push", "--quiet", o.there, "HEAD:refs/heads/"+branch)
	return o.at(dir, "rev-parse", "HEAD")
}

// clone downloads the project and makes it the rig's.
func (o *online) clone() {
	o.Helper()
	root := filepath.Join(o.TempDir(), "state", "managed")
	p, err := Clone(context.Background(), root, "octo/WebShop", filepath.Join(o.TempDir(), "WebShop"), o.gh)
	if err != nil {
		o.Fatal(err)
	}
	self, _ := os.Executable()
	copies, err := p.OpenCopies(self, session)
	if err != nil {
		o.Fatal(err)
	}
	o.root, o.p, o.copies = root, p, copies
	o.run = &Runner{Project: p, Self: self, BeforeWrite: copies.BeforeWrite, GitHub: o.gh}
	o.Cleanup(func() { o.gh.Close() })
}

func (o *online) read(name string) string {
	o.Helper()
	b, err := os.ReadFile(filepath.Join(o.p.Folder, filepath.FromSlash(name)))
	if err != nil {
		o.Fatal(err)
	}
	return string(b)
}

// must does req, which has to work.
func (o *online) must(req gitop.Request) *gitop.Result {
	o.Helper()
	r, err := o.do(req)
	if err != nil {
		o.Fatalf("%s: %v", req.Op, err)
	}
	return r
}

func kindOf(err error) string {
	var ge *gitop.Error
	if errors.As(err, &ge) {
		return ge.Kind
	}
	return fmt.Sprint(err)
}

// The way of a student's day: download, work, upload, and get what a
// teammate did.
func TestCloneWorkUpload(t *testing.T) {
	o := newOnline(t)
	first := o.teammate("main", map[string]string{"Default.aspx": "<h1>Shop</h1>\n", "App_Code/Basket.cs": "class Basket {}\n"})
	o.teammate("other", map[string]string{"other.txt": "x\n"})
	o.clone()
	if o.hub.SignIns() != 0 {
		t.Error("a public project was downloaded only after a sign-in")
	}
	if got := o.read("Default.aspx"); got != "<h1>Shop</h1>\r\n" {
		t.Errorf("the file is %q", got)
	}
	st := o.must(gitop.Request{Op: gitop.OpStatus}).Status
	if st.Branch != "main" || len(st.Files) != 0 || st.Upstream != "origin/main" {
		t.Errorf("status after the download: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(o.p.Folder, ".git")); !os.IsNotExist(err) {
		t.Errorf("there is a .git: %v", err)
	}
	if _, err := os.Stat(filepath.Join(o.p.Dir(), unfinished)); !os.IsNotExist(err) {
		t.Errorf("the mark is still there: %v", err)
	}

	o.write("Default.aspx", "<h1>Web shop</h1>\r\n")
	saved := o.must(gitop.Request{Op: gitop.OpCommit, Message: "New title", Paths: []string{"Default.aspx"}, Identity: ada}).Commit
	m := o.must(gitop.Request{Op: gitop.OpPush, Branch: "main"}).Moved
	if m.Old != first || m.New != saved.ID || o.at(o.there, "rev-parse", "main") != saved.ID {
		t.Errorf("uploaded %+v; GitHub is at %s", m, o.at(o.there, "rev-parse", "main"))
	}
	if o.codes != 1 || o.hub.SignIns() != 1 {
		t.Errorf("%d codes shown, %d sign-ins", o.codes, o.hub.SignIns())
	}
	if m = o.must(gitop.Request{Op: gitop.OpPush, Branch: "main"}).Moved; m.Old != saved.ID || m.New != saved.ID {
		t.Errorf("uploaded again: %+v", m)
	}

	theirs := o.teammate("main", map[string]string{"App_Code/Basket.cs": "class Basket { int n; }\n", "Neu/größe.txt": "ä\n"})
	b := o.must(gitop.Request{Op: gitop.OpFetch}).Branches
	if i := slices.IndexFunc(b.Branches, func(x gitop.Branch) bool { return x.Name == "main" && !x.Remote }); i < 0 || b.Branches[i].Behind != 1 {
		t.Errorf("after looking: %+v", b.Branches)
	}
	if m = o.must(gitop.Request{Op: gitop.OpPull, Branch: "main"}).Moved; m.New != theirs {
		t.Errorf("got %+v", m)
	}
	if got := o.read("Neu/größe.txt"); got != "ä\r\n" {
		t.Errorf("the new file is %q", got)
	}
	if o.hub.SignIns() != 1 {
		t.Errorf("%d sign-ins in one session", o.hub.SignIns())
	}
	if len(o.notices) != 0 {
		t.Errorf("notices: %q", o.notices)
	}
}

func TestUploadRefused(t *testing.T) {
	o := newOnline(t)
	o.teammate("main", map[string]string{"a.txt": "1\n"})
	o.clone()
	o.write("mine.txt", "mine\n")
	mine := o.must(gitop.Request{Op: gitop.OpCommit, Message: "Mine", Paths: []string{"mine.txt"}, Identity: ada}).Commit.ID
	theirs := o.teammate("main", map[string]string{"a.txt": "2\n"})
	// Not looked at since, and then known.
	for range 2 {
		if _, err := o.do(gitop.Request{Op: gitop.OpPush, Branch: "main"}); kindOf(err) != gitop.ErrRejected {
			t.Errorf("newer work there: %v", err)
		}
		o.must(gitop.Request{Op: gitop.OpFetch})
	}
	if _, err := o.do(gitop.Request{Op: gitop.OpPull, Branch: "main"}); kindOf(err) != gitop.ErrDiverged {
		t.Errorf("both have work: %v", err)
	}
	// Replaced on purpose: only what the user saw.
	if _, err := o.do(gitop.Request{Op: gitop.OpPush, Branch: "main", Lease: mine}); kindOf(err) != gitop.ErrRejected {
		t.Errorf("a lease on something else: %v", err)
	}
	m := o.must(gitop.Request{Op: gitop.OpPush, Branch: "main", Lease: theirs}).Moved
	if m.Old != theirs || o.at(o.there, "rev-parse", "main") != mine || o.git("rev-parse", gitop.ReplacedRef("main", theirs)) != theirs {
		t.Errorf("replaced: %+v", m)
	}

	hook := filepath.Join(o.there, "hooks", "pre-receive")
	os.MkdirAll(filepath.Dir(hook), 0o755)
	os.WriteFile(hook, []byte("#!/bin/sh\necho 'error: GH006: Protected branch update failed for refs/heads/main.' >&2\nexit 1\n"), 0o755)
	o.write("mine.txt", "mine 2\n")
	o.must(gitop.Request{Op: gitop.OpCommit, Message: "Mine 2", Paths: []string{"mine.txt"}, Identity: ada})
	if _, err := o.do(gitop.Request{Op: gitop.OpPush, Branch: "main"}); kindOf(err) != gitop.ErrProtected {
		t.Errorf("protected: %v", err)
	}
	if o.at(o.there, "rev-parse", "main") != mine {
		t.Error("GitHub's branch moved")
	}
}

func TestNewBranchAndPrune(t *testing.T) {
	o := newOnline(t)
	o.teammate("main", map[string]string{"a.txt": "1\n"})
	o.teammate("basket", map[string]string{"b.txt": "1\n"})
	o.clone()
	o.must(gitop.Request{Op: gitop.OpSwitch, Branch: "login-page", Create: true})
	if m := o.must(gitop.Request{Op: gitop.OpPush, Branch: "login-page"}).Moved; m.Old != "" {
		t.Errorf("a new branch: %+v", m)
	}
	if st := o.must(gitop.Request{Op: gitop.OpStatus}).Status; st.Upstream != "origin/login-page" {
		t.Errorf("it follows %q", st.Upstream)
	}
	// basket goes, and basket/2 comes in its place; and names that this PC
	// cannot hold.
	id := o.at(o.there, "rev-parse", "main")
	o.at(o.there, "branch", "-D", "basket")
	o.at(o.there, "branch", "basket/2", "main")
	o.at(o.there, "pack-refs", "--all")
	f, _ := os.OpenFile(filepath.Join(o.there, "packed-refs"), os.O_APPEND|os.O_WRONLY, 0)
	fmt.Fprintf(f, "%s refs/heads/x/AUX\n%s refs/heads/x/MAIN\n%s refs/heads/x/main\n", id, id, id)
	f.Close()
	got := o.must(gitop.Request{Op: gitop.OpFetch}).Branches
	var names []string
	for _, b := range got.Branches {
		if b.Remote {
			names = append(names, b.Name)
		}
	}
	slices.Sort(names)
	if want := []string{"origin/basket/2", "origin/login-page", "origin/main", "origin/x/MAIN"}; !slices.Equal(names, want) {
		t.Errorf("GitHub's branches %q, want %q", names, want)
	}
	if len(o.notices) != 1 || !strings.Contains(o.notices[0], "x/AUX") || !strings.Contains(o.notices[0], "x/main") {
		t.Errorf("said %q", o.notices)
	}
}

func TestPrivateProject(t *testing.T) {
	o := newOnline(t)
	o.teammate("main", map[string]string{"a.txt": "1\n"})
	o.hub.Private(true)
	o.hub.Answer(`{"error":"access_denied"}`)
	root, folder := filepath.Join(t.TempDir(), "managed"), filepath.Join(t.TempDir(), "WebShop")
	_, err := Clone(t.Context(), root, "octo/WebShop", folder, o.gh)
	var ne *NetworkError
	if !errors.As(err, &ne) || !ne.SignIn() {
		t.Errorf("refused on GitHub: %v", err)
	}
	// A failed download leaves nothing.
	if ents, _ := os.ReadDir(root); len(ents) != 0 {
		t.Errorf("left %v", ents)
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Errorf("left the folder: %v", err)
	}
	o.hub.Answer("")
	o.clone()
	if o.hub.SignIns() != 1 || o.gh.Grant() == nil || o.gh.Grant().Who.Login != "octo-student" {
		t.Errorf("%d sign-ins, %+v", o.hub.SignIns(), o.gh.Grant())
	}
	// The user ended Gitbox on another computer, and GitHub this sign-in
	// with it: whatever they want next asks for a new one.
	ended := 0
	o.gh.Ended = func() { ended++ }
	s := o.begin(nil)
	for i, op := range []func(){
		func() { o.must(gitop.Request{Op: gitop.OpFetch}) },
		func() {
			o.write("a.txt", "2\r\n")
			if err := s.CopyNow(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := s.Backups.send(t.Context(), true); !errors.Is(err, ErrLater) || o.gh.Grant() != nil {
				t.Errorf("a backup with a dead sign-in: %v, %+v", err, o.gh.Grant())
			}
			if st := s.Backups.State(); st.Account != "" || st.Trouble != "" || !s.Backups.Waiting() {
				t.Errorf("the backup's state: %+v", st)
			}
			o.must(gitop.Request{Op: gitop.OpFetch})
			if err := s.Backups.send(t.Context(), true); err != nil {
				t.Errorf("the backup after a new sign-in: %v", err)
			}
		},
	} {
		o.hub.EndSignIn()
		if op(); ended != i+1 || o.hub.SignIns() != i+2 || o.gh.Grant() == nil {
			t.Errorf("%d: told %d times, %d sign-ins, %+v", i, ended, o.hub.SignIns(), o.gh.Grant())
		}
	}
	// It is shown to this account, which may not upload.
	o.hub.ReadOnly(true)
	_, err = o.do(gitop.Request{Op: gitop.OpPush, Branch: "main"})
	if !errors.As(err, &ne) || ne.SignIn() || ne.shutOut() != noApp || !strings.Contains(ne.Ask(), "octo-student") {
		t.Errorf("an upload that GitHub refuses: %v, %+v", err, ne)
	}
	o.hub.ReadOnly(false)
	if err := s.End(t.Context()); err != nil {
		t.Error(err)
	}
	// Not a repository of this account's.
	other := o.github()
	other.Settings.Repo = "Secret"
	defer other.Close()
	if _, err := Clone(t.Context(), root, "octo/Secret", folder, other); !errors.As(err, &ne) || ne.SignIn() || ne.shutOut() != noAccess {
		t.Errorf("no such repository: %v", err)
	}
}

// Whatever cuts a transfer off, the project stays as it was and the next
// try works.
func TestTransferCutOff(t *testing.T) {
	o := newOnline(t)
	old := o.teammate("main", map[string]string{"a.txt": "1\n"})
	o.clone()
	big := map[string]string{}
	for i := range 40 {
		big[fmt.Sprintf("img/%d.bin", i)] = strings.Repeat(fmt.Sprintf("%d %x;", i, i*7919), 20000)
	}
	now := o.teammate("main", big)

	ctx, cancel := context.WithCancel(t.Context())
	o.hub.Before(func(r *http.Request) {
		if r.Method == "POST" {
			io.Copy(io.Discard, r.Body) // only then the server sees the other side go
			cancel()
			<-r.Context().Done()
		}
	})
	start := time.Now()
	if _, err := o.p.Fetch(ctx, o.gh); !errors.Is(err, context.Canceled) || time.Since(start) > 8*time.Second {
		t.Errorf("cancelled: %v after %v", err, time.Since(start))
	}
	if got := o.git("rev-parse", "origin/main"); got != old {
		t.Errorf("origin/main moved to %s", got)
	}
	o.hub.Before(nil)
	if m := o.must(gitop.Request{Op: gitop.OpPull, Branch: "main"}).Moved; m.New != now {
		t.Errorf("then: %+v", m)
	}
	o.write("mine.bin", strings.Repeat("mine ", 1<<20))
	o.must(gitop.Request{Op: gitop.OpCommit, Message: "Mine", Paths: []string{"mine.bin"}, Identity: ada})
	o.hub.Close()
	_, err := o.do(gitop.Request{Op: gitop.OpPush, Branch: "main"})
	var ne *NetworkError
	if !errors.As(err, &ne) || ne.SignIn() {
		t.Errorf("no network: %v", err)
	} else if what, _, _ := ne.Plain(); what != "Gitbox cannot reach GitHub." {
		t.Errorf("no network: %q", what)
	}
	o.gh.Close()
	if _, err := o.do(gitop.Request{Op: gitop.OpFetch}); !errors.Is(err, ErrEnded) {
		t.Errorf("after the session: %v", err)
	}
}

func TestCloneOfWhatWindowsCannotHold(t *testing.T) {
	o := newOnline(t)
	o.teammate("main", map[string]string{"a.txt": "1\n", ".gitattributes": "*.psd filter=lfs\n", "x.psd": "x"})
	folder := filepath.Join(t.TempDir(), "WebShop")
	_, err := Clone(t.Context(), filepath.Join(t.TempDir(), "managed"), "octo/WebShop", folder, o.gh)
	var u *Unsupported
	if !errors.As(err, &u) || !u.Whole {
		t.Errorf("%v", err)
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Errorf("left the folder: %v", err)
	}
}

func TestCloneEmptyAndCutOff(t *testing.T) {
	o := newOnline(t)
	o.clone()
	if st := o.must(gitop.Request{Op: gitop.OpStatus}).Status; st.Branch != "main" || st.Head != "" {
		t.Errorf("an empty repository: %+v", st)
	}
	o.write("a.txt", "1\n")
	id := o.must(gitop.Request{Op: gitop.OpCommit, Message: "First", Paths: []string{"a.txt"}, Identity: ada}).Commit.ID
	o.must(gitop.Request{Op: gitop.OpPush, Branch: "main"})
	if got := o.at(o.there, "rev-parse", "main"); got != id {
		t.Errorf("GitHub is at %s", got)
	}

	// Cut off between the files: the next session writes the rest, and
	// what was typed since stays.
	o.teammate("main", map[string]string{"b.txt": "2\n", "c/d.txt": "3\n"})
	o.gh = o.github()
	o.clone()
	os.WriteFile(filepath.Join(o.p.Dir(), unfinished), nil, 0o600)
	os.Remove(filepath.Join(o.p.GitDir(), "index"))
	os.RemoveAll(filepath.Join(o.p.Folder, "c"))
	o.write("b.txt", "typed\r\n")
	self, _ := os.Executable()
	s, err := o.p.Start(t.Context(), StartOptions{Self: self})
	if err != nil {
		t.Fatal(err)
	}
	defer s.End(context.Background())
	if o.read("c/d.txt") != "3\r\n" || o.read("b.txt") != "typed\r\n" {
		t.Errorf("%q %q", o.read("c/d.txt"), o.read("b.txt"))
	}
	if st := o.must(gitop.Request{Op: gitop.OpStatus}).Status; len(st.Files) != 1 || st.Files[0].Path != "b.txt" {
		t.Errorf("then: %+v", st.Files)
	}
}

// What GitHub answers to an upload, in its words and in Git's.
func TestUploaded(t *testing.T) {
	const ref = "refs/heads/main"
	for out, want := range map[string]string{
		"ok " + ref + "\n":                                     "",
		"error " + ref + " fetch first\n":                      gitop.ErrRejected,
		"error " + ref + " incorrect old value provided\n":     gitop.ErrRejected,
		"error " + ref + " failed to update ref\n":             gitop.ErrRejected,
		"error " + ref + " protected branch hook declined\n":   gitop.ErrProtected,
		"error " + ref + " pre-receive hook declined\n":        gitop.ErrGitFailed,
		"ok refs/heads/other\n":                                gitop.ErrGitFailed,
		"error refs/heads/other fetch first\nok " + ref + "\n": "",
	} {
		err := uploaded(out, "", ref, nil)
		var e *gitop.Error
		if errors.As(err, &e); (want == "") != (err == nil) || err != nil && e.Kind != want {
			t.Errorf("%q: %v, want %q", out, err, want)
		}
	}
}

// Each reason that GitHub gives has its own sentence and one thing to do
// (S-06), and none of them ends with "ask somebody" alone.
func TestShutOut(t *testing.T) {
	who := func(login string, includes bool) *auth.Grant {
		return &auth.Grant{Who: auth.Account{ID: 1, Login: login}, Reach: &auth.Reach{Includes: includes}}
	}
	const link = "https://github.com/apps/gitbox-lab/installations/new"
	for _, c := range []struct {
		name, kind string
		grant      *auth.Grant
		app        string
		what, next string
		ask        []string // nil has no message
	}{
		{"hidden", courier.Unseen, who("asha-k", false), "gitbox-lab", "does not show wad-lab/CampusEvents", "wad-lab has to let you", []string{"1. ", "2. ", "asha-k", link}},
		{"hidden, unknown app", courier.Unseen, who("asha-k", false), "", "does not show", "Send them this message", []string{"asha-k", "Applications"}},
		{"only for reading", courier.ReadOnly, who("asha-k", true), "gitbox-lab", "cannot change it yet", "Send them this message", []string{"asha-k", "role Write"}},
		{"the app is not allowed", courier.ReadOnly, who("asha-k", false), "gitbox-lab", "does not let Gitbox upload", "Send them this message", []string{"asha-k", link}},
		{"nothing is known of the sign-in", courier.ReadOnly, nil, "", "does not let Gitbox upload", "Send them this message", []string{"add my account."}},
		{"one's own", courier.Unseen, who("WAD-lab", false), "gitbox-lab", "does not let Gitbox into", link, nil},
		{"the rules for uploads", courier.Refused, who("asha-k", true), "gitbox-lab", "was not accepted", "show the details", nil},
		{"nobody is signed in", courier.NoSignIn, nil, "", "needs a sign-in", "type the code", nil},
		{"no network", courier.Offline, who("asha-k", true), "", "cannot reach GitHub", "internet connection", nil},
	} {
		e := &NetworkError{Repo: "wad-lab/CampusEvents", Err: &courier.Problem{Kind: c.kind, Text: "x"}, App: c.app, Grant: c.grant}
		what, safe, next := e.Plain()
		if !strings.Contains(what, c.what) || safe == "" || !strings.Contains(next, c.next) {
			t.Errorf("%s: %q, %q, %q", c.name, what, safe, next)
		}
		ask := e.Ask()
		if (ask == "") != (c.ask == nil) || strings.Contains(next, "message") != (ask != "") {
			t.Errorf("%s: the message is %q", c.name, ask)
		}
		for _, w := range c.ask {
			if !strings.Contains(ask, w) {
				t.Errorf("%s: %q is not in %q", c.name, w, ask)
			}
		}
	}
}
