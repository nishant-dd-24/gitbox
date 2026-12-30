package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/managed"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

func TestMain(m *testing.M) {
	startCourier = func() (*courier.Client, error) { return nil, errors.New("this test has no GitHub") }
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "__gitop":
			os.Exit(gitop.Main(os.Args[2:]))
		case "__snaplist":
			os.Exit(recovery.ListMain(os.Args[2:]))
		case "__folder":
			os.Exit(folderHelper())
		case "__main":
			placeCutHere()
			os.Exit(Main(os.Args[2:], Env{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}))
		}
	}
	hasPage = func() bool { return false } // no test opens a browser on the desktop
	os.Exit(m.Run())
}

// pc is a PC of its own: an account's folders with nothing in them.
type pc struct {
	*testing.T
	home, root string
}

func newPC(t *testing.T) *pc {
	t.Helper()
	p := &pc{T: t, home: t.TempDir()}
	for v, dir := range map[string]string{"APPDATA": "Roaming", "LOCALAPPDATA": "Local", "USERPROFILE": "ada"} {
		d := filepath.Join(p.home, dir)
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(v, d)
	}
	t.Setenv("GIT_AUTHOR_NAME", "")
	t.Setenv("GIT_AUTHOR_EMAIL", "")
	var err error
	if p.root, err = managed.Root(); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *pc) project(repo, folder string) *managed.Project {
	p.Helper()
	pr, err := managed.Create(context.Background(), p.root, repo, filepath.Join(p.home, "ada", folder), "")
	if err != nil {
		p.Fatal(err)
	}
	return pr
}

// run is `gitbox args...` with stdin typed; it wants the exit status ok.
func (p *pc) run(ok bool, stdin string, args ...string) (stdout, stderr string) {
	p.Helper()
	var out, errb bytes.Buffer
	code := Main(args, Env{Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb})
	if (code == ExitOK) != ok {
		p.Fatalf("gitbox %q: exit %d\nout %s\nerr %s", args, code, out.String(), errb.String())
	}
	return out.String(), errb.String()
}

func (p *pc) has(what, s string, want ...string) {
	p.Helper()
	for _, w := range want {
		if !strings.Contains(s, w) {
			p.Errorf("%s: no %q in %q", what, w, s)
		}
	}
}

func write(t *testing.T, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A project from its first file to a restored copy, by the commands.
func TestManagedCommands(t *testing.T) {
	p := newPC(t)
	out, _ := p.run(true, "", "--list")
	p.has("no project", out, "No projects on this PC yet.")
	pr := p.project("octo/WebShop", "WebShop")
	page := filepath.Join(pr.Folder, "WebShop", "Default.aspx")
	write(t, page, "<h1>One</h1>\r\n")
	write(t, filepath.Join(pr.Folder, "WebShop", "bin", "WebShop.dll"), "MZ")
	write(t, filepath.Join(pr.Folder, ".vs", "WebShop", "v18", ".suo"), "x")

	out, _ = p.run(true, "", "--list")
	p.has("list", out, "octo/WebShop", pr.Folder)
	out, _ = p.run(true, "", "git", "octo/webshop", "status")
	p.has("status", out, "Default.aspx")
	if strings.Contains(out, "WebShop.dll") || strings.Contains(out, ".suo") {
		t.Errorf("the build's files are offered: %s", out)
	}

	// Nobody has said who saves: not an earlier student's name either.
	_, errb := p.run(false, "y\n", "git", "octo/WebShop", "save", "-m", "First page", "--", "WebShop/Default.aspx")
	p.has("no name", errb, "name and email", "takes your name from the GitHub account")
	if strings.Contains(errb, "--global") {
		t.Errorf("a shared PC must not keep a name: %s", errb)
	}
	t.Setenv("GIT_AUTHOR_NAME", "Ada")
	t.Setenv("GIT_AUTHOR_EMAIL", "ada@example.com")
	p.run(true, "y\n", "git", pr.Folder, "save", "-m", "First page", "--", "WebShop/Default.aspx")
	out, _ = p.run(true, "", "git", "octo/WebShop", "log")
	p.has("log", out, "First page")

	// Discard, and the copy made before it.
	write(t, page, "<h1>Two, not saved in a checkpoint</h1>\r\n")
	p.run(true, "y\n", "git", strings.ToUpper(pr.Folder), "discard", "--", "WebShop/Default.aspx")
	if b, _ := os.ReadFile(page); string(b) != "<h1>One</h1>\r\n" {
		t.Fatalf("after discard: %q", b)
	}
	out, _ = p.run(true, "", "recover", "list", "octo/WebShop")
	p.has("copies", out, "octo/WebShop", "session-start", "session-end")
	var id string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "session-start") {
			id = strings.Fields(l)[0]
			break // the newest: discard's session began with it
		}
	}
	// One for each state of the files, not one for each command, and one that
	// belongs to the discard.
	if n := strings.Count(out, "best-effort"); n != 4 || strings.Count(out, "before-git-op") != 1 {
		t.Errorf("%d copies, want 4: %s", n, out)
	}
	out, _ = p.run(true, "", "recover", "show", id)
	p.has("show", out, "octo/WebShop", "Default.aspx")
	out, _ = p.run(true, "", "recover", "diff", id)
	p.has("diff", out, "Default.aspx", "Two, not saved in a checkpoint")
	p.run(true, "", "recover", "restore", id)
	restored := filepath.Join(filepath.Dir(pr.Folder), "WebShop-"+id, "WebShop", "Default.aspx")
	if b, err := os.ReadFile(restored); err != nil || !strings.Contains(string(b), "Two") {
		t.Fatalf("restored: %q %v", b, err)
	}
	p.run(true, "", "recover", "discard", id, "--yes")
	_, errb = p.run(false, "", "recover", "show", id)
	p.has("discarded", errb, "no recovery snapshot")
	out, _ = p.run(true, "", "activity", "octo/WebShop")
	p.has("activity", out, "checkpoint", "Discarded changes", "Restored recovery snapshot "+id)

	// The way to GitHub does not start.
	_, errb = p.run(false, "y\n", "git", "octo/WebShop", "upload")
	p.has("upload", errb, "Nothing was uploaded, and your files are as they were.", "this test has no GitHub")

	// Another student's copy: the folder tells them apart.
	other := p.project("octo/WebShop", "WebShop2")
	_, errb = p.run(false, "", "git", "octo/WebShop", "status")
	p.has("twice", errb, "2 times", pr.Folder, other.Folder)
	p.run(true, "", "git", other.Folder, "status")

	// The folder is gone, its copies are not.
	if err := os.RemoveAll(pr.Folder); err != nil {
		t.Fatal(err)
	}
	_, errb = p.run(false, "", "git", pr.Folder, "status")
	p.has("gone", errb, "gitbox recover list octo/WebShop")
	out, _ = p.run(true, "", "--list")
	p.has("list", out, "the folder is gone")
	out, _ = p.run(true, "", "recover", "list", pr.Folder)
	p.has("copies of a folder that is gone", out, "session-end")
}

type syncOut struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncOut) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncOut) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// untilLimit is longer than a sign-out or an end may take, with its backup: a busy
// CI runner needs much of that. It only ends a test that hangs.
const untilLimit = awayBackup + signOutLimit + 15*time.Second

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(untilLimit); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not within %v: %s", untilLimit, what)
		}
	}
}

var launchRE, addrRE = regexp.MustCompile(`(?m)^  (.+\.html)\r?$`), regexp.MustCompile(`(http://127\.0\.0\.1:\d+)/`)

// hasAddress is whether out, what Gitbox printed, has all that browse needs:
// the address and the file come one after the other.
func hasAddress(out *syncOut) bool {
	said := out.String()
	return launchRE.MatchString(said) && addrRE.MatchString(said)
}

// browser is what a browser with the page open can ask for.
type browser struct {
	*testing.T
	addr   string
	cookie *http.Cookie
}

// browse opens the page that said, what Gitbox printed, names.
func browse(t *testing.T, said string) *browser {
	t.Helper()
	launch, err := os.ReadFile(launchRE.FindStringSubmatch(said)[1])
	if err != nil {
		t.Fatal(err)
	}
	b := &browser{T: t, addr: addrRE.FindStringSubmatch(said)[1]}
	tok := regexp.MustCompile(`name="t" value="([0-9a-f]{64})"`).FindSubmatch(launch)
	req, _ := http.NewRequest("POST", b.addr+"/auth", strings.NewReader(url.Values{"t": {string(tok[1])}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "null")
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil || res.StatusCode != 200 || len(res.Cookies()) != 1 {
		t.Fatalf("sign-in: %v %v", res, err)
	}
	res.Body.Close()
	b.cookie = res.Cookies()[0]
	return b
}

func (b *browser) get(path string) *http.Response {
	b.Helper()
	r, _ := http.NewRequest("GET", b.addr+path, nil)
	return b.ask(r)
}

func (b *browser) ask(r *http.Request) *http.Response {
	b.Helper()
	r.AddCookie(b.cookie)
	a, err := http.DefaultTransport.RoundTrip(r)
	if err != nil || a.StatusCode != 200 {
		b.Fatalf("%s: %v %v", r.URL.Path, a, err)
	}
	return a
}

// read puts the answer to a question into v.
func (b *browser) read(path string, v any) {
	b.Helper()
	a := b.get(path)
	defer a.Body.Close()
	if err := json.NewDecoder(a.Body).Decode(v); err != nil {
		b.Fatalf("%s: %v", path, err)
	}
}

// post does what a button does.
func (b *browser) post(path string) { b.Helper(); b.send(path, "{}", &struct{}{}) }

// send is post with a body, and puts the answer into v.
func (b *browser) send(path, body string, v any) {
	b.Helper()
	var s struct{ CSRF string }
	b.read("/api/session", &s)
	r, _ := http.NewRequest("POST", b.addr+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", b.addr)
	r.Header.Set("X-Gitbox-CSRF", s.CSRF)
	a := b.ask(r)
	defer a.Body.Close()
	if err := json.NewDecoder(a.Body).Decode(v); err != nil {
		b.Fatalf("%s: %v", path, err)
	}
}

// backup is what the page says of the backup.
func (b *browser) backup() string {
	b.Helper()
	var s struct{ Backup struct{ Words []string } }
	b.read("/api/state", &s)
	return strings.Join(s.Backup.Words, " ")
}

// The web page on a project: it is the project's only session, tells the
// page what mode this is and when another program changes a file, copies
// by the clock, and makes a last copy when it ends.
func TestManagedWeb(t *testing.T) {
	p := newPC(t)
	pr := p.project("octo/WebShop", "WebShop")
	page := filepath.Join(pr.Folder, "Default.aspx")
	write(t, page, "one")
	cfgPath := filepath.Join(p.home, "config.json")
	write(t, cfgPath, "{}")
	opts, err := Parse([]string{"ui", "octo/WebShop", "--web", "--no-open", "--config", cfgPath})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(opts)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Recovery.SnapshotInterval = "1s" // less than a file may say
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out, errb := &syncOut{}, &syncOut{}
	done := make(chan int, 1)
	go func() {
		done <- runManagedUI(ctx, opts, cfg, Env{Stdin: strings.NewReader(""), Stdout: out, Stderr: errb})
	}()
	until(t, "an address", func() bool {
		if len(done) > 0 {
			t.Fatalf("it stopped: %s %s", out, errb)
		}
		return hasAddress(out)
	})
	_, e := p.run(false, "", "git", "octo/WebShop", "status")
	p.has("a second session", e, "open in another Gitbox window")

	get := browse(t, out.String()).get
	var st struct {
		Repo, Sandbox, Edit string
		Blocked             []string
		Trusted             struct {
			Path, Name string
			Managed    bool
			Facts      []string
		}
	}
	a := get("/api/state")
	json.NewDecoder(a.Body).Decode(&st)
	a.Body.Close()
	if st.Repo != "octo/WebShop" || st.Trusted.Path != pr.Folder || !st.Trusted.Managed || st.Trusted.Name != "Managed Mode" ||
		len(st.Trusted.Facts) != 4 || len(st.Blocked) != 0 || st.Edit != "" {
		t.Fatalf("state: %+v", st)
	}
	ev := get("/api/events")
	told := make(chan time.Time, 64)
	go func() {
		for sc := bufio.NewScanner(ev.Body); sc.Scan(); {
			if sc.Text() == "event: changed" {
				told <- time.Now()
			}
		}
	}()
	time.Sleep(100 * time.Millisecond)
	wrote := time.Now()
	write(t, page, "two")
	until(t, "the page hears of a change", func() bool {
		select {
		case at := <-told:
			return at.After(wrote)
		default:
			return false
		}
	})
	ev.Body.Close()
	store, err := recovery.Open(pr.Dir(), managed.StoreKey)
	if err != nil {
		t.Fatal(err)
	}
	reasons := func() string {
		all, err := store.List()
		if err != nil {
			t.Fatal(err)
		}
		var s []string
		for _, i := range all {
			if i.Status == recovery.StatusOK { // not one being written
				s = append(s, i.Manifest.Reason)
			}
		}
		return strings.Join(s, " ")
	}
	until(t, "a copy by the clock", func() bool { return strings.Contains(reasons(), recovery.ReasonPeriodic) })

	write(t, page, "three")
	cancel()
	select {
	case code := <-done:
		if code != ExitOK {
			t.Errorf("exit %d: %s %s", code, out, errb)
		}
	case <-time.After(untilLimit):
		t.Fatal("it did not stop")
	}
	last, err := store.List()
	if err != nil || len(last) == 0 {
		t.Fatal(err)
	}
	b, _, err := store.ReadBlob(&last[len(last)-1].Manifest.Files[0], 100)
	if err != nil || string(b) != "three" {
		t.Errorf("the last copy has %q %v (%s)", b, err, reasons())
	}
	if cut, err := pr.Interrupted(); err != nil || len(cut) != 0 {
		t.Errorf("a clean end left journals: %v %v", cut, err)
	}
	p.run(true, "", "git", "octo/WebShop", "status")
}

// A Gitbox that is killed, as by a crash: the next one says so, keeps
// what was there, and works.
func TestManagedAfterACrash(t *testing.T) {
	p := newPC(t)
	pr := p.project("octo/WebShop", "WebShop")
	page := filepath.Join(pr.Folder, "Default.aspx")
	write(t, page, "one")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(self, "__main", "ui", "octo/WebShop", "--web", "--no-open")
	out := &syncOut{}
	c.Stdout, c.Stderr = out, out
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	until(t, "the other Gitbox runs", func() bool { return strings.Contains(out.String(), "Leave this window open") })
	write(t, page, "two")
	write(t, filepath.Join(pr.GitDir(), "index.lock"), "") // a Git that was cut off
	c.Process.Kill()
	c.Wait()
	o, _ := p.run(true, "", "recover", "list", "octo/WebShop")
	p.has("list", o, "was cut off")
	o, e := p.run(true, "", "git", "octo/WebShop", "status")
	p.has("the next session", e, "was cut off", "Recovery copy", "lock files it left are removed")
	p.has("status", o, "Default.aspx")
	if _, e = p.run(true, "", "git", "octo/WebShop", "status"); strings.Contains(e, "cut off") {
		t.Errorf("said twice: %s", e)
	}
	o, _ = p.run(true, "", "recover", "list", "octo/WebShop")
	p.has("list", o, "interrupted")
	run := filepath.Join(p.home, "Local", "Gitbox", "run")
	if left, err := os.ReadDir(run); err != nil || len(left) == 0 {
		t.Fatalf("the killed page's folder is where? %v %v", left, err)
	}
}

// The page tells the student of a crash once: the session after it goes on
// in the same folder.
func TestManagedPageAfterACrash(t *testing.T) {
	p := newPC(t)
	pr := p.project("octo/StudentWeb", "StudentWeb")
	write(t, filepath.Join(pr.Folder, "Default.aspx"), "one")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(self, "__main", "ui", "octo/StudentWeb", "--web", "--no-open")
	out := &syncOut{}
	c.Stdout, c.Stderr = out, out
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	until(t, "the other Gitbox runs", func() bool { return strings.Contains(out.String(), "Leave this window open") })
	write(t, filepath.Join(pr.Folder, "Default.aspx"), "two")
	c.Process.Kill()
	c.Wait()
	for i, want := range []int{1, 0} {
		out, _, stop := p.open()
		var r struct {
			Outstanding int
			Snapshots   []struct{ Why string }
		}
		browse(t, out.String()).read("/api/recovery", &r)
		stop()
		old := 0
		for _, s := range r.Snapshots {
			if s.Why == "taken after a session was cut off" {
				old++
			}
		}
		if r.Outstanding != want || old != 1-want {
			t.Errorf("session %d after the crash: %+v", i+1, r)
		}
	}
}

// tellWindow sends a message to the hidden window of process pid, as
// Windows does, and waits until it is dealt with.
func tellWindow(pid int, message, wParam uintptr) bool {
	user32 := syscall.NewLazyDLL("user32.dll")
	class, _ := syscall.UTF16PtrFromString(winsys.EventWindow)
	for hwnd := uintptr(0); ; {
		hwnd, _, _ = user32.NewProc("FindWindowExW").Call(0, hwnd, uintptr(unsafe.Pointer(class)), 0)
		if hwnd == 0 {
			return false
		}
		var owner uint32
		user32.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&owner)))
		if owner == uint32(pid) {
			user32.NewProc("SendMessageW").Call(hwnd, message, wParam, 0)
			return true
		}
	}
}

// Windows shuts down, or a program asks Gitbox to close, while the page
// is open: the session ends as by Ctrl-C, with its last copy.
func TestManagedAskedToClose(t *testing.T) {
	for name, message := range map[string]uintptr{"shutdown": wmEndSession, "close": wmClose} {
		t.Run(name, func(t *testing.T) { askedToClose(t, message) })
	}
}

const wmClose, wmEndSession = 0x10, 0x16

func askedToClose(t *testing.T, message uintptr) {
	p := newPC(t)
	pr := p.project("octo/WebShop", "WebShop")
	page := filepath.Join(pr.Folder, "Default.aspx")
	write(t, page, "one")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(self, "__main", "ui", "octo/WebShop", "--web", "--no-open")
	out := &syncOut{}
	c.Stdout, c.Stderr = out, out
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	until(t, "the other Gitbox runs", func() bool { return strings.Contains(out.String(), "Leave this window open") })
	write(t, page, "two")
	if !tellWindow(c.Process.Pid, message, 1) {
		c.Process.Kill()
		c.Wait()
		t.Fatal("it has no window that hears of a shutdown")
	}
	// Windows may end the process now, so everything is done by now.
	run := filepath.Join(p.home, "Local", "Gitbox", "run")
	if message == wmEndSession {
		c.Process.Kill()
		if left, err := os.ReadDir(run); err != nil || len(left) != 0 {
			t.Errorf("at the shutdown the page's folder is still there: %v %v", left, err)
		}
		c.Wait()
		o, _ := p.run(true, "", "recover", "list", "octo/WebShop")
		p.has("copies", o, "session-end")
		if strings.Contains(o, "cut off") {
			t.Errorf("the shutdown looks like a crash: %s", o)
		}
		return
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("it ended with %v: %s", err, out)
		}
	case <-time.After(untilLimit):
		c.Process.Kill()
		t.Fatalf("it runs on: %s", out)
	}
	p.has("the end", out.String(), "The page is closed.")
	o, _ := p.run(true, "", "recover", "list", "octo/WebShop")
	p.has("copies", o, "session-end")
	if strings.Contains(o, "cut off") {
		t.Errorf("a clean end looks like a crash: %s", o)
	}
	if left, err := os.ReadDir(run); err != nil || len(left) != 0 {
		t.Errorf("the page's folder is still there: %v %v", left, err)
	}
}

func TestQuoteArg(t *testing.T) {
	for in, want := range map[string]string{
		`C:\src\WebShop`: `C:\src\WebShop`, `C:\My Work\Shop`: `"C:\My Work\Shop"`, `C:\a&b`: `"C:\a&b"`, `C:\$home`: `'C:\$home'`, "C:\\it's $5": "'C:\\it''s $5'",
	} {
		if got := quoteArg(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
