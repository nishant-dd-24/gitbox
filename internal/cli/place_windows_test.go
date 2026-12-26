package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/managed"
	"github.com/nishant-dd-24/gitbox/internal/web"
)

// placing is Gitbox after a student gave it a folder for a project.
type placing struct {
	*pc
	s       *managedSession
	arrived *web.Arrived
	env     Env // the terminal of it, not of the session
	notes   *lineSink
}

// place puts folder into octo/StudentWeb and uploads it, as Home does.
func (p *pc) place(folder string) *placing {
	p.Helper()
	opts, err := Parse([]string{"octo/StudentWeb"})
	if err != nil {
		p.Fatal(err)
	}
	cfg, err := loadConfig(opts)
	if err != nil {
		p.Fatal(err)
	}
	r := &placing{pc: p, notes: &lineSink{}}
	env := Env{Stdin: strings.NewReader(""), Stdout: r.notes, Stderr: r.notes}
	r.env = env
	stop := func() {}
	in := newHomeSignIn(cfg, env, stop)
	home := web.NewHome(p.Context(), web.HomeOptions{Rows: func() ([]web.HomeRow, error) { return nil, nil }})
	in.begin(home)
	p.Cleanup(in.end)
	src, err := lookAgain(p.Context(), p.root, folder)
	if err != nil {
		p.Fatal(err)
	}
	if r.s, err = openProject(p.Context(), opts, cfg, env, stop, in, src); err != nil {
		p.Fatal(err)
	}
	r.arrived = r.s.firstVersion(p.Context(), src, home)
	return r
}

// end closes the project, as the end of its page does.
func (r *placing) end() {
	r.Helper()
	if code := r.s.during(context.Background(), r.env, func() int { return ExitOK }); code != ExitOK {
		r.Errorf("it ended with %d: %v", code, r.notes.lines)
	}
}

// filesOf is every file and folder in dir with its content and its time.
func filesOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		i, err := os.Lstat(name) // the folder's list can have an older time
		if err != nil {
			return err
		}
		sum := ""
		if !e.IsDir() {
			b, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			sum = fmt.Sprintf("%x", sha256.Sum256(b))
		}
		out[name] = fmt.Sprint(sum, i.ModTime().UnixNano(), i.Mode())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// folder is a student's project, with a key in it that their own list of
// ignored files lets through.
func (p *pc) folder() string {
	p.Helper()
	dir := filepath.Join(p.home, "ada", "Documents", "StudentWeb")
	for name, body := range map[string]string{
		"StudentWeb.sln":          "Microsoft Visual Studio Solution File, Format Version 12.00\r\n",
		"StudentWeb/Default.aspx": "<h1>Hello</h1>\r\n",
		"StudentWeb/bin/Site.dll": "MZ",
		"keys/signing.pfx":        "a key",
		".gitignore":              "*.log\r\n!signing.pfx\r\n",
	} {
		write(p.T, filepath.Join(dir, filepath.FromSlash(name)), body)
	}
	return dir
}

// The first upload (S-06): the folder's files are one checkpoint on GitHub,
// under the student's name, without the key.
func TestFirstVersion(t *testing.T) {
	p := newPC(t)
	l := newLab(t)
	l.hub.Private(true)
	p.signsIn()
	dir := p.folder()
	before := filesOf(t, dir)
	r := p.place(dir)
	a := r.arrived
	if !a.Uploaded || a.Problem != nil {
		t.Fatalf("%+v %+v", a, a.Problem)
	}
	place := filepath.Join(p.home, "ada", "source", "repos", "StudentWeb")
	if a.Name != "StudentWeb" || a.Folder != place || a.Old != dir || !slices.Equal(a.LeftOut, []string{"keys/signing.pfx"}) {
		t.Errorf("%+v", a)
	}
	if got := l.git(l.there, "log", "--format=%s|%an|%ae|%cn|%ce", "main"); got != "First version of StudentWeb|Asha Rao|4711+octo-student@users.noreply.github.com|Asha Rao|4711+octo-student@users.noreply.github.com" {
		t.Errorf("GitHub has %q", got)
	}
	if got := l.git(l.there, "ls-tree", "-r", "--name-only", "main"); got != ".gitignore\nStudentWeb.sln\nStudentWeb/Default.aspx" {
		t.Errorf("GitHub has %q", got)
	}
	if b, err := os.ReadFile(filepath.Join(place, "keys", "signing.pfx")); err != nil || string(b) != "a key" {
		t.Errorf("the key did not come along: %q %v", b, err)
	}
	select {
	case <-r.s.hold:
	default:
		t.Error("the backup still waits")
	}
	r.end()
	if !maps.Equal(filesOf(t, dir), before) {
		t.Error("the student's own folder is not as it was")
	}
	if n := l.hub.SignIns(); n != 1 {
		t.Errorf("%d sign-ins", n)
	}
}

// The page says what stays off GitHub, and the student's own .gitignore can
// let it through all the same.
func TestFirstVersionKeepsItsWord(t *testing.T) {
	p := newPC(t)
	l := newLab(t)
	p.signsIn()
	dir := p.folder()
	for name, body := range map[string]string{
		".gitignore":                        "!signing.pfx\r\n!*.mdf\r\n!*.ldf\r\n!*.publishsettings\r\n!bin/\r\n",
		"StudentWeb/App_Data/Shop.mdf":      "names and addresses",
		"StudentWeb/App_Data/Shop_log.ldf":  "log",
		"StudentWeb/school.publishsettings": "a password",
		"StudentWeb/bin/server.key":         "a key",
	} {
		write(t, filepath.Join(dir, filepath.FromSlash(name)), body)
	}
	r := p.place(dir)
	if a := r.arrived; !a.Uploaded || !slices.Equal(a.LeftOut, []string{"StudentWeb/school.publishsettings", "keys/signing.pfx"}) {
		t.Errorf("%+v %+v", a, a.Problem)
	}
	if got := l.git(l.there, "ls-tree", "-r", "--name-only", "main"); got != ".gitignore\nStudentWeb.sln\nStudentWeb/Default.aspx" {
		t.Errorf("GitHub has %q", got)
	}
	r.end()
}

// A folder of that name is there already, and stays as it is.
func TestFirstVersionBeside(t *testing.T) {
	p := newPC(t)
	newLab(t)
	p.signsIn()
	usual := filepath.Join(p.home, "ada", "source", "repos", "StudentWeb")
	write(t, filepath.Join(usual, "mine.txt"), "mine")
	r := p.place(p.folder())
	if r.arrived.Folder != usual+"-2" || r.arrived.Name != "StudentWeb" || !r.arrived.Uploaded {
		t.Errorf("%+v", r.arrived)
	}
	r.end()
	if ents, err := os.ReadDir(usual); err != nil || len(ents) != 1 {
		t.Errorf("%v %v", ents, err)
	}
}

// GitHub takes no upload: the project is here all the same, with its first
// checkpoint, and its page says why.
func TestFirstVersionRefused(t *testing.T) {
	p := newPC(t)
	l := newLab(t)
	l.hub.ReadOnly(true)
	p.signsIn()
	dir := p.folder()
	before := filesOf(t, dir)
	r := p.place(dir)
	a := r.arrived
	if a.Uploaded || a.Problem == nil || a.Problem.What == "" || a.Problem.Next == "" {
		t.Fatalf("%+v %+v", a, a.Problem)
	}
	if here, err := r.s.app().History(t.Context(), "", 2); err != nil || len(here.Commits) != 1 || here.Commits[0].Subject != "First version of StudentWeb" {
		t.Errorf("here is %+v %v", here, err)
	}
	select {
	case <-r.s.hold:
	default:
		t.Error("the backup still waits")
	}
	r.s.arrived = a
	wo, started := r.s.page(t.Context(), func() {}, webSettings{level: "beginner"}, r.notes)
	ctx, over := context.WithCancel(t.Context())
	defer over()
	api := web.NewAPI(ctx, wo)
	started(api)
	ask := func(path string) (out map[string]any) {
		t.Helper()
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return out
	}
	if got, _ := ask("/api/state")["arrived"].(map[string]any); got == nil || got["uploaded"] != false || got["problem"] == nil {
		t.Errorf("the page says %v", got)
	}
	ask("/api/status")
	over()
	api.Wait()
	r.end()
	if !maps.Equal(filesOf(t, dir), before) {
		t.Error("the student's own folder is not as it was")
	}
}

// Not everybody gives GitHub a name.
func TestFirstVersionNoName(t *testing.T) {
	p := newPC(t)
	l := newLab(t)
	l.hub.NoName(true)
	p.signsIn()
	r := p.place(p.folder())
	if !r.arrived.Uploaded {
		t.Fatalf("%+v %+v", r.arrived, r.arrived.Problem)
	}
	if got := l.git(l.there, "log", "--format=%an|%ae", "main"); got != "octo-student|4711+octo-student@users.noreply.github.com" {
		t.Errorf("GitHub has %q", got)
	}
	r.end()
}

// The page showed the folder a while ago; now a program has a file open.
func TestLookAgainHeld(t *testing.T) {
	p := newPC(t)
	dir := p.folder()
	name, err := syscall.UTF16PtrFromString(filepath.Join(dir, "StudentWeb", "Default.aspx"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	src, err := lookAgain(t.Context(), p.root, dir)
	syscall.CloseHandle(h)
	var words *managed.GiveUp
	if src != nil || !errors.As(err, &words) || !strings.Contains(words.Next, "close Visual Studio") {
		t.Errorf("%+v %v", src, err)
	}
	if _, err := lookAgain(t.Context(), p.root, dir); err != nil {
		t.Error(err)
	}
}
