package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
)

// homeRig is Home behind a real Server, with a command line of the test's.
type homeRig struct {
	*Home
	srv    *Server
	base   string
	api    *apiRig // the project's, once one is open
	ended  chan struct{}
	mu     sync.Mutex
	did    []string
	rows   []HomeRow
	repos  HomeRepos
	signIn func(context.Context) (string, error)
}

func (r *homeRig) say(what string) {
	r.mu.Lock()
	r.did = append(r.did, what)
	r.mu.Unlock()
}

func (r *homeRig) said() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.did, " ")
}

func newHomeRig(t *testing.T, rows []HomeRow, mod func(*homeRig, *HomeOptions)) *homeRig {
	t.Helper()
	r := &homeRig{rows: rows, ended: make(chan struct{}, 1), api: newAPIRig(t, managedPage)}
	ctx, cancel := context.WithCancel(context.Background())
	o := HomeOptions{
		Version: "test",
		Rows: func() ([]HomeRow, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			out := append([]HomeRow{}, r.rows...)
			for i := range out {
				out[i].State, out[i].Words = HomeReading, ""
			}
			return out, nil
		},
		Look: func(_ context.Context, row HomeRow, account string) HomeRow {
			r.mu.Lock()
			defer r.mu.Unlock()
			for _, x := range r.rows {
				if x.ID == row.ID {
					x.Mine = account != "" && strings.Contains(x.Words, "by "+account)
					return x
				}
			}
			return row
		},
		Repo: func(s string) string {
			s = strings.TrimPrefix(s, "github.com/")
			if strings.Count(s, "/") != 1 || strings.Contains(s, " ") {
				return ""
			}
			return s
		},
		Show: func(_ context.Context, id string) error {
			r.say("show:" + id)
			if id == "dead" {
				return errors.New("nobody there")
			}
			return nil
		},
		End: func() { r.ended <- struct{}{} },
	}
	if mod != nil {
		mod(r, &o)
	}
	r.Home = NewHome(ctx, o)
	dir := t.TempDir()
	os.Chmod(dir, 0o700)
	srv, err := Listen(Config{RuntimeDir: dir, API: r.Home})
	if err != nil {
		t.Fatal(err)
	}
	r.srv, r.base = srv, "http://127.0.0.1:"+strconv.Itoa(srv.Port())
	go srv.Serve()
	go func() { // the command line's part
		for {
			select {
			case <-ctx.Done():
				return
			case c := <-r.Chosen():
				from := ""
				if c.Folder != "" {
					from = "<" + c.Folder
				}
				r.say("open:" + c.ID + c.Repo + from)
				switch {
				case strings.HasSuffix(c.Repo, "/Broken"):
					r.Failed(&app.Problem{What: "GitHub did not allow that for octo/Broken.", Safe: "Nothing was downloaded.", Next: "Its owner has to let you in. Send them this message.",
						Ask: "Hello, I want to work on octo/Broken with Gitbox.\n\n1. Add me.\n2. Allow Gitbox."})
				case strings.HasSuffix(c.Repo, "/Slow"):
					r.Progress(12_400_000)
					<-c.Ctx.Done()
					r.Failed(nil)
				case c.ID == "sick":
					r.Failed(errors.New("open C:\\x: access denied"))
				default:
					r.srv.SetAPI(r.api.api)
					r.Opened()
				}
			}
		}
	}()
	t.Cleanup(func() { cancel(); srv.Close(); r.Wait() })
	return r
}

func homeRows() []HomeRow {
	return []HomeRow{
		{ID: "one", Repo: "wad-lab/CampusEvents", Name: "CampusEvents", State: HomeReady, Words: "Last used today at 13:20 by asha-k. GitHub has all of it."},
		{ID: "two", Repo: "octo/StudentWeb", Name: "StudentWeb", State: HomeReady, Words: "Last used yesterday at 16:40 by rohan-m. 2 checkpoints are only on this PC."},
		{ID: "gone", Repo: "octo/Old", Name: "Old", State: HomeGone, Words: "Its folder is not on this PC any more. Gitbox still has copies of its files."},
		{ID: "sick", Repo: "octo/Sick", Name: "Sick", State: HomeReady, Words: "Gitbox could not look at it."},
	}
}

// signsInHome is a sign-in whose first code runs until it is let go, and
// whose second one is typed at once.
func signsInHome(r *homeRig, o *HomeOptions) {
	yes := make(chan bool, 1)
	n := 0
	o.SignIn = func(ctx context.Context) (string, error) {
		n++
		r.say("signin")
		for len(yes) > 0 {
			<-yes
		}
		c := &SignInCode{URI: "https://github.com/login/device", Code: fmt.Sprintf("ABCD-123%d", n), Expires: time.Now().Add(15 * time.Minute)}
		if len(r.rows) > 0 {
			c.Why = "Your sign-in was for wad-lab/CampusEvents only. Gitbox asks for a new one for each project."
		}
		r.ShowSignIn(c)
		defer func() { r.ShowSignIn(nil) }()
		if n == 1 {
			select {
			case <-yes:
				return "", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		time.Sleep(300 * time.Millisecond)
		return "asha-k", nil
	}
	o.Later = func() { yes <- true }
	o.Browse = func() error { r.say("browser"); return nil }
	o.SignOut = func(context.Context) error { r.say("signout"); r.SignedOut("Signed out of GitHub."); return nil }
	o.Repos = func(context.Context, bool) (HomeRepos, error) { return r.repos, nil }
	placesHome(nil, r.repos)(r, o)
}

// placesHome is a Home whose folder window gives these folders one after the
// other, the last one again and again, and whose GitHub gives these lists.
// Nothing is looked for by itself. Without folders only the button is there.
func placesHome(folders []HomeFolder, lists ...HomeRepos) func(*homeRig, *HomeOptions) {
	return func(r *homeRig, o *HomeOptions) {
		o.Pick = func(context.Context) (string, error) {
			if len(folders) == 0 {
				return "", nil
			}
			return folders[0].Folder, nil
		}
		o.App = "gitbox-lab"
		if len(folders) == 0 {
			return
		}
		n := 0
		o.SignIn = func(context.Context) (string, error) { r.say("signin"); return "asha-k", nil }
		o.SignOut = func(context.Context) error { r.SignedOut(""); return nil }
		o.Repos = func(context.Context, bool) (HomeRepos, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			n++
			return lists[min(n, len(lists))-1], nil
		}
		o.LookIn = func(_ context.Context, folder string) (*HomeFolder, error) {
			f := folders[0]
			if len(folders) > 1 {
				folders = folders[1:]
			}
			if f.Folder != folder {
				return nil, fmt.Errorf("looked at %q, not %q", folder, f.Folder)
			}
			return &f, nil
		}
		o.Browse = func() error { return nil }
		o.Visit = func(what, name string) error { r.say("visit:" + what + ":" + name); return nil }
		o.after = func(time.Duration) <-chan time.Time { return nil }
	}
}

// longFolder is one of 180 characters, with a name in Hindi.
var longFolder = `D:\छात्र\` + strings.Repeat(`Semester 5 Web Application Development\`, 4) + "StudentWeb-Final-1"

func keyFiles(n int) (out []string) {
	for i := range n {
		out = append(out, fmt.Sprintf("keys/key-%d.pfx", i))
	}
	return out
}

func studentWeb() HomeFolder {
	return HomeFolder{Folder: longFolder, Name: "StudentWeb", Files: 212, Bytes: 4_100_000, Solutions: []string{"StudentWeb.sln"}, Project: true,
		Secrets: keyFiles(40), Large: []string{"Videos/demo.mp4"}, Links: []string{"shared"}, Databases: []string{"App_Data/School.mdf"}, Machine: []string{"bin", "obj", ".vs"}}
}

// troubled are folders that are not ready, in the order of placeTroubles.
func troubled() []HomeFolder {
	web := HomeFolder{Folder: `D:\Shop\Web`, Name: "Web", Files: 1, Bytes: 900, Project: true, Above: `D:\Shop`}
	held := HomeFolder{Folder: `D:\Shop`, Name: "Shop", Files: 90, Bytes: 2_000_000, Project: true, History: true, Unsaved: []string{"Default.aspx"}, Held: []string{"App_Data/Shop.mdf"}}
	for i := range 12 {
		held.Solutions = append(held.Solutions, fmt.Sprintf("Lab%d/Lab%d.sln", i, i))
	}
	good := held
	good.Unsaved, good.Held = nil, nil
	return []HomeFolder{{Folder: `D:\Photos`, Name: "Photos", Files: 3, Bytes: 30_000}, web, web, held, good, good}
}

func emptyOnes(all bool, names ...string) HomeRepos {
	out := hubNames(names...)
	for i := range out.Repos {
		out.Repos[i].Empty = true
	}
	out.All = all
	return out
}

// hubNames are projects of these names, which have files.
func hubNames(names ...string) HomeRepos {
	var out HomeRepos
	for _, n := range names {
		out.Repos = append(out.Repos, HomeRepo{Name: n})
	}
	return out
}

func manyRepos() HomeRepos {
	var out []string
	for i := 0; i < 250; i++ {
		out = append(out, fmt.Sprintf("team-%d/Project%d", i%9, i))
	}
	return hubNames(append(out, "octo/StudentWeb")...) // it is here already
}

func TestHomePage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on the PATH; Home is not checked here")
	}
	for name, c := range map[string]struct {
		rows  []HomeRow
		repos HomeRepos
		mod   func(*homeRig, *HomeOptions)
		did   string
	}{
		"homeFirst":   {repos: hubNames("wad-lab/CampusEvents"), mod: signsInHome, did: "signin browser signin open:wad-lab/CampusEvents"},
		"homeAddress": {did: "open:octo/Broken open:octo/Slow open:octo/StudentWeb"},
		"homeList":    {rows: homeRows(), mod: signsInHome, did: "open:sick signin signin signout open:one"},
		"placeFolder": {mod: placesHome([]HomeFolder{studentWeb()}, HomeRepos{}, HomeRepos{}, HomeRepos{}, HomeRepos{All: true}, emptyOnes(true, "asha-k/StudentWeb")),
			did: "signin visit:new:StudentWeb visit:allow:StudentWeb open:asha-k/StudentWeb<" + longFolder},
		"placeTroubles": {mod: placesHome(troubled(), emptyOnes(true, "asha-k/Broken")), did: `signin open:asha-k/Broken<D:\Shop`},
		"placeWhich": {mod: placesHome([]HomeFolder{studentWeb()}, HomeRepos{}, HomeRepos{}, func() HomeRepos {
			out := hubNames("wad-lab/CampusEvents")
			for i := range 60 {
				out.Repos = append(out.Repos, HomeRepo{Name: fmt.Sprintf("team/Project%d", i)})
			}
			out.Repos = append(out.Repos, HomeRepo{Name: "asha-k/Stud-Web", Empty: true})
			return out
		}()), did: "signin open:asha-k/Stud-Web<" + longFolder},
		"placeOne": {mod: placesHome([]HomeFolder{studentWeb()}, HomeRepos{}, HomeRepos{}, emptyOnes(false, "asha-k/Stud-Web")), did: "signin open:asha-k/Stud-Web<" + longFolder},
		"placeNew": {mod: placesHome([]HomeFolder{studentWeb()}, HomeRepos{}, HomeRepos{}, emptyOnes(false, "asha-k/Shop-2")), did: "signin open:asha-k/Shop-2"},
		"homeOpen": {rows: append(homeRows(), HomeRow{ID: "dead", Repo: "octo/Dead", Name: "Dead", State: HomeOpen, Words: "It is open in a Gitbox window."},
			HomeRow{ID: "live", Repo: "octo/Live", Name: "Live", State: HomeOpen, Words: "It is open in a Gitbox window."}), did: "show:dead show:live"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newHomeRig(t, c.rows, c.mod)
			if r.repos = c.repos; name == "homeList" {
				r.repos = manyRepos()
			}
			runPage(t, node, name, r.base, pageSignIn(t, r.srv, r.base))
			if got := r.said(); got != c.did {
				t.Errorf("the page asked for %q, not %q", got, c.did)
			}
			if name == "homeOpen" {
				select {
				case <-r.ended:
				case <-time.After(2 * time.Second):
					t.Error("Home did not end after it showed the other window")
				}
			}
		})
	}
}

// asker sends what the page would.
func (r *homeRig) asker(t *testing.T) func(path, body string) (int, string) {
	t.Helper()
	cookie := pageSignIn(t, r.srv, r.base)
	r.srv.mu.Lock()
	csrf := r.srv.csrf
	r.srv.mu.Unlock()
	return func(path, body string) (int, string) {
		req, _ := http.NewRequest("POST", r.base+"/api/"+path, strings.NewReader(body))
		req.Header.Set("Cookie", cookie)
		req.Header.Set("Origin", r.base)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(csrfHeader, csrf)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
}

// Home answers nothing that needs a project, and the project's page nothing
// that Home had handed out; the sign-in to the page stays.
func TestHomeMakesWay(t *testing.T) {
	r := newHomeRig(t, homeRows(), nil)
	ask := r.asker(t)
	if code, b := ask("run", `{"id":"x"}`); code != 409 || !strings.Contains(b, "No project is open.") {
		t.Errorf("run before a project is open: %d %s", code, b)
	}
	if code, b := ask("home/open", `{"id":"../../x"}`); code != 409 || !strings.Contains(b, "not in the list any more") {
		t.Errorf("an id of no project: %d %s", code, b)
	}
	if code, b := ask("home/get", `{"address":"wad-lab/campusevents"}`); code != 409 || !strings.Contains(b, "on this PC already") {
		t.Errorf("a project that is here: %d %s", code, b)
	}
	if code, b := ask("home/open", `{"id":"one"}`); code != 200 {
		t.Fatalf("open: %d %s", code, b)
	}
	for i := 0; ; i++ {
		if code, _ := ask("home/open", `{"id":"one"}`); code == 404 {
			break
		} else if i == 100 {
			t.Fatalf("the project's page does not answer: %d", code)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if code, _ := ask("run", `{"id":"x"}`); code == 200 {
		t.Error("a review that the project's page never made was carried out")
	}
	if r.said() != "open:one" {
		t.Errorf("opened %q", r.said())
	}
}

// A folder has thousands of files, and the page hears of some.
func TestHomeCounts(t *testing.T) {
	r := newHomeRig(t, nil, nil)
	r.Count("nothing is under way")
	r.Home.mu.Lock()
	r.doing = &homeDoing{What: "get", Stop: true}
	ch := make(chan event, 2000)
	r.subs[ch] = true
	r.Home.mu.Unlock()
	for n := range 1000 {
		r.Count(fmt.Sprintf("Copying StudentWeb. %d of 1000 files.", n+1))
	}
	said := ""
	n := 0
	for said != "Copying StudentWeb. 1000 of 1000 files." {
		select {
		case e := <-ch:
			said = e.data.(map[string]any)["doing"].(*homeDoing).Said
			n++
		case <-time.After(10 * time.Second):
			t.Fatalf("the last it heard is %q", said)
		}
	}
	if n > 100 {
		t.Errorf("the page heard it %d times", n)
	}
}
