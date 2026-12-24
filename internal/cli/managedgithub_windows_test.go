package cli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/courier/couriertest"
	"github.com/nishant-dd-24/gitbox/internal/managed"
)

// lab is GitHub, with the project octo/StudentWeb and a teammate.
type lab struct {
	*testing.T
	hub        *couriertest.Hub
	exe        string
	there, tim string
}

func newLab(t *testing.T) *lab {
	t.Helper()
	l := &lab{T: t}
	var err error
	if l.exe, err = managed.FindGit(); err != nil {
		t.Fatal(err)
	}
	l.hub = couriertest.New(t, l.exe)
	was := startCourier
	t.Cleanup(func() { startCourier = was })
	startCourier = l.hub.Start
	l.there, l.tim = filepath.Join(l.hub.Root, "octo", "StudentWeb.git"), t.TempDir()
	l.git(l.hub.Root, "init", "--quiet", "--bare", "--initial-branch=main", l.there)
	l.git(l.tim, "init", "--quiet", "--initial-branch=main")
	return l
}

func (l *lab) git(dir string, args ...string) string {
	l.Helper()
	c := exec.Command(l.exe, append([]string{"-c", "core.autocrlf=false"}, args...)...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Tim", "GIT_AUTHOR_EMAIL=tim@example.com", "GIT_COMMITTER_NAME=Tim", "GIT_COMMITTER_EMAIL=tim@example.com")
	out, err := c.CombinedOutput()
	if err != nil {
		l.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (l *lab) teammate(body string) {
	l.Helper()
	write(l.T, filepath.Join(l.tim, "Default.aspx"), body)
	l.git(l.tim, "add", "-A")
	l.git(l.tim, "commit", "--quiet", "-m", "Tim's page")
	l.git(l.tim, "push", "--quiet", l.there, "main")
}

// signsIn configures the PC for signing in to GitHub.
func (p *pc) signsIn() {
	p.Helper()
	write(p.T, filepath.Join(p.home, "Roaming", "Gitbox", "config.json"), `{"auth":{"client_id":"Iv1.test"}}`)
}

// open is the web interface until it is up, and stop ends it.
func (p *pc) open() (out, errb *syncOut, stop func()) {
	p.Helper()
	opts, err := Parse([]string{"octo/StudentWeb"})
	if err != nil {
		p.Fatal(err)
	}
	opts.NoOpen = true
	cfg, err := loadConfig(opts)
	if err != nil {
		p.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.Cleanup(cancel)
	out, errb = &syncOut{}, &syncOut{}
	done := make(chan int, 1)
	go func() {
		done <- runManagedUI(ctx, opts, cfg, Env{Stdin: strings.NewReader(""), Stdout: out, Stderr: errb})
	}()
	until(p.T, "the page's address", func() bool {
		if len(done) > 0 {
			p.Fatalf("it stopped: %s %s", out, errb)
		}
		return strings.Contains(out.String(), "http://127.0.0.1:")
	})
	return out, errb, func() {
		p.Helper()
		cancel()
		select {
		case code := <-done:
			if code != ExitOK {
				p.Errorf("exit %d: %s %s", code, out, errb)
			}
		case <-time.After(20 * time.Second):
			p.Fatal("it did not stop")
		}
	}
}

// A student's first day and the next: the project comes from GitHub, the
// checkpoints carry the name of the account, the work goes up, and each
// time the sign-in is gone at the end.
func TestManagedFromGitHub(t *testing.T) {
	p := newPC(t)
	l := newLab(t)
	l.hub.Private(true)
	l.teammate("<h1>One</h1>\n")
	hub, git, there, tim, teammate, open := l.hub, l.git, l.there, l.tim, l.teammate, p.open
	p.signsIn()

	folder := filepath.Join(p.home, "ada", "source", "repos", "StudentWeb")
	page := filepath.Join(folder, "Default.aspx")
	out, errb, stop := open()
	p.has("the download", out.String(), "octo/StudentWeb is not on this PC yet", "Downloaded into "+folder)
	p.has("the sign-in", errb.String(), "on your phone", "WDJB-MJHT", "signed in to GitHub as octo-student", "recorded as Asha Rao <4711+octo-student@users.noreply.github.com>")
	if b, err := os.ReadFile(page); err != nil || string(b) != "<h1>One</h1>\r\n" {
		t.Fatalf("the page is %q %v", b, err)
	}
	if hub.Revoked() {
		t.Error("the sign-in is gone while the project is open")
	}
	stop()
	p.has("the end", errb.String(), "signed out on this PC", "confirmed; GitHub no longer accepts it")
	if !hub.Revoked() {
		t.Error("GitHub was not asked to take the sign-in back")
	}
	if strings.Contains(out.String()+errb.String(), couriertest.Token) {
		t.Error("the token is in what Gitbox said")
	}

	// The next day the project is here, and so is the name.
	write(t, page, "<h1>Two</h1>\r\n")
	run := func(ok bool, args ...string) (string, string) {
		t.Helper()
		return p.run(ok, "y\n", append([]string{"git", "octo/StudentWeb"}, args...)...)
	}
	_, e := run(true, "save", "-m", "New title", "--", "Default.aspx")
	if strings.Contains(e, "Sign in to GitHub") {
		t.Errorf("a checkpoint asked for a sign-in: %s", e)
	}
	_, e = run(true, "upload")
	p.has("the upload", e, "WDJB-MJHT", "signed in to GitHub as octo-student", "confirmed; GitHub no longer accepts it")
	if got := git(there, "log", "-1", "--format=%an <%ae> %s", "main"); got != "Asha Rao <4711+octo-student@users.noreply.github.com> New title" {
		t.Errorf("on GitHub: %s", got)
	}
	git(tim, "pull", "--quiet", there, "main")
	teammate("<h1>Three</h1>\n")
	run(true, "get")
	if b, _ := os.ReadFile(page); string(b) != "<h1>Three</h1>\r\n" {
		t.Errorf("after getting the latest: %q", b)
	}

	out, errb, stop = open()
	stop()
	if strings.Contains(out.String(), "Downloaded") || strings.Contains(errb.String(), "WDJB") {
		t.Errorf("opened again: %s %s", out, errb)
	}

	// Nothing that is left opens anything.
	filepath.WalkDir(p.home, func(name string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if b, err := os.ReadFile(name); err == nil && strings.Contains(string(b), couriertest.Token) {
				t.Errorf("the token is in %s", name)
			}
		}
		return nil
	})
	var rec struct{ Account managed.Account }
	pr, err := findManaged(&Options{}, "octo/StudentWeb", Env{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(pr.Dir(), "project.json"))
	if err != nil || json.Unmarshal(b, &rec) != nil || rec.Account.Login != "octo-student" {
		t.Errorf("the record: %s %v", b, err)
	}
}

// A download that does not come about leaves nothing and says why.
func TestManagedDownloadFails(t *testing.T) {
	p := newPC(t)
	exe, err := managed.FindGit()
	if err != nil {
		t.Fatal(err)
	}
	hub := couriertest.New(t, exe)
	defer func(f func() (*courier.Client, error)) { startCourier = f }(startCourier)
	startCourier = hub.Start
	cfgPath := filepath.Join(p.home, "Roaming", "Gitbox", "config.json")
	write(t, cfgPath, `{"auth":{"client_id":"Iv1.test"}}`)
	hub.Answer(`{"error":"access_denied"}`)
	_, e := p.run(false, "", "octo/StudentWeb")
	p.has("refused", e, "The sign-in was refused on GitHub.", "choose Authorize")
	hub.Answer("")
	_, e = p.run(false, "", "octo/StudentWeb")
	p.has("no such repository", e, "GitHub does not show octo/StudentWeb to Gitbox.", "signed out on this PC")
	hub.Close()
	_, e = p.run(false, "", "octo/StudentWeb")
	p.has("no network", e, "Gitbox cannot reach GitHub.", "Check the internet connection")
	if _, err := os.Stat(filepath.Join(p.home, "ada", "source")); !os.IsNotExist(err) {
		t.Errorf("a folder is left: %v", err)
	}
	if ents, _ := os.ReadDir(p.root); len(ents) != 0 {
		t.Errorf("left: %v", ents)
	}
}

// A student leaves with work that is not uploaded, and goes on with it on
// another PC.
func TestManagedBackup(t *testing.T) {
	l := newLab(t)
	l.teammate("<h1>One</h1>\n")
	backups := func() []string {
		t.Helper()
		return strings.Fields(l.git(l.there, "for-each-ref", "--format=%(refname)", "refs/heads/gitbox/"))
	}
	page := func(p *pc) string {
		return filepath.Join(p.home, "ada", "source", "repos", "StudentWeb", "Default.aspx")
	}

	p := newPC(t)
	p.signsIn()
	_, errb, stop := p.open()
	p.has("before the first backup", errb.String(), "Everyone who can see octo/StudentWeb on GitHub can see it")
	write(t, page(p), "<h1>Half done</h1>\r\n")
	stop()
	p.has("the end", errb.String(), "Your work is backed up on GitHub as it is now, in the branch gitbox/recovery/", "goes on with it, here or on another PC", "signed out on this PC")
	if len(backups()) != 1 || !l.hub.Revoked() {
		t.Errorf("GitHub has %q, the sign-in taken back: %v", backups(), l.hub.Revoked())
	}

	p2 := newPC(t)
	p2.signsIn()
	_, errb, stop = p2.open()
	stop()
	p2.has("nothing done", errb.String(), "GitHub has all your work.")
	out, _ := p2.run(true, "", "git", "octo/StudentWeb", "backups")
	p2.has("the list", out, "1. GitHub has a backup of your work from ", "on main", "bring-back N")
	p2.run(false, "n\n", "git", "octo/StudentWeb", "bring-back", "1")
	if b, _ := os.ReadFile(page(p2)); string(b) != "<h1>One</h1>\r\n" {
		t.Errorf("without a yes the page is %q", b)
	}
	_, e := p2.run(false, "y\n", "git", "octo/StudentWeb", "bring-back", "2")
	p2.has("a wrong number", e, "no backup with that number")
	out, _ = p2.run(true, "y\n", "git", "octo/StudentWeb", "bring-back", "1")
	p2.has("brought back", out, "The work is back, on main.")
	if b, _ := os.ReadFile(page(p2)); string(b) != "<h1>Half done</h1>\r\n" {
		t.Errorf("the page is %q", b)
	}
	if got := backups(); len(got) != 1 {
		t.Errorf("GitHub has %q", got)
	}
	p2.run(true, "y\n", "git", "octo/StudentWeb", "save", "-m", "Done", "--", "Default.aspx")
	p2.run(true, "y\n", "git", "octo/StudentWeb", "upload")
	if got := backups(); len(got) != 0 {
		t.Errorf("after the upload GitHub still has %q", got)
	}

	// Without a sign-in, or without the backup, what stays here is said.
	write(t, page(p2), "<h1>More</h1>\r\n")
	l.hub.Answer(`{"error":"access_denied"}`)
	_, errb, stop = p2.open()
	stop()
	p2.has("nobody signed in", errb.String(), "Not uploaded: 1 file with changes in no checkpoint. GitHub had the work in this folder as it was on ", "; what came later is only on this PC, in ")
	write(t, filepath.Join(p2.home, "Roaming", "Gitbox", "config.json"), `{"auth":{"client_id":"Iv1.test"},"recovery":{"automatic_remote_upload":false}}`)
	_, errb, stop = p2.open()
	stop()
	p2.has("no backup wanted", errb.String(), "NOT on GitHub: 1 file")
	if strings.Contains(errb.String(), "WDJB") || strings.Contains(errb.String(), "Everyone who can see") {
		t.Errorf("a sign-in for a backup that is turned off: %s", errb)
	}
	_, e = p2.run(false, "", "git", "octo/StudentWeb", "backups")
	p2.has("turned off", e, "does not back this project up")
}
