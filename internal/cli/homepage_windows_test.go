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
