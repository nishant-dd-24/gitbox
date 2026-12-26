package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/managed"
)

// homeRun is Gitbox from the Start menu while it runs.
type homeRun struct {
	*pc
	b         *browser
	out, errb *syncOut
	cancel    func()
	done      chan int
	told      atomic.Bool // the page said it all
}

// home starts Gitbox without a project, and opens its page.
func (p *pc) startHome(args ...string) *homeRun {
	p.Helper()
	opts, err := Parse(args)
	if err != nil {
		p.Fatal(err)
	}
	cfg, err := loadConfig(opts)
	if err != nil {
		p.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.Cleanup(cancel)
	r := &homeRun{pc: p, out: &syncOut{}, errb: &syncOut{}, cancel: cancel, done: make(chan int, 1)}
	go func() {
		r.done <- runManagedHome(ctx, opts, cfg, Env{Stdin: strings.NewReader(""), Stdout: r.out, Stderr: r.errb, told: &r.told})
	}()
	return r
}

func (r *homeRun) open() *homeRun {
	r.Helper()
	until(r.T, "Home's address", func() bool {
		if len(r.done) > 0 {
			r.Fatalf("it stopped: %s %s", r.out, r.errb)
		}
		return launchRE.MatchString(r.out.String()) && addrRE.MatchString(r.out.String())
	})
	r.b = browse(r.T, r.out.String())
	return r
}

type homeSaid struct {
	Home *struct {
		Rows []struct {
			ID, Name, Where, Words, State, Act string
			Main                               bool
		}
		Reading bool
		Doing   *struct {
			Said  string
			Bytes int64
		}
		Problem *struct{ What, Safe, Next, Details string }
		Told    string
	}
	Repo string
}

func (r *homeRun) said() (s homeSaid) {
	r.Helper()
	r.b.read("/api/state", &s)
	return s
}

// is waits until Home says it.
func (r *homeRun) is(what string, f func(homeSaid) bool) (s homeSaid) {
	r.Helper()
	defer func() {
		if r.Failed() {
			b, _ := json.Marshal(s)
			r.Logf("%s; %s %s", b, r.out, r.errb)
		}
	}()
	until(r.T, what, func() bool { s = r.said(); return f(s) })
	return s
}

func (r *homeRun) end(ok bool) {
	r.Helper()
	select {
	case code := <-r.done:
		if (code == ExitOK) != ok {
			r.Errorf("exit %d: %s %s", code, r.out, r.errb)
		}
	case <-time.After(20 * time.Second):
		r.Fatalf("it did not stop: %s %s", r.out, r.errb)
	}
}

// Gitbox from the Start menu on a page: it reads what is here, opens what is
// chosen at the same address, and ends with it.
func TestManagedHomePage(t *testing.T) {
	p := newPC(t)
	shop, old := p.project("octo/WebShop", "WebShop"), p.project("octo/Old", "Old")
	write(t, filepath.Join(shop.Folder, "a.txt"), "x")
	if err := os.RemoveAll(old.Folder); err != nil {
		t.Fatal(err)
	}
	r := p.startHome("--no-open").open()
	s := r.is("the projects", func(s homeSaid) bool { return s.Home != nil && !s.Home.Reading && len(s.Home.Rows) == 2 })
	if s.Home.Rows[0].ID != shop.ID { // both were made in the same second
		s.Home.Rows[0], s.Home.Rows[1] = s.Home.Rows[1], s.Home.Rows[0]
	}
	if a, b := s.Home.Rows[0], s.Home.Rows[1]; a.Words != "Only on this PC: 1 file with changes in no checkpoint. There is no backup on GitHub." || a.State != "ready" || a.Main || a.Where != "" ||
		b.State != "gone" || b.Act != "Get it again" {
		t.Errorf("the rows: %+v", s.Home.Rows)
	}
	var none struct{}
	r.b.send("/api/home/open", fmt.Sprintf(`{"id":%q}`, shop.ID), &none)
	s = r.is("the project's page", func(s homeSaid) bool { return s.Home == nil })
	if s.Repo != "octo/WebShop" {
		t.Errorf("the page is of %q", s.Repo)
	}
	// The session is a whole one: it holds the project, and copies it.
	if _, e := p.run(false, "", "git", "octo/WebShop", "status"); !strings.Contains(e, "open in another Gitbox window") {
		t.Errorf("the project is not held: %s", e)
	}
	r.b.post("/api/end")
	r.b.send("/api/end", `{"confirm":true}`, &map[string]any{})
	r.end(true)
	if !r.told.Load() {
		t.Error("the window waits for Enter, although the page has said it all")
	}
	p.run(true, "", "git", "octo/WebShop", "status")
	if cut, err := shop.Interrupted(); err != nil || len(cut) != 0 {
		t.Errorf("a clean end left journals: %v %v", cut, err)
	}
	// Closed without a project.
	r = p.startHome("--no-open").open()
	r.b.send("/api/end", `{"confirm":true}`, &map[string]any{})
	r.end(true)
}

// A download chosen on Home: refused, stopped half-way, and done.
func TestManagedHomeDownload(t *testing.T) {
	p := newPC(t)
	l := newLab(t)
	l.hub.Private(true)
	l.teammate("<h1>One</h1>\n")
	p.signsIn()
	r := p.startHome("--no-open").open()
	var none struct{}
	get := func(repo string) {
		t.Helper()
		r.b.send("/api/home/get", `{"address":"https://github.com/`+repo+`/tree/main"}`, &none)
	}
	get("octo/Nothing")
	s := r.is("why it did not come", func(s homeSaid) bool { return s.Home.Problem != nil })
	if s.Home.Problem.What != "GitHub does not show octo/Nothing to Gitbox." || s.Home.Doing != nil {
		t.Errorf("the problem: %+v", s.Home.Problem)
	}
	folder := filepath.Join(p.home, "ada", "source")
	started, release := make(chan bool, 8), make(chan bool)
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	defer free()
	l.hub.Before(func(req *http.Request) {
		started <- true
		if req.Method == "POST" {
			<-release // a slow line
		}
	})
	get("octo/StudentWeb")
	<-started
	<-started
	r.b.post("/api/home/stop")
	at := time.Now()
	s = r.is("that it stopped", func(s homeSaid) bool { return s.Home.Doing == nil })
	if took := time.Since(at); took > 2*time.Second {
		t.Errorf("stopping took %v", took)
	}
	if s.Home.Told != "Stopped. Nothing was downloaded, and no folder is left behind." || s.Home.Problem != nil {
		t.Errorf("stopped: %+v", s.Home)
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Errorf("a folder is left: %v", err)
	}
	if ents, _ := os.ReadDir(p.root); len(ents) != 0 {
		t.Errorf("left: %v", ents)
	}
	l.hub.Before(nil)
	free()
	get("octo/StudentWeb")
	r.is("the project's page", func(s homeSaid) bool { return s.Home == nil && s.Repo == "octo/StudentWeb" })
	if b, err := os.ReadFile(filepath.Join(folder, "repos", "StudentWeb", "Default.aspx")); err != nil || string(b) != "<h1>One</h1>\r\n" {
		t.Errorf("the page is %q %v", b, err)
	}
	r.cancel()
	r.end(true)
	if r.told.Load() {
		t.Error("ended in the window, and the window closes with the last words")
	}
	if !l.hub.Revoked() {
		t.Error("the sign-in is still good")
	}
}

// Signing in before a project is chosen (S-02, S-03): one sign-in, the
// account's projects, and then it is good for the chosen one only.
func TestManagedHomeSignIn(t *testing.T) {
	type said struct {
		Home *struct {
			Account, Told, ReposWhy string
			Repos                   []struct{ Name string }
			Listing                 bool
			Problem                 *struct{ What, Ask string }
			Doing                   *struct{ Said string }
		}
		Repo   string
		SignIn *struct{ Code, Why string }
		Backup struct{ Account string }
	}
	var none struct{}
	begin := func(t *testing.T, config string) (*lab, *pc, *homeRun, func(string, func(said) bool) said) {
		p, l := newPC(t), newLab(t)
		l.hub.Private(true)
		l.teammate("<h1>One</h1>\n")
		l.hub.Reaches("octo/StudentWeb", "octo/WebShop")
		write(t, filepath.Join(p.home, "Roaming", "Gitbox", "config.json"), config)
		p.project("octo/WebShop", "WebShop")
		r := p.startHome("--no-open").open()
		return l, p, r, func(what string, f func(said) bool) (s said) {
			t.Helper()
			defer func() {
				if t.Failed() {
					b, _ := json.Marshal(s)
					t.Logf("%s: %s %s %s", what, b, r.out, r.errb)
				}
			}()
			until(t, what, func() bool { s = said{}; r.b.read("/api/state", &s); return f(s) })
			return s
		}
	}
	signsIn := `{"auth":{"client_id":"Iv1.test"}}`
	listed := func(s said) bool {
		return s.Home != nil && s.Home.Account == "octo-student" && !s.Home.Listing && len(s.Home.Repos) == 1
	}
	git := func(l *lab, but string) (other []string) {
		for _, r := range l.hub.Requests() {
			if strings.Contains(r, ".git/") && !strings.Contains(r, "/"+but+".git/") {
				other = append(other, r)
			}
		}
		return other
	}

	t.Run("choose", func(t *testing.T) {
		l, p, r, is := begin(t, signsIn)
		r.b.post("/api/backup/signin")
		s := is("the projects to choose from", listed)
		if s.Home.Repos[0].Name != "octo/StudentWeb" || s.Home.ReposWhy != "" {
			t.Errorf("the projects: %+v", s.Home)
		}
		if g := git(l, "nothing"); len(g) != 0 {
			t.Errorf("before a project is chosen Git asked for %q", g)
		}
		// A mistake costs no second sign-in.
		r.b.send("/api/home/get", `{"address":"octo/Nothing"}`, &none)
		s = is("why it did not come", func(s said) bool { return s.Home.Problem != nil && s.Home.Doing == nil })
		if s.Home.Problem.What != "GitHub does not show octo/Nothing to Gitbox." || !strings.Contains(s.Home.Problem.Ask, "my account, octo-student") || s.Home.Account != "octo-student" {
			t.Errorf("the mistake: %+v", s.Home)
		}
		r.b.send("/api/home/get", `{"address":"octo/StudentWeb"}`, &none)
		is("the project's page", func(s said) bool { return s.Home == nil && s.Repo == "octo/StudentWeb" })
		until(t, "the backup of who is signed in", func() bool { return !strings.Contains(r.b.backup(), "obody is signed in") })
		if n := l.hub.SignIns(); n != 1 {
			t.Errorf("%d sign-ins", n)
		}
		if g := git(l, "octo/StudentWeb"); len(g) != 0 {
			t.Errorf("Git asked for %q", g)
		}
		r.cancel()
		r.end(true)
		if !l.hub.Revoked() {
			t.Error("the sign-in outlives the session")
		}
		p.has("the end", r.errb.String(), "signed out on this PC")
	})

	t.Run("one that is here", func(t *testing.T) {
		l, p, r, is := begin(t, signsIn)
		r.b.post("/api/backup/signin")
		is("the projects to choose from", listed)
		all, _, err := managed.List(p.root)
		if err != nil || len(all) != 1 {
			t.Fatal(all, err)
		}
		r.b.send("/api/home/open", fmt.Sprintf(`{"id":%q}`, all[0].ID), &none)
		is("the project's page, signed in", func(s said) bool { return s.Repo == "octo/WebShop" && s.Backup.Account == "octo-student" })
		if n := l.hub.SignIns(); n != 1 {
			t.Errorf("%d sign-ins", n)
		}
		r.cancel()
		r.end(true)
		if !l.hub.Revoked() {
			t.Error("the sign-in outlives the session")
		}
	})

	t.Run("another one after a stop", func(t *testing.T) {
		l, p, r, is := begin(t, signsIn)
		r.b.post("/api/backup/signin")
		is("the projects to choose from", listed)
		started, release := make(chan bool, 8), make(chan bool)
		var once sync.Once
		free := func() { once.Do(func() { close(release) }) }
		defer free()
		l.hub.Before(func(req *http.Request) { started <- true; <-release })
		r.b.send("/api/home/get", `{"address":"octo/StudentWeb"}`, &none)
		<-started
		r.b.post("/api/home/stop")
		s := is("that it stopped", func(s said) bool { return s.Home.Doing == nil })
		if s.Home.Account != "octo-student" || l.hub.Revoked() {
			t.Errorf("stopping signed out: %+v", s.Home)
		}
		l.hub.Before(nil)
		free()
		l.hub.Serve("octo/Other", l.there)
		l.hub.Answer(`{"error":"authorization_pending"}`)
		r.b.send("/api/home/get", `{"address":"octo/Other"}`, &none)
		s = is("the second code", func(s said) bool { return s.SignIn != nil })
		if s.SignIn.Why != "Your sign-in was for octo/StudentWeb only. Gitbox asks for a new one for each project." || !l.hub.Revoked() {
			t.Errorf("why again: %+v", s.SignIn)
		}
		l.hub.Answer("")
		is("the other project's page", func(s said) bool { return s.Home == nil && s.Repo == "octo/Other" })
		if _, err := os.Stat(filepath.Join(p.home, "ada", "source", "repos", "Other", "Default.aspx")); err != nil {
			t.Error(err)
		}
		r.cancel()
		r.end(true)
	})

	t.Run("nobody chooses", func(t *testing.T) {
		const session, power, lock, suspend = 0x2B1, 0x218, 7, 4
		l, p, r, is := begin(t, signsIn)
		for name, do := range map[string]func(){
			"because Windows was locked":     func() { tells(t, session, lock) },
			"because the PC went to sleep":   func() { tells(t, power, suspend) },
			"Gitbox signed out of GitHub at": func() { r.b.post("/api/backup/signout") },
		} {
			r.b.post("/api/backup/signin")
			is("the projects to choose from", listed)
			do()
			s := is("that it signed out", func(s said) bool { return s.Home.Account == "" })
			if !strings.Contains(s.Home.Told, name) || len(s.Home.Repos) != 0 || !l.hub.Revoked() {
				t.Errorf("%s: %+v, revoked %v", name, s.Home, l.hub.Revoked())
			}
		}
		// A code that waits for somebody who has left.
		l.hub.Answer(`{"error":"authorization_pending"}`)
		r.b.post("/api/backup/signin")
		is("the code", func(s said) bool { return s.SignIn != nil })
		tells(t, session, lock)
		is("no code any more", func(s said) bool { return s.SignIn == nil && s.Home.Problem == nil })
		l.hub.Answer("")
		r.b.post("/api/backup/signin")
		is("the projects to choose from", listed)
		r.cancel()
		r.end(true)
		if !l.hub.Revoked() {
			t.Error("the sign-in outlives Gitbox")
		}
		p.has("the end", r.errb.String(), "signed out on this PC")
		if g := git(l, "nothing"); len(g) != 0 {
			t.Errorf("without a project Git asked for %q", g)
		}
	})

	t.Run("nobody is there", func(t *testing.T) {
		var clock atomic.Int64
		real1, real2, real3, real4 := sinceInput, uptime, idleLook, hasPeople
		defer func() { sinceInput, uptime, idleLook, hasPeople = real1, real2, real3, real4 }()
		clock.Store(int64(time.Hour))
		uptime = func() time.Duration { return time.Duration(clock.Load()) }
		sinceInput = func() (time.Duration, error) { return time.Duration(clock.Load()) - time.Hour, nil }
		idleLook, hasPeople = 20*time.Millisecond, func() bool { return true }
		l, _, r, is := begin(t, `{"auth":{"client_id":"Iv1.test","idle_sign_out":"1m"}}`)
		r.b.post("/api/backup/signin")
		is("the projects to choose from", listed)
		time.Sleep(5 * idleLook)
		clock.Add(int64(40 * time.Second))
		time.Sleep(5 * idleLook)
		if l.hub.Revoked() {
			t.Error("signed out too early")
		}
		clock.Add(int64(40 * time.Second))
		until(t, "the sign-out", l.hub.Revoked)
		r.cancel()
		r.end(true)
	})

	t.Run("signed out elsewhere", func(t *testing.T) {
		l, _, r, is := begin(t, signsIn)
		r.b.post("/api/backup/signin")
		is("the projects to choose from", listed)
		l.hub.EndSignIn()
		r.b.post("/api/home/refresh")
		s := is("that it is over", func(s said) bool { return s.Home.Account == "" })
		if !strings.Contains(s.Home.Told, "You were signed out of GitHub") {
			t.Errorf("why: %+v", s.Home)
		}
		r.cancel()
		r.end(true)
	})
}

// The tab was closed: a second start brings the page back and ends.
func TestManagedOpenAgain(t *testing.T) {
	p := newPC(t)
	shop := p.project("octo/WebShop", "WebShop")
	var mu sync.Mutex
	var opened []string
	broken := false
	was, wasPage, wasWindow := openBrowser, hasPage, openWindow
	openWindow = nil
	openBrowser = func(_ context.Context, path string) error {
		mu.Lock()
		defer mu.Unlock()
		if broken {
			return errors.New("no browser")
		}
		opened = append(opened, path)
		return nil
	}
	hasPage = func() bool { return true }
	defer func() { openBrowser, hasPage, openWindow = was, wasPage, wasWindow }()
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(opened) }
	page := func(i int) *browser { // the i-th page that opened, signed in to
		t.Helper()
		until(t, "a page", func() bool { return count() > i })
		mu.Lock()
		file := opened[i]
		mu.Unlock()
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		addr := strings.TrimSuffix(strings.SplitN(strings.SplitN(string(b), `action="`, 2)[1], `"`, 2)[0], "/auth")
		return browse(t, "is at "+addr+"/ (on this PC only).\nOpen this file in one:\n  "+file+"\n")
	}

	one := p.startHome()
	page(0)
	two := p.startHome() // Home is there already
	two.end(true)
	p.has("the second start", two.out.String(), "Gitbox is open already; its page is shown again.")
	if !two.told.Load() {
		t.Error("the second start keeps its window, although the page is there")
	}
	one.b = page(1)
	time.Sleep(3 * time.Second) // so soon it opens no other window
	one.b.send("/api/home/open", fmt.Sprintf(`{"id":%q}`, shop.ID), &struct{}{})
	one.is("the project's page", func(s homeSaid) bool { return s.Home == nil })
	one.b.send("/api/draft", `{"text":"half a sentence"}`, &struct{}{})

	three := p.startHome() // the project is open, so Home offers it
	three.b = page(2)
	s := three.is("the open project", func(s homeSaid) bool { return !s.Home.Reading && s.Home.Rows[0].State == "open" })
	if !s.Home.Rows[0].Main || s.Home.Rows[0].Act != "Show it" {
		t.Errorf("the open project: %+v", s.Home.Rows[0])
	}
	var shown struct{ Shown string }
	three.b.send("/api/home/show", fmt.Sprintf(`{"id":%q}`, shop.ID), &shown)
	three.end(true)
	one.b = page(3)
	var st struct{ Repo, Draft string }
	one.b.read("/api/state", &st)
	if shown.Shown != "WebShop" || st.Repo != "octo/WebShop" || st.Draft != "half a sentence" {
		t.Errorf("shown again: %+v %+v", shown, st)
	}

	// A shortcut that names the project does the same.
	time.Sleep(3 * time.Second)
	out, _ := p.run(true, "", "octo/WebShop")
	p.has("the shortcut", out, "octo/WebShop is open already; its page is shown again.")
	if count() != 5 {
		t.Errorf("%d windows", count())
	}

	// One that opens no browser, one that hangs and one that is gone.
	base, _ := pageBase(Env{Stdout: one.out, Stderr: one.errb})
	time.Sleep(3 * time.Second)
	mu.Lock()
	broken = true
	mu.Unlock()
	if err := showPage(context.Background(), base, shop.ID); err == nil {
		t.Error("no browser opened, and nobody hears of it")
	}
	one.cancel()
	one.end(true)
	if err := showPage(context.Background(), base, shop.ID); !errors.Is(err, errNoPage) {
		t.Errorf("a Gitbox that has ended: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	pageAnswers = 200 * time.Millisecond
	defer func() { pageAnswers = 5 * time.Second }()
	if err := askForPage(context.Background(), ln.Addr().(*net.TCPAddr).Port); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a Gitbox that hangs: %v", err)
	}
	if _, err := managed.Find(p.root, `..\..\x`); err == nil {
		t.Error("an ID that leaves the folder")
	}
}

// `gitbox ui --web` without a project is Home too, as `gitbox` alone.
func TestHomeCommands(t *testing.T) {
	for _, args := range [][]string{nil, {"--no-open"}, {"ui", "--web"}, {"ui", "--web", "--ui-port", "8795", "--no-open"}} {
		if o, err := Parse(args); err != nil || o.Repo != "" || o.TrustedPath != "" || o.Command != CmdRun && o.Command != CmdUI {
			t.Errorf("%q: %+v %v", args, o, err)
		}
	}
	if _, err := Parse([]string{"ui"}); err == nil {
		t.Error("the terminal interface needs a project")
	}
}
