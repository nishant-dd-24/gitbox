package cli

import (
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/courier/couriertest"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

const (
	mine    = "octo-student/StudentWeb"
	pending = `{"error":"authorization_pending"}`
)

// placer is a student at Home's page with a folder for GitHub.
type placer struct {
	*pc
	l       *lab
	b       *browser
	dir     string
	was     map[string]string
	visited []string
	run     *homeRun // nil when Home is in another process
}

type placerSaid struct {
	Home *struct {
		Rows    []struct{ Repo, State string }
		Reading bool
		Account string
		Placing *struct {
			Stage, Name, Into, Why string
			Folder                 *struct{ Folder string }
			Waiting                bool
		}
		Doing   *struct{ What, Said string }
		Problem *struct{ What, Safe, Next string }
		Told    string
	}
	SignIn  *struct{ Code, Why string }
	Repo    string
	Arrived *struct {
		Uploaded          bool
		Name, Folder, Old string
		LeftOut           []string
		Problem           *struct{ What, Safe, Next string }
	}
}

func newPlacer(t *testing.T) *placer {
	t.Helper()
	p := &placer{pc: newPC(t), l: newLab(t)}
	p.l.hub.Private(true)
	p.l.hub.Serve(mine, p.l.there)
	write(t, filepath.Join(p.home, "Roaming", "Gitbox", "config.json"), `{"auth":{"client_id":"Iv1.test","app":"gitbox-test"}}`)
	p.dir = p.folder()
	p.was = filesOf(t, p.dir)
	pick, open, desk := pickFolder, openAddress, canPick
	t.Cleanup(func() { pickFolder, openAddress, canPick = pick, open, desk })
	canPick = func() bool { return true }
	pickFolder = func(context.Context) (string, error) { return p.dir, nil }
	openAddress = func(a string) error { p.visited = append(p.visited, a); return nil }
	return p
}

func (p *placer) start() *placer {
	p.Helper()
	p.run = p.startHome("--no-open").open()
	p.b = p.run.b
	return p
}

func (p *placer) is(what string, f func(placerSaid) bool) (s placerSaid) {
	p.Helper()
	defer func() {
		if p.Failed() {
			b, _ := json.Marshal(s)
			p.Logf("%s", b)
			if p.run != nil {
				p.Logf("%s %s", p.run.out, p.run.errb)
			}
		}
	}()
	until(p.T, what, func() bool {
		s = placerSaid{}
		p.b.read("/api/state", &s)
		return f(s)
	})
	return s
}

func (p *placer) at(stage string) placerSaid {
	p.Helper()
	return p.is("the stage "+stage, func(s placerSaid) bool {
		return s.Home != nil && s.Home.Doing == nil && s.Home.Placing != nil && s.Home.Placing.Stage == stage
	})
}

func (p *placer) project() placerSaid {
	p.Helper()
	return p.is("the project's page", func(s placerSaid) bool { return s.Home == nil })
}

// waits brings the folder to where Home waits for the project on GitHub.
func (p *placer) waits() {
	p.Helper()
	p.b.post("/api/home/folder")
	p.at("look")
	p.b.post("/api/home/make")
	p.at("make")
	p.b.post("/api/home/made")
	p.at("allow")
}

// appears has the empty project be on GitHub, and Home look for it.
func (p *placer) appears() {
	p.Helper()
	p.l.hub.Empty(mine)
	p.l.hub.Reaches(mine)
	p.b.post("/api/home/refresh")
}

func (p *placer) ends() {
	p.Helper()
	p.run.cancel()
	p.run.end(true)
	if !p.l.hub.Revoked() {
		p.Error("the sign-in is still good after the end")
	}
}

// sameFolder is that the student's own folder is as it was.
func (p *placer) sameFolder() {
	p.Helper()
	if !maps.Equal(filesOf(p.T, p.dir), p.was) {
		p.Error("the student's own folder is not as it was")
	}
}

// noHalf is that no half copy is left.
func (p *placer) noHalf() {
	p.Helper()
	filepath.WalkDir(p.root, func(name string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "copying" {
			p.Errorf("a half copy is left: %s", name)
		}
		return nil
	})
}

// uploaded is whether GitHub has the first version.
func (p *placer) uploaded() bool {
	p.Helper()
	return p.l.git(p.l.there, "for-each-ref", "--format=%(refname)", "refs/heads/main") != ""
}

func (p *placer) copyThere() bool {
	_, err := os.Lstat(filepath.Join(p.home, "ada", "source", "repos", "StudentWeb"))
	return err == nil
}

// A student with a folder and no project on GitHub ends at the project's
// page, with the files there, after one sign-in (S-06).
func TestPlaceJourney(t *testing.T) {
	p := newPlacer(t).start()
	p.b.post("/api/home/folder")
	s := p.at("look")
	if f := s.Home.Placing.Folder; f == nil || f.Folder != p.dir || s.Home.Account != "octo-student" {
		t.Errorf("the look: %+v %+v", s.Home, f)
	}
	p.b.post("/api/home/make")
	if s = p.at("make"); s.Home.Placing.Name != "StudentWeb" {
		t.Errorf("the name: %+v", s.Home.Placing)
	}
	p.b.send("/api/home/visit", `{"what":"new"}`, &struct{}{})
	p.b.post("/api/home/made")
	if s = p.at("allow"); !s.Home.Placing.Waiting {
		t.Errorf("Home does not wait: %+v", s.Home.Placing)
	}
	p.b.send("/api/home/visit", `{"what":"allow"}`, &struct{}{})
	if want := []string{"https://github.com/new?name=StudentWeb&visibility=private", "https://github.com/apps/gitbox-test/installations/new"}; !slices.Equal(p.visited, want) {
		t.Errorf("opened %q", p.visited)
	}
	p.appears()
	s = p.project()
	if a := s.Arrived; s.Repo != mine || a == nil || !a.Uploaded || a.Problem != nil || a.Old != p.dir || !slices.Equal(a.LeftOut, []string{"keys/signing.pfx"}) {
		t.Fatalf("the project's page: %+v %+v", s, s.Arrived)
	}
	if got := p.l.git(p.l.there, "ls-tree", "-r", "--name-only", "main"); got != ".gitignore\nStudentWeb.sln\nStudentWeb/Default.aspx" {
		t.Errorf("GitHub has %q", got)
	}
	if n := p.l.hub.SignIns(); n != 1 || p.l.hub.Revoked() {
		t.Errorf("%d sign-ins, revoked %v", n, p.l.hub.Revoked())
	}
	p.sameFolder()
	p.ends()
	p.sameFolder()
	p.noHalf()
}

// The student made the project with a README. Home says so, and the way to
// another one asks for a new sign-in and says why (D-088 c).
func TestPlaceReadme(t *testing.T) {
	p := newPlacer(t).start()
	p.l.teammate("# StudentWeb\n")
	p.waits()
	p.appears()
	s := p.is("why it does not go in", func(s placerSaid) bool { return s.Home != nil && s.Home.Doing == nil && s.Home.Problem != nil })
	if pr := s.Home.Problem; pr.What != "StudentWeb on GitHub has files already." || pr.Safe == "" || pr.Next == "" {
		t.Errorf("the words: %+v", pr)
	}
	if pl := s.Home.Placing; pl == nil || pl.Stage != "look" || pl.Into != "" {
		t.Fatalf("Home is at %+v", pl)
	}
	p.sameFolder()
	if p.copyThere() {
		t.Error("a copy is left")
	}

	p.l.hub.Answer(pending)
	p.b.post("/api/home/make")
	s = p.is("the new code", func(s placerSaid) bool { return s.SignIn != nil })
	if want := "Your sign-in was for " + mine + " only. Gitbox asks for a new one for each project."; s.SignIn.Why != want {
		t.Errorf("the code says %q", s.SignIn.Why)
	}
	// Not now: Home is there still, and nobody is signed in.
	p.b.post("/api/backup/later")
	if s = p.at("look"); s.Home.Account != "" || s.Home.Problem != nil || s.SignIn != nil {
		t.Errorf("after \"Not now\": %+v %+v", s.Home, s.SignIn)
	}
	p.l.hub.Answer("")
	p.b.post("/api/home/make")
	if s = p.at("make"); s.Home.Placing.Name != "StudentWeb-2" || s.Home.Account != "octo-student" {
		t.Errorf("the second name: %+v", s.Home)
	}
	second := filepath.Join(p.l.hub.Root, "octo-student", "StudentWeb-2.git")
	p.l.git(p.l.hub.Root, "init", "--quiet", "--bare", "--initial-branch=main", second)
	p.l.hub.Empty(mine + "-2")
	p.l.hub.Reaches(mine, mine+"-2")
	p.b.post("/api/home/made")
	if s = p.project(); s.Repo != mine+"-2" || s.Arrived == nil || !s.Arrived.Uploaded {
		t.Errorf("the project's page: %+v %+v", s, s.Arrived)
	}
	if n := p.l.hub.SignIns(); n != 2 {
		t.Errorf("%d sign-ins", n)
	}
	p.ends()
	p.sameFolder()
}

// Where the way to GitHub is cut. "window" and "wait" are the page's own.
var placeSteps = []string{"window", "look", "wait", "copy 3", "checkpoint", "upload"}

// goTo brings the student to the step, where reached says that it is so.
func (p *placer) goTo(step string, reached func() bool) {
	p.Helper()
	if step == "window" || step == "look" {
		p.b.post("/api/home/folder")
	} else {
		p.waits()
		if step == "wait" {
			return
		}
		p.appears()
	}
	until(p.T, "the step "+step, reached)
}

// holdAt has this process stop at step until let is called.
func holdAt(t *testing.T, step string) (reached func() bool, let func()) {
	t.Helper()
	at, on := make(chan struct{}), make(chan struct{})
	var once, free sync.Once
	let = func() { free.Do(func() { close(on) }) }
	was := atStep
	t.Cleanup(func() { let(); atStep = was })
	atStep = func(s string) {
		if s == step {
			once.Do(func() { close(at) })
			<-on
		}
	}
	if step == "window" {
		pickFolder = func(ctx context.Context) (string, error) {
			close(at)
			<-ctx.Done()
			return "", ctx.Err()
		}
	}
	return func() bool {
		select {
		case <-at:
			return true
		default:
			return false
		}
	}, let
}

func TestPlaceCutsByStop(t *testing.T) {
	for _, step := range placeSteps {
		t.Run(step, func(t *testing.T) {
			p := newPlacer(t)
			reached, let := holdAt(t, step)
			p.start().goTo(step, reached)
			if step == "wait" {
				p.b.post("/api/home/leave")
			} else {
				p.b.post("/api/home/stop")
			}
			let()
			late := step == "checkpoint" || step == "upload"
			switch {
			case late: // too late to stop, and the page did not offer it
				if s := p.project(); s.Arrived == nil || !s.Arrived.Uploaded {
					t.Errorf("the project's page: %+v", s.Arrived)
				}
			case step == "copy 3":
				if s := p.at("look"); s.Home.Told != "Stopped. Nothing was put on GitHub, and your folder is as it was." || s.Home.Placing.Into != mine {
					t.Errorf("Home says %+v", s.Home)
				}
			default:
				p.is("Home without a folder", func(s placerSaid) bool { return s.Home != nil && s.Home.Doing == nil && s.Home.Placing == nil })
			}
			if p.uploaded() != late || p.copyThere() != late {
				t.Errorf("on GitHub %v, on this PC %v", p.uploaded(), p.copyThere())
			}
			p.sameFolder()
			p.noHalf()
			p.ends()
			p.sameFolder()
		})
	}
}

func TestPlaceCutsByLock(t *testing.T) {
	for _, step := range placeSteps {
		t.Run(step, func(t *testing.T) {
			p := newPlacer(t)
			reached, let := holdAt(t, step)
			p.start().goTo(step, reached)
			p.l.hub.Answer(pending) // nobody is there to sign in again
			tells(t, 0x2B1, 7)
			let()
			until(t, "the sign-out", p.l.hub.Revoked)
			if step == "copy 3" || step == "checkpoint" || step == "upload" {
				s := p.is("the project's page", func(s placerSaid) bool {
					if s.Home != nil && s.SignIn != nil {
						p.b.post("/api/backup/later")
					}
					return s.Home == nil
				})
				if a := s.Arrived; a == nil || a.Uploaded != (a.Problem == nil) || a.Uploaded && !p.uploaded() {
					t.Errorf("the page says %+v, on GitHub %v", a, p.uploaded())
				}
			} else {
				s := p.is("Home signed out", func(s placerSaid) bool {
					return s.Home != nil && s.Home.Doing == nil && s.Home.Placing == nil && s.Home.Account == ""
				})
				if !strings.Contains(s.Home.Told, "signed out of GitHub") {
					t.Errorf("Home says %q", s.Home.Told)
				}
				if p.uploaded() || p.copyThere() {
					t.Error("something was made")
				}
			}
			p.sameFolder()
			p.noHalf()
			p.ends()
			p.sameFolder()
		})
	}
}

// What a Gitbox that a test kills has to know.
const (
	envHub  = "GITBOX_TEST_HUB"
	envDir  = "GITBOX_TEST_DIR"
	envStep = "GITBOX_TEST_STEP"
	envNote = "GITBOX_TEST_NOTE"
)

// placeCutHere makes this process one that stops for good at a step.
func placeCutHere() {
	hub, step := os.Getenv(envHub), os.Getenv(envStep)
	if hub == "" {
		return
	}
	hasPage = func() bool { return false }
	canPick = func() bool { return true }
	startCourier = func() (*courier.Client, error) { return couriertest.StartAt(hub) }
	atStep = func(s string) {
		if s == step {
			os.WriteFile(os.Getenv(envNote), nil, 0o600)
			for {
				time.Sleep(time.Hour)
			}
		}
	}
	pickFolder = func(context.Context) (string, error) { atStep("window"); return os.Getenv(envDir), nil }
}

func TestPlaceCutsByKill(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range placeSteps {
		t.Run(step, func(t *testing.T) {
			p := newPlacer(t)
			note := filepath.Join(t.TempDir(), "reached")
			c := exec.Command(self, "__main", "--no-open")
			c.Env = append(os.Environ(), envHub+"="+p.l.hub.URL(), envDir+"="+p.dir, envStep+"="+step, envNote+"="+note)
			out := &syncOut{}
			c.Stdout, c.Stderr = out, out
			if err := c.Start(); err != nil {
				t.Fatal(err)
			}
			killed := false
			kill := func() {
				if !killed {
					killed = true
					c.Process.Kill()
					c.Wait()
				}
			}
			defer kill()
			until(t, "the other Gitbox", func() bool { return launchRE.MatchString(out.String()) && addrRE.MatchString(out.String()) })
			p.b = browse(t, out.String())
			p.goTo(step, func() bool { _, err := os.Lstat(note); return err == nil })
			kill()
			p.sameFolder()

			// The next start tidies up, and knows of nobody.
			p.start()
			s := p.is("the projects", func(s placerSaid) bool { return s.Home != nil && !s.Home.Reading })
			late := step == "checkpoint" || step == "upload"
			if p.copyThere() != late || (len(s.Home.Rows) == 1) != late || p.uploaded() || s.Home.Account != "" {
				t.Errorf("on this PC %v, on GitHub %v, Home %+v", p.copyThere(), p.uploaded(), s.Home)
			}
			p.noHalf()
			p.run.cancel()
			p.run.end(true)
			p.sameFolder()
		})
	}
}

// folderHelper stands for the window: nobody answers it, unless a test says
// what they chose.
func folderHelper() int {
	if dir := os.Getenv(envDir); dir != "" {
		json.NewEncoder(os.Stdout).Encode(dir)
		return 0
	}
	winsys.EndWithInput()
	os.WriteFile(os.Getenv(envNote), nil, 0o600)
	time.Sleep(time.Minute)
	return 0
}

// The window's process answers with the folder, and ends when nobody waits
// for it any more, also when that is because Gitbox was killed.
func TestPlaceWindow(t *testing.T) {
	note := filepath.Join(t.TempDir(), "there")
	t.Setenv(envNote, note)
	t.Setenv(envDir, `C:\Users\Zoë\My "work" 100% \u0041`)
	if got, err := pickFolder(t.Context()); err != nil || got != os.Getenv(envDir) {
		t.Errorf("%q %v", got, err)
	}
	t.Setenv(envDir, "")
	ctx, cancel := context.WithCancel(t.Context())
	type answer struct {
		dir string
		err error
	}
	done := make(chan answer, 1)
	go func() { dir, err := pickFolder(ctx); done <- answer{dir, err} }()
	until(t, "the window", func() bool { _, err := os.Lstat(note); return err == nil })
	if len(done) > 0 {
		t.Fatalf("the window did not wait: %+v", <-done)
	}
	cancel()
	select {
	case a := <-done:
		if a.dir != "" || a.err == nil {
			t.Errorf("%+v", a)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the window is still there")
	}
}

// The addresses are GitHub's, whatever is asked for.
func TestPlaceVisit(t *testing.T) {
	was := openAddress
	defer func() { openAddress = was }()
	var got string
	openAddress = func(a string) error { got = a; return nil }
	long := strings.Repeat("a", 50) + "-2"
	for _, c := range []struct{ app, what, name, want string }{
		{"gitbox-test", "new", "StudentWeb", "https://github.com/new?name=StudentWeb&visibility=private"},
		{"gitbox-test", "new", long, "https://github.com/new?name=" + long + "&visibility=private"},
		{"gitbox-test", "allow", "", "https://github.com/apps/gitbox-test/installations/new"},
		{"gitbox-test", "new", "", ""},
		{"gitbox-test", "new", "a&b=c", ""},
		{"gitbox-test", "new", "a/../b", ""},
		{"", "allow", "", ""},
		{"gitbox-test", "other", "StudentWeb", ""},
	} {
		got = ""
		err := visitGitHub(c.app)(c.what, c.name)
		if got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%+v: %q %v", c, got, err)
		}
	}
}
