package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/web"
)

// webRuntimeBackend marks a runtime directory that belongs to a web
// interface, not to a sandbox, in its session.json.
const webRuntimeBackend = "web-ui"

// webSettings are the ui settings the web interface presents; only
// ui.go reads them from the configuration (D-024).
type webSettings struct {
	level           string
	chosen, explain bool
	save            func(level string) error
	idle            time.Duration // of the sign-in to GitHub, and of a student's page
}

// lineSink keeps what is written to it as lines, and once attached
// passes each new line on.
type lineSink struct {
	mu      sync.Mutex
	partial string
	lines   []string
	to      func(string)
}

func (l *lineSink) Write(b []byte) (int, error) {
	l.mu.Lock()
	s := l.partial + string(b)
	parts := strings.Split(s, "\n")
	l.partial = parts[len(parts)-1]
	var out []string
	for _, p := range parts[:len(parts)-1] {
		if p = strings.TrimPrefix(strings.TrimSpace(p), "gitbox: "); p != "" {
			out = append(out, p)
		}
	}
	to := l.to
	if to == nil {
		l.lines = append(l.lines, out...)
	}
	l.mu.Unlock()
	for _, line := range out {
		if to != nil {
			to(line)
		}
	}
	return len(b), nil
}

// take returns the lines kept so far.
func (l *lineSink) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.lines
	if p := strings.TrimSpace(l.partial); p != "" {
		out = append(out, strings.TrimPrefix(p, "gitbox: "))
		l.partial = ""
	}
	l.lines = nil
	return out
}

func (l *lineSink) attach(to func(string)) {
	l.mu.Lock()
	kept := l.lines
	l.lines, l.to = nil, to
	l.mu.Unlock()
	for _, line := range kept {
		to(line)
	}
}

// serveWeb serves wo to the person at this terminal until ctx ends, and
// waits for the operations under way. Its private directory, with the
// sign-in file, is made in base and removed at the end. started is called
// with the API before the first request. project is what another
// Gitbox finds a student's page by.
func serveWeb(ctx context.Context, opts *Options, env Env, name, base, project string, wo web.Options, notes *lineSink, started func(*web.API)) int {
	// Operations run on their own context: stopping the interface ends
	// them, and waits for their sandboxes to be taken apart.
	opCtx, endOps := context.WithCancel(context.Background())
	api := web.NewAPI(opCtx, wo)
	defer api.Wait()
	defer endOps()
	notes.attach(api.Note)
	started(api)
	p, code := openPage(ctx, opts, env, name, base, pageOptions{managed: wo.Trusted != nil && wo.Trusted.Managed, idle: wo.Idle, since: wo.SinceInput, project: project}, api)
	if p == nil {
		return code
	}
	defer p.remove()
	defer p.srv.Close()
	return p.wait(ctx)
}

// hasPage is whether somebody sees a page that opens here. Tests replace it.
var hasPage = hasDesktop

// pageOptions are how a page of its own is served.
type pageOptions struct {
	project string // what another Gitbox finds this page by; "" is Home
	managed bool   // a student's, who sees no addresses and codes
	idle    time.Duration
	since   func() (time.Duration, error)
}

// webPage is a page that is being served, and its private directory.
type webPage struct {
	env            Env
	managed        bool
	browser        bool // one is opened, now and when the page is asked for again
	rt             *runtimedir.Dir
	srv            *web.Server
	opened, served chan error
	gone           chan struct{} // closed with the page's end
	mu             sync.Mutex
	code           string // the first code, printed with the address
}

// remove takes the private directory away, after the page's end.
func (p *webPage) remove() {
	close(p.gone)
	p.rt.Remove()
}

// openPage serves api at an address of its own and opens a browser there, if
// it may. On failure it has said why, and returns the exit status.
func openPage(ctx context.Context, opts *Options, env Env, name, base string, o pageOptions, api http.Handler) (_ *webPage, code int) {
	fail := func(format string, args ...any) (*webPage, int) {
		sayf(env.Stderr, format, args...)
		return nil, ExitFailure
	}
	id, err := runtimedir.NewSessionID()
	if err != nil {
		return fail("gitbox: %v\n", err)
	}
	p := &webPage{env: env, managed: o.managed, browser: !opts.NoOpen && hasPage(), opened: make(chan error, 2), gone: make(chan struct{}), served: make(chan error, 1)}
	if p.rt, err = runtimedir.Create(base, id); err != nil {
		return fail("gitbox: the web interface's private directory: %v\n", err)
	}
	up := false
	defer func() {
		if !up {
			p.remove()
		}
	}()
	// With the supervisor recorded, --cleanup and the next session remove
	// the directory if this process is killed.
	meta, err := runtimedir.NewMeta(id, "", webRuntimeBackend)
	if err == nil {
		err = p.rt.WriteMeta(meta)
	}
	if err != nil {
		return fail("gitbox: the web interface's private directory: %v\n", err)
	}
	conf := web.Config{
		Port:       opts.UIPort,
		RuntimeDir: p.rt.Path,
		API:        api,
		Idle:       o.idle,
		SinceInput: o.since,
		NewCode:    p.newCode,
	}
	if p.managed {
		conf.Reopen = func(launch string) error {
			if !p.browser {
				return errors.New("no browser")
			}
			return p.show(ctx, launch)
		}
	}
	if p.srv, err = web.Listen(conf); err != nil {
		if errors.Is(err, web.ErrPortInUse) {
			sayf(env.Stderr, "gitbox: the web interface cannot use port %d: something else is listening there. Choose another port with --ui-port, or leave it out to let Gitbox pick a free one.\n", opts.UIPort)
			return nil, ExitUsage
		}
		return fail("gitbox: the web interface did not start: %v\n", err)
	}
	up = true
	if p.managed { // before the browser opens, as somebody may start another one
		p.note(o.project)
	}
	go func() { p.served <- p.srv.Serve() }()
	p.sayStarted(name)
	// The browser opens beside wait's loop, so a slow one never keeps
	// Ctrl-C or the end of the session waiting.
	if p.browser {
		go func(path string) { p.opened <- p.show(ctx, path) }(p.srv.LaunchPath())
	}
	return p, ExitOK
}

// windowAnswers is how long a window of its own may take to show the page. A
// rule of the PC's owner may keep Edge from it, which nobody is told.
var windowAnswers = 20 * time.Second

// show opens the page for the user: a student's in a window of its own, if
// that works, and otherwise in the browser that they use.
func (p *webPage) show(ctx context.Context, launch string) error {
	browser := openBrowser
	if !p.managed || openWindow == nil || openWindow(ctx, launch) != nil {
		return browser(ctx, launch)
	}
	go func() {
		for end := time.Now().Add(windowAnswers); time.Now().Before(end); {
			if p.srv.Entered() {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-p.gone:
				return
			case <-time.After(200 * time.Millisecond):
			}
		}
		if err := browser(ctx, launch); err != nil {
			select {
			case p.opened <- err:
			default: // it is being said already
			}
		}
	}()
	return nil
}

func (p *webPage) newCode(launch, c string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.code == "" {
		p.code = c
		return
	}
	if p.managed {
		sayPageCode(p.env, launch, c)
		return
	}
	sayf(p.env.Stdout, "A new page code: %s (or open %s). It works once, for %d minutes.\n", c, launch, int(web.TokenTTL/time.Minute))
}

func (p *webPage) sayStarted(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.env.Stdout
	if p.managed && p.browser {
		// A student sees GitHub's code at this moment, and no other: the
		// page's own is shown only if no browser opens (UX-06, UX-17).
		sayln(out, "Gitbox is running. You work with it in your browser.")
		sayln(out, "Closing this window closes Gitbox.")
		return
	}
	if p.managed {
		sayf(out, "%s is at http://127.0.0.1:%d/ (on this PC only).\n", name, p.srv.Port())
		sayln(out, "Leave this window open while you work. To finish, press End session on the page.")
		sayPageCode(p.env, p.srv.LaunchPath(), p.code)
		return
	}
	sayf(out, "Gitbox for %s is at http://127.0.0.1:%d/ on this computer only.\n", name, p.srv.Port())
	sayf(out, "To sign in, open this file in a browser on this computer:\n  %s\n", p.srv.LaunchPath())
	sayf(out, "or open the address above and type the page code %s. Either works once, for %d minutes.\n", p.code, int(web.TokenTTL/time.Minute))
	if browserNote != "" {
		sayln(out, browserNote)
	}
	sayln(out, "Press Ctrl-C here to stop the web interface.")
}

// wait is until ctx ends or the page cannot be served any more, and returns
// the exit status.
func (p *webPage) wait(ctx context.Context) int {
	for {
		select {
		case err := <-p.opened:
			if err != nil && p.managed {
				sayf(p.env.Stderr, "gitbox: the browser did not open (%v).\n", err)
				p.mu.Lock()
				code := p.code
				p.mu.Unlock()
				sayf(p.env.Stdout, "Gitbox is at http://127.0.0.1:%d/ (on this PC only).\n", p.srv.Port())
				sayPageCode(p.env, p.srv.LaunchPath(), code)
				showWindow()
			} else if err != nil {
				sayf(p.env.Stderr, "gitbox: could not open a browser (%v); open the file above yourself.\n", err)
			}
		case <-ctx.Done():
			if p.managed {
				sayln(p.env.Stdout, "The page is closed.")
				return ExitOK
			}
			sayln(p.env.Stdout, "The web interface has stopped, and its sign-in file is removed.")
			return ExitOK
		case err := <-p.served:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				sayf(p.env.Stderr, "gitbox: the web interface stopped: %v\n", err)
				return ExitFailure
			}
			return ExitOK
		}
	}
}

// pageFile says, in a page's private folder, where the page is and of which
// project: "" is Home.
const pageFile = "page.json"

type pageNote struct {
	Port    int    `json:"port"`
	Project string `json:"project"`
}

func (p *webPage) note(project string) {
	b, err := json.Marshal(pageNote{p.srv.Port(), project})
	if err == nil {
		tmp := p.rt.Join(pageFile + ".tmp")
		if err = os.WriteFile(tmp, b, 0o600); err == nil {
			err = os.Rename(tmp, p.rt.Join(pageFile))
		}
	}
	if err != nil { // a second start then opens another page
		sayf(p.env.Stderr, "gitbox: %v\n", err)
	}
}

// sayPageCode is the way to the page when no browser opened by itself. It is
// "page code" everywhere, as GitHub's code is on the screen at about the same
// time.
func sayPageCode(env Env, launch, code string) {
	sayf(env.Stdout, "No browser opened? Open this file in one:\n  %s\n", launch)
	sayf(env.Stdout, "or open the address and type the page code %s. Either works once, for %d minutes.\n", code, int(web.TokenTTL/time.Minute))
}
