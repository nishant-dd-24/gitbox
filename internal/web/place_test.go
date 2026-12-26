package web

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

const oldFolder = `D:\Work\Student Web`

// placeRig is a Home whose folder window, disk, GitHub and clock are the
// test's. What is shared with Home's own work is behind mu.
type placeRig struct {
	*homeRig
	t      *testing.T
	ask    func(path, body string) (int, string)
	tick   chan time.Time
	picks  chan string // what the folder window gives, "" for Cancel
	seen   HomeFolder
	asked  int   // how often GitHub was asked for the list
	listed error // what it says instead
	now    []bool
}

func newPlaceRig(t *testing.T, mod func(*placeRig, *HomeOptions), repos ...HomeRepo) *placeRig {
	t.Helper()
	p := &placeRig{t: t, tick: make(chan time.Time), picks: make(chan string, 4),
		seen: HomeFolder{Folder: oldFolder, Name: "StudentWeb", Files: 212, Bytes: 4_100_000, Solutions: []string{"StudentWeb.sln"}, Project: true}}
	p.homeRig = newHomeRig(t, nil, func(r *homeRig, o *HomeOptions) {
		r.repos = HomeRepos{Repos: repos}
		signedOut := func(context.Context) error { r.SignedOut("Signed out of GitHub."); return nil }
		o.SignIn = func(context.Context) (string, error) { r.say("signin"); return "asha-k", nil }
		o.SignOut = signedOut
		o.Repos = func(_ context.Context, now bool) (HomeRepos, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			p.asked++
			p.now = append(p.now, now)
			return HomeRepos{Repos: slices.Clone(r.repos.Repos), All: r.repos.All}, p.listed
		}
		o.Pick = func(ctx context.Context) (string, error) {
			select {
			case f := <-p.picks:
				return f, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		o.LookIn = func(_ context.Context, folder string) (*HomeFolder, error) {
			r.say("look:" + folder)
			r.mu.Lock()
			defer r.mu.Unlock()
			f := p.seen
			f.Folder = folder
			return &f, nil
		}
		o.Visit = func(what, name string) error { r.say("visit:" + what + ":" + name); return nil }
		o.App = "gitbox-lab"
		o.after = func(time.Duration) <-chan time.Time { return p.tick }
		if mod != nil {
			mod(p, o)
		}
	})
	p.ask = p.asker(t)
	return p
}

func (p *placeRig) set(do func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	do()
}

func (p *placeRig) looks() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asked
}

// ok asks for something that has to be accepted.
func (p *placeRig) ok(path, body string) {
	p.t.Helper()
	if code, b := p.ask(path, body); code != 200 {
		p.t.Fatalf("%s %s: %d %s", path, body, code, b)
	}
}

// refused asks for something that has to be refused, with words that hold says.
func (p *placeRig) refused(path, body, says string) {
	p.t.Helper()
	if code, b := p.ask(path, body); code != 409 || !strings.Contains(b, says) {
		p.t.Errorf("%s %s: %d %s, not a refusal with %q", path, body, code, b, says)
	}
}

type placed struct {
	Stage, Name, Into, Why string
	Folder                 *struct {
		Folder  string
		Files   int
		Unsaved []string
	}
	Fresh      []HomeRepo
	Waiting    bool
	New, Allow struct {
		Address, Path string
		Size          int
	}
}

type homeSeen struct {
	Placing  *placed
	Doing    *homeDoing
	Problem  *problemJSON
	Told     string
	Account  string
	Listing  bool
	ReposWhy string
}

func (p *placeRig) state() homeSeen {
	p.t.Helper()
	p.Home.mu.Lock()
	b, err := json.Marshal(p.outLocked())
	p.Home.mu.Unlock()
	if err != nil {
		p.t.Fatal(err)
	}
	var s homeSeen
	if err := json.Unmarshal(b, &s); err != nil {
		p.t.Fatal(err)
	}
	return s
}

// at waits until Home is idle at that stage, "" for none.
func (p *placeRig) at(stage string) homeSeen {
	p.t.Helper()
	return p.until("the stage "+stage, func(s homeSeen) bool {
		if s.Doing != nil || s.Placing == nil {
			return s.Doing == nil && s.Placing == nil && stage == ""
		}
		return s.Placing.Stage == stage
	})
}

func (p *placeRig) until(what string, is func(homeSeen) bool) homeSeen {
	p.t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		s := p.state()
		if is(s) {
			return s
		}
		if time.Now().After(end) {
			b, _ := json.Marshal(s)
			p.t.Fatalf("waited for %s in vain: %s", what, b)
		}
	}
}

// later lets five seconds go by, and waits for the look that they bring.
func (p *placeRig) later() {
	p.t.Helper()
	was := p.looks()
	select {
	case p.tick <- time.Time{}:
	case <-time.After(5 * time.Second):
		p.t.Fatal("Home does not wait for the next look")
	}
	for end := time.Now().Add(5 * time.Second); p.looks() == was; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			p.t.Fatal("Home did not look")
		}
	}
}

// quiet is that Home does not look any more.
func (p *placeRig) quiet(when string) {
	p.t.Helper()
	was := p.looks()
	select {
	case p.tick <- time.Time{}:
		p.t.Errorf("%s: Home still waits for the next look", when)
	case <-time.After(50 * time.Millisecond):
	}
	if n := p.looks(); n != was {
		p.t.Errorf("%s: GitHub was asked again", when)
	}
}

func (p *placeRig) opened(want string) {
	p.t.Helper()
	for end := time.Now().Add(5 * time.Second); !strings.Contains(p.said(), "open:"); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			p.t.Fatalf("nothing was opened: %s", p.said())
		}
	}
	time.Sleep(20 * time.Millisecond)
	if _, got, _ := strings.Cut(p.said(), "open:"); got != want {
		p.t.Errorf("opened %q, not %q", got, want)
	}
}

// toMake leads a folder up to GitHub's page for a new project.
func (p *placeRig) toMake() homeSeen {
	p.t.Helper()
	p.picks <- oldFolder
	p.ok("home/folder", `{}`)
	p.at("look")
	p.ok("home/make", `{}`)
	return p.at("make")
}

func TestPlaceFolder(t *testing.T) {
	p := newPlaceRig(t, nil, HomeRepo{Name: "octo/Other"})
	p.set(func() { p.repos.All = true })
	p.picks <- oldFolder
	p.ok("home/folder", `{}`)
	s := p.at("look")
	if s.Account != "asha-k" || s.Placing.Folder.Folder != oldFolder || s.Placing.Folder.Files != 212 || s.Placing.Name != "StudentWeb" {
		t.Errorf("the look says %+v", s.Placing)
	}
	p.ok("home/make", `{}`)
	s = p.at("make")
	if n := s.Placing.New; n.Address != "https://github.com/new?name=StudentWeb&visibility=private" || n.Path == "" || n.Size < 29 {
		t.Errorf("the page for a new project is %+v", n)
	}
	p.set(func() {
		if !p.now[len(p.now)-1] {
			t.Error("what is new was measured against an old list")
		}
	})
	p.refused("home/visit", `{"what":"allow"}`, "")
	p.ok("home/visit", `{"what":"new"}`)
	p.ok("home/made", `{}`)
	if s = p.at("wait"); !s.Placing.Waiting {
		t.Error("it does not say that it looks by itself")
	}
	p.later()
	p.set(func() { p.repos.Repos = append(p.repos.Repos, HomeRepo{Name: "Asha-K/studentweb", Empty: true}) })
	p.later()
	p.opened("Asha-K/studentweb<" + oldFolder)
	if got := p.said(); got != "signin look:"+oldFolder+" visit:new:StudentWeb open:Asha-K/studentweb<"+oldFolder {
		t.Errorf("did %s", got)
	}
	p.quiet("after it was opened")
}

func TestPlaceAllow(t *testing.T) {
	for _, app := range []string{"gitbox-lab", ""} {
		p := newPlaceRig(t, func(_ *placeRig, o *HomeOptions) { o.App = app })
		p.toMake()
		p.ok("home/made", `{}`)
		a := p.at("allow").Placing.Allow
		if app == "" {
			if a.Address != "" || a.Path != "" {
				t.Errorf("no app, and still %+v", a)
			}
			p.refused("home/visit", `{"what":"allow"}`, "")
			continue
		}
		if a.Address != "https://github.com/apps/gitbox-lab/installations/new" || a.Path == "" {
			t.Errorf("the page to allow it is %+v", a)
		}
		p.ok("home/visit", `{"what":"allow"}`)
		// Everything the account had shows up at once, an old project of that name too.
		p.set(func() {
			p.repos = HomeRepos{All: true, Repos: []HomeRepo{{Name: "asha-k/StudentWeb"}, {Name: "asha-k/StudentWeb-1", Empty: true}}}
		})
		p.later()
		if s := p.at("which"); s.Placing.Fresh[0].Name != "asha-k/StudentWeb-1" {
			t.Errorf("the empty one is not the first: %+v", s.Placing.Fresh)
		}
	}
}

func TestPlaceOther(t *testing.T) {
	p := newPlaceRig(t, nil, HomeRepo{Name: "octo/Other"})
	p.toMake()
	p.set(func() {
		p.repos.Repos = append(p.repos.Repos, HomeRepo{Name: "rohan-m/StudentWeb", Empty: true}, HomeRepo{Name: "asha-k/studentweb-1", Empty: true})
	})
	p.ok("home/made", `{}`)
	s := p.at("which")
	if got := s.Placing.Fresh; len(got) != 2 || got[0].Name != "asha-k/studentweb-1" || got[1].Name != "rohan-m/StudentWeb" {
		t.Errorf("to choose from: %+v", got)
	}
	p.refused("home/pick", `{"repo":"octo/Other"}`, "")
	p.refused("home/pick", `{"repo":"../x"}`, "")
	p.later() // the right one may still come
	p.ok("home/pick", `{"repo":"asha-k/studentweb-1"}`)
	p.opened("asha-k/studentweb-1<" + oldFolder)
	p.quiet("after the choice")
}

func TestPlaceStops(t *testing.T) {
	wait := func(t *testing.T) *placeRig {
		p := newPlaceRig(t, nil)
		p.set(func() { p.repos.All = true })
		p.toMake()
		p.ok("home/made", `{}`)
		p.at("wait")
		p.later()
		return p
	}
	t.Run("leave", func(t *testing.T) {
		p := wait(t)
		p.ok("home/leave", `{}`)
		p.at("")
		p.quiet("after leaving")
	})
	t.Run("signed out", func(t *testing.T) {
		p := wait(t)
		p.ok("backup/signout", `{}`)
		p.at("")
		p.quiet("after the sign-out")
	})
	t.Run("another project", func(t *testing.T) {
		p := wait(t)
		p.ok("home/get", `{"address":"octo/Else"}`)
		p.opened("octo/Else")
		p.quiet("after another project")
	})
	t.Run("the end of 15 minutes", func(t *testing.T) {
		p := wait(t)
		n := 1
		for ; p.state().Placing.Waiting && n < 1000; n++ {
			p.later()
			time.Sleep(time.Millisecond)
		}
		if n < 178 || n > 182 {
			t.Errorf("it looked %d times", n)
		}
		p.quiet("after 15 minutes")
		p.ok("home/refresh", `{}`)
		p.until("it to look again", func(s homeSeen) bool { return s.Placing.Waiting })
		p.later()
	})
	t.Run("the window", func(t *testing.T) {
		p := newPlaceRig(t, nil)
		p.ok("home/folder", `{}`)
		p.until("the window", func(s homeSeen) bool { return s.Doing != nil && s.Doing.What == "pick" && s.Doing.Stop })
		p.refused("home/folder", `{}`, "")
		p.ok("home/stop", `{}`)
		if s := p.at(""); s.Problem != nil {
			t.Errorf("stopped, and it says %+v", s.Problem)
		}
		p.picks <- "" // Cancel
		p.ok("home/folder", `{}`)
		p.at("")
		p.toMake()
		p.ok("home/leave", `{}`)
		p.at("")
	})
	t.Run("signed out at the window", func(t *testing.T) {
		p := newPlaceRig(t, nil)
		p.ok("home/folder", `{}`)
		p.until("the window", func(s homeSeen) bool { return s.Doing != nil && s.Doing.What == "pick" })
		p.ok("backup/signout", `{}`)
		if s := p.at(""); s.Account != "" {
			t.Errorf("still signed in as %q", s.Account)
		}
	})
}

func TestPlaceHeld(t *testing.T) {
	p := newPlaceRig(t, nil)
	p.set(func() { p.seen.Unsaved = []string{"Default.aspx"} })
	p.picks <- oldFolder
	p.ok("home/folder", `{}`)
	if s := p.at("look"); !slices.Equal(s.Placing.Folder.Unsaved, []string{"Default.aspx"}) {
		t.Errorf("the look says %+v", s.Placing.Folder)
	}
	p.refused("home/make", `{}`, "close Visual Studio")
	p.at("look")
	p.set(func() { p.seen.Unsaved, p.seen.Held = nil, []string{"App_Data/Shop.mdf"} })
	p.ok("home/folder", `{"again":true}`)
	p.until("the second look", func(s homeSeen) bool { return s.Doing == nil && len(s.Placing.Folder.Unsaved) == 0 })
	p.refused("home/make", `{}`, "close Visual Studio")
	p.set(func() { p.seen.Held = nil })
	p.ok("home/folder", `{"again":true}`)
	p.until("the third look", func(s homeSeen) bool { return strings.Count(p.said(), "look:"+oldFolder) == 3 && s.Doing == nil })
	p.ok("home/make", `{}`)
	p.at("make")
	p.refused("home/folder", `{"again":true}`, "") // there is no look to do again
}

func TestPlaceAbove(t *testing.T) {
	p := newPlaceRig(t, nil)
	p.picks <- oldFolder
	p.ok("home/folder", `{}`)
	p.at("look")
	p.refused("home/folder", `{"up":true}`, "")
	p.set(func() { p.seen.Above = `D:\Work` })
	p.ok("home/folder", `{"again":true}`)
	p.until("the second look", func(s homeSeen) bool { return strings.Count(p.said(), "look:") == 2 && s.Doing == nil })
	p.ok("home/folder", `{"up":true}`)
	p.until("the folder above", func(s homeSeen) bool { return s.Doing == nil && s.Placing.Folder.Folder == `D:\Work` })
}

// The page says no path, and nothing else that Home does not ask for.
func TestPlaceNoPath(t *testing.T) {
	p := newPlaceRig(t, nil)
	for _, path := range []string{"folder", "make", "name", "made", "pick", "leave", "visit"} {
		for _, field := range []string{"folder", "path", "address"} {
			if code, b := p.ask("home/"+path, `{"`+field+`":"C:\\x"}`); code != 400 {
				t.Errorf("%s with %s: %d %s", path, field, code, b)
			}
		}
	}
	if got := p.said(); got != "" {
		t.Errorf("did %s", got)
	}
}

func TestPlaceTaken(t *testing.T) {
	p := newPlaceRig(t, nil, HomeRepo{Name: "asha-k/studentweb"}, HomeRepo{Name: "Asha-K/StudentWeb-2"}, HomeRepo{Name: "octo/StudentWeb-3"})
	if s := p.toMake(); s.Placing.Name != "StudentWeb-3" || !strings.Contains(s.Placing.New.Address, "name=StudentWeb-3&") {
		t.Errorf("the free name is %+v", s.Placing)
	}
}

func TestPlaceNew(t *testing.T) {
	p := newPlaceRig(t, nil)
	p.refused("home/name", `{"name":" ../ "}`, "name")
	p.ok("home/name", `{"name":"My Shop&visibility=public"}`)
	s := p.at("make")
	if s.Placing.Folder != nil || s.Placing.New.Address != "https://github.com/new?name=My-Shop-visibility-public&visibility=private" {
		t.Errorf("a new project: %+v", s.Placing)
	}
	p.set(func() { p.repos.Repos = []HomeRepo{{Name: "asha-k/My-Shop-visibility-public", Empty: true}} })
	p.ok("home/made", `{}`)
	p.opened("asha-k/My-Shop-visibility-public")
}

func TestPlaceInto(t *testing.T) {
	p := newPlaceRig(t, nil, HomeRepo{Name: "asha-k/Shop", Empty: true}, HomeRepo{Name: "octo/Full"})
	p.ok("backup/signin", `{}`)
	p.until("the list", func(s homeSeen) bool { return s.Account != "" && !s.Listing })
	p.refused("home/folder", `{"into":"octo/Full"}`, "")
	p.refused("home/folder", `{"into":"octo/Unknown"}`, "")
	p.picks <- `D:\Wrong`
	p.ok("home/folder", `{"into":"asha-k/Shop"}`)
	if s := p.at("look"); s.Placing.Into != "asha-k/Shop" {
		t.Errorf("it goes into %q", s.Placing.Into)
	}
	p.picks <- oldFolder // another folder goes into the same project
	p.ok("home/folder", `{}`)
	p.until("the other folder", func(s homeSeen) bool { return s.Doing == nil && s.Placing.Folder.Folder == oldFolder })
	p.ok("home/make", `{}`)
	p.opened("asha-k/Shop<" + oldFolder)
}

// What fails leaves the folder chosen, and the project that was made for it.
func TestPlaceFails(t *testing.T) {
	full := errors.New("it has files")
	p := newPlaceRig(t, func(_ *placeRig, o *HomeOptions) { o.HasFiles = func(err error) bool { return errors.Is(err, full) } },
		HomeRepo{Name: "asha-k/Slow", Empty: true}, HomeRepo{Name: "asha-k/Broken", Empty: true})
	p.ok("backup/signin", `{}`)
	p.until("the list", func(s homeSeen) bool { return s.Account != "" && !s.Listing })
	p.picks <- oldFolder
	p.ok("home/folder", `{"into":"asha-k/Slow"}`)
	p.at("look")
	p.ok("home/make", `{}`)
	p.until("the copy", func(s homeSeen) bool { return s.Doing != nil && s.Doing.What == "put" })
	p.refused("home/leave", `{}`, "")
	p.ok("home/stop", `{}`)
	if s := p.at("look"); s.Problem != nil || s.Placing.Into != "asha-k/Slow" || !strings.Contains(s.Told, "your folder is as it was") {
		t.Errorf("after Stop: %+v", s)
	}
	p.ok("home/leave", `{}`)
	p.picks <- oldFolder
	p.ok("home/folder", `{"into":"asha-k/Broken"}`)
	p.at("look")
	p.ok("home/make", `{}`)
	s := p.until("the problem", func(s homeSeen) bool { return s.Doing == nil && s.Problem != nil })
	if s.Placing == nil || s.Placing.Stage != "look" || s.Placing.Into != "asha-k/Broken" {
		t.Errorf("after a failure: %+v", s.Placing)
	}
	p.Failed(full)
	if s := p.at("look"); s.Placing.Into != "" {
		t.Errorf("it would go into %q again, which has files", s.Placing.Into)
	}
}

// GitHub that does not answer is said while Home waits, and it goes on looking.
func TestPlaceOffline(t *testing.T) {
	p := newPlaceRig(t, nil)
	p.set(func() { p.listed = errors.New("cannot reach GitHub") })
	p.picks <- oldFolder
	p.ok("home/folder", `{}`)
	p.at("look")
	p.ok("home/make", `{}`)
	if s := p.until("the problem", func(s homeSeen) bool { return s.Doing == nil && s.Problem != nil }); s.Placing == nil || s.Placing.Stage != "look" {
		t.Errorf("without a list: %+v", s.Placing)
	}
	p.set(func() { p.listed = nil })
	p.ok("home/make", `{}`)
	p.at("make")
	p.ok("home/made", `{}`)
	p.at("allow")
	p.set(func() { p.listed = errors.New("cannot reach GitHub") })
	p.later()
	p.until("the words", func(s homeSeen) bool { return strings.Contains(s.Placing.Why, "cannot reach") })
	p.set(func() { p.listed = ErrNotAsked })
	p.later()
	p.until("no words", func(s homeSeen) bool { return s.Placing.Why == "" })
	p.set(func() { p.listed = nil })
	p.later()
	p.at("allow")
}

// A PC without the folder window, or without a sign-in, says so.
func TestPlaceCannot(t *testing.T) {
	p := newPlaceRig(t, func(_ *placeRig, o *HomeOptions) { o.Pick = nil })
	if code, _ := p.ask("home/folder", `{}`); code != 404 {
		t.Errorf("no window: %d", code)
	}
	p = newPlaceRig(t, func(_ *placeRig, o *HomeOptions) { o.SignIn, o.Repos = nil, nil })
	if code, _ := p.ask("home/folder", `{}`); code != 404 {
		t.Errorf("no sign-in: %d", code)
	}
	if code, _ := p.ask("home/name", `{"name":"Shop"}`); code != 404 {
		t.Errorf("a name without a sign-in: %d", code)
	}
}

// A sign-in for one address lists nothing, and Home does not wait for it.
func TestHomeListsNothing(t *testing.T) {
	p := newPlaceRig(t, nil)
	p.ok("home/get", `{"address":"octo/Broken"}`)
	if s := p.until("the problem", func(s homeSeen) bool { return s.Problem != nil }); s.Listing || s.ReposWhy == "" {
		t.Errorf("after a project that did not open: %+v", s)
	}
}
