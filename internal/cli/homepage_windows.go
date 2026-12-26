package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/managed"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/version"
	"github.com/nishant-dd-24/gitbox/internal/web"
)

// Gitbox from the Start menu (S-01, S-10): a page with the projects on this
// PC. When one is chosen, its page takes Home's place at the same address.

func runHomePage(ctx context.Context, opts *Options, cfg *config.Config, path string, env Env, stop func()) int {
	base, code := pageBase(env)
	if base == "" {
		return code
	}
	if !opts.NoOpen && hasPage() && showPage(ctx, base, "") == nil {
		sayln(env.Stdout, "Gitbox is open already; its page is shown again.")
		env.seen()
		return ExitOK
	}
	root, err := managed.Root()
	if err != nil {
		sayf(env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
		return ExitFailure
	}
	set := webSettingsOf(cfg, path)
	in := newHomeSignIn(cfg, env, stop)
	ho := web.HomeOptions{
		Version: version.String(),
		Rows:    func() ([]web.HomeRow, error) { return homeRows(root) },
		Look: func(ctx context.Context, r web.HomeRow, account string) web.HomeRow {
			return lookAt(ctx, root, r, account)
		},
		Repo:   repoIn,
		Show:   func(ctx context.Context, id string) error { return showPage(ctx, base, id) },
		Browse: openGitHub,
		End:    env.byPage(stop),
	}
	if cfg.Auth.ClientID != "" {
		ho.SignIn, ho.Later, ho.SignOut, ho.Repos = in.signIn, in.later, in.signOut, in.list
		ho.LookIn = func(ctx context.Context, folder string) (*web.HomeFolder, error) { return lookIn(ctx, root, folder) }
		ho.HasFiles = func(err error) bool { return errors.Is(err, managed.ErrNotEmpty) }
		ho.Visit, ho.App = visitGitHub(cfg.Auth.App), cfg.Auth.App
		if canPick() {
			ho.Pick = pickFolder
		}
	}
	home := web.NewHome(ctx, ho)
	defer home.Wait()
	in.begin(home)
	defer in.end()
	idle, since := pageIdle(set)
	p, code := openPage(ctx, opts, env, "Gitbox", base, pageOptions{managed: true, idle: idle, since: since}, home)
	if p == nil {
		stop()
		return code
	}
	defer p.remove()
	defer p.srv.Close()
	ended := make(chan int, 1)
	go func() { ended <- p.wait(ctx) }()
	for {
		select {
		case code := <-ended:
			stop()
			return code
		case c := <-home.Chosen():
			home.Still()
			// What opening says is for the page, not for the window.
			notes := &lineSink{}
			quiet := Env{Stdin: strings.NewReader(""), Stdout: notes, Stderr: notes, told: env.told}
			o := *opts
			o.Repo, o.TrustedPath = c.Repo, ""
			if c.ID != "" {
				chosen, err := managed.Find(root, c.ID)
				if err != nil {
					home.Failed(err)
					continue
				}
				o.TrustedPath = chosen.Folder
			}
			var src *managed.Source
			var s *managedSession
			var err error // of this choice alone
			if c.Folder != "" {
				src, err = lookAgain(c.Ctx, root, c.Folder)
			}
			if err == nil {
				s, err = openProject(c.Ctx, &o, cfg, quiet, stop, in, src)
			}
			if s == nil {
				var some *partly
				if c.Ctx.Err() != nil && !errors.As(err, &some) {
					err = nil // the user stopped it
				}
				home.Failed(err)
				continue
			}
			p.note(s.Project.ID)
			return s.during(ctx, env, func() int {
				if src != nil {
					s.arrived = s.firstVersion(ctx, src, home)
				}
				return s.takeOver(ctx, stop, p, home, ended, set, notes)
			})
		}
	}
}

// takeOver puts the project's page in the place of Home's, until it ends.
func (s *managedSession) takeOver(ctx context.Context, stop func(), p *webPage, home *web.Home, ended <-chan int, set webSettings, notes *lineSink) int {
	opCtx, endOps := context.WithCancel(context.Background())
	wo, started := s.page(ctx, stop, set, notes)
	api := web.NewAPI(opCtx, wo)
	defer api.Wait()
	defer endOps()
	notes.attach(api.Note)
	started(api)
	p.srv.SetAPI(api)
	home.Opened()
	code := <-ended
	p.srv.Close() // before the session's end, as nothing answers after it
	return code
}

// homeRows are the projects on this PC, before anything is read of them.
func homeRows(root string) ([]web.HomeRow, error) {
	managed.Tidy(root)
	all, _, err := managed.List(root)
	if err != nil {
		return nil, err
	}
	count := map[string]int{}
	name := func(p *managed.Project) string { return nameOf(p.Repo) }
	for _, p := range all {
		count[strings.ToLower(name(p))]++
	}
	var out []web.HomeRow
	for _, p := range all {
		r := web.HomeRow{ID: p.ID, Repo: p.Repo, Name: name(p), State: web.HomeReading}
		if count[strings.ToLower(r.Name)] > 1 {
			r.Where = p.Folder
		}
		out = append(out, r)
	}
	return out, nil
}

// lookAt reads one project, which changes nothing.
func lookAt(ctx context.Context, root string, r web.HomeRow, account string) web.HomeRow {
	p, err := managed.Find(root, r.ID)
	if err != nil {
		r.State, r.Words = web.HomeBroken, "Gitbox cannot read what it kept about this project. The project's own files are as they were."
		return r
	}
	switch err := p.CheckFolder(); {
	case errors.Is(err, managed.ErrFolderGone):
		r.State, r.Words = web.HomeGone, "Its folder is not on this PC any more. Gitbox still has copies of its files."
		return r
	case err != nil:
		r.State, r.Words = web.HomeBroken, "Gitbox could not look at it: "+app.Student(err.Error())+"."
		return r
	}
	st, err := p.Standing(ctx)
	if err != nil {
		// It can be opened all the same, which says more.
		r.State, r.Words = web.HomeReady, "Gitbox could not look at it: "+app.Student(err.Error())+"."
		return r
	}
	r.State, r.Words = web.HomeReady, app.Student(strings.Join(standingWords(p, st, time.Now()), " "))
	if st.Open {
		r.State = web.HomeOpen
	}
	r.Mine = account != "" && p.Account != nil && strings.EqualFold(p.Account.Login, account)
	return r
}

// ---- The page of another Gitbox (S-10). ----

var errNoPage = errors.New("no Gitbox shows that")

// showPage has the Gitbox that shows project, or Home for "", open its page
// again in a browser. It is asked as its own page would ask, and says no more
// to this one than to any program: a window opens, or it does not.
func showPage(ctx context.Context, base, project string) error {
	ids, err := runtimedir.List(base)
	if err != nil {
		return err
	}
	for _, id := range ids {
		m, err := runtimedir.ReadMeta(base, id)
		if err != nil || m.Backend != webRuntimeBackend || !m.SupervisorAlive() {
			continue
		}
		var n pageNote
		b, err := os.ReadFile(filepath.Join(base, id, pageFile))
		if err != nil || json.Unmarshal(b, &n) != nil || n.Project != project || n.Port <= 0 || n.Port > 65535 {
			continue
		}
		if err := askForPage(ctx, n.Port); err != nil {
			return err
		}
		return nil
	}
	return errNoPage
}

// pageAnswers is how long another Gitbox may take to open its page.
var pageAnswers = 5 * time.Second

func askForPage(ctx context.Context, port int) error {
	ctx, cancel := context.WithTimeout(ctx, pageAnswers)
	defer cancel()
	origin := "http://127.0.0.1:" + strconv.Itoa(port)
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/reopen", nil)
	if err != nil {
		return err
	}
	r.Header.Set("Origin", origin)
	c := http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Do(r)
	if err != nil {
		return err
	}
	res.Body.Close()
	if to := res.Header.Get("Location"); res.StatusCode != http.StatusSeeOther || !strings.HasSuffix(to, "?opened") {
		return fmt.Errorf("the other Gitbox opened no page (%d)", res.StatusCode)
	}
	return nil
}
