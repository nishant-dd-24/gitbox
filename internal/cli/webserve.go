package cli

import (
	"context"
	"errors"
	"net/http"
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
// with the API before the first request.
func serveWeb(ctx context.Context, opts *Options, env Env, name, base string, wo web.Options, notes *lineSink, started func(*web.API)) int {
	id, err := runtimedir.NewSessionID()
	if err != nil {
		sayf(env.Stderr, "gitbox: %v\n", err)
		return ExitFailure
	}
	rt, err := runtimedir.Create(base, id)
	if err != nil {
		sayf(env.Stderr, "gitbox: the web interface's private directory: %v\n", err)
		return ExitFailure
	}
	defer rt.Remove()
	// With the supervisor recorded, --cleanup and the next session remove
	// the directory if this process is killed.
	meta, err := runtimedir.NewMeta(id, "", webRuntimeBackend)
	if err == nil {
		err = rt.WriteMeta(meta)
	}
	if err != nil {
		sayf(env.Stderr, "gitbox: the web interface's private directory: %v\n", err)
		return ExitFailure
	}
	// Operations run on their own context: stopping the interface ends
	// them, and waits for their sandboxes to be taken apart.
	opCtx, endOps := context.WithCancel(context.Background())
	api := web.NewAPI(opCtx, wo)
	defer api.Wait()
	defer endOps()
	notes.attach(api.Note)
	started(api)
	var mu sync.Mutex
	code := "" // the first code, printed with the address below
	srv, err := web.Listen(web.Config{
		Port:       opts.UIPort,
		RuntimeDir: rt.Path,
		API:        api,
		NewCode: func(launch, c string) {
			mu.Lock()
			defer mu.Unlock()
			if code == "" {
				code = c
				return
			}
			sayf(env.Stdout, "A new sign-in code: %s (or open %s). It works once, for %d minutes.\n", c, launch, int(web.TokenTTL/time.Minute))
		},
	})
	if err != nil {
		if errors.Is(err, web.ErrPortInUse) {
			sayf(env.Stderr, "gitbox: the web interface cannot use port %d: something else is listening there. Choose another port with --ui-port, or leave it out to let Gitbox pick a free one.\n", opts.UIPort)
			return ExitUsage
		}
		sayf(env.Stderr, "gitbox: the web interface did not start: %v\n", err)
		return ExitFailure
	}
	defer srv.Close()
	served := make(chan error, 1)
	go func() { served <- srv.Serve() }()
	mu.Lock()
	sayf(env.Stdout, "Gitbox for %s is at http://127.0.0.1:%d/ on this computer only.\n", name, srv.Port())
	sayf(env.Stdout, "To sign in, open this file in a browser on this computer:\n  %s\n", srv.LaunchPath())
	sayf(env.Stdout, "or open the address above and type the code %s. Either works once, for %d minutes.\n", code, int(web.TokenTTL/time.Minute))
	if browserNote != "" {
		sayln(env.Stdout, browserNote)
	}
	sayln(env.Stdout, "Press Ctrl-C here to stop the web interface.")
	mu.Unlock()
	// The browser opens beside the loop below, so a slow one never keeps
	// Ctrl-C or the end of the session waiting.
	opened := make(chan error, 1)
	if !opts.NoOpen && hasDesktop() {
		go func(open func(context.Context, string) error, path string) { opened <- open(ctx, path) }(openBrowser, srv.LaunchPath())
	}
	for {
		select {
		case err := <-opened:
			if err != nil {
				sayf(env.Stderr, "gitbox: could not open a browser (%v); open the file above yourself.\n", err)
			}
		case <-ctx.Done():
			sayln(env.Stdout, "The web interface has stopped, and its sign-in file is removed.")
			return ExitOK
		case err := <-served:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				sayf(env.Stderr, "gitbox: the web interface stopped: %v\n", err)
				return ExitFailure
			}
			return ExitOK
		}
	}
}
