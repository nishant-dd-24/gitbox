package cli

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/web"
)

// webRuntimeBackend marks a runtime directory that belongs to a web
// interface, not to a sandbox, in its session.json.
const webRuntimeBackend = "web-ui"

// openBrowser opens path in the desktop's browser. Tests replace it.
var openBrowser = func(ctx context.Context, path string) error {
	xdg, err := exec.LookPath("xdg-open")
	if err != nil {
		return errors.New("xdg-open is not installed")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// Only the launch file's path is on the command line, never the
	// token (D-068).
	c := exec.CommandContext(ctx, xdg, path)
	c.Stdin, c.Stdout, c.Stderr = nil, io.Discard, io.Discard
	return c.Run()
}

// hasDesktop reports whether a graphical session is there to open a
// browser in.
func hasDesktop() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

// runWeb implements `gitbox ui --web` (PLAN 16.1, D-032, D-049, D-068):
// a server on 127.0.0.1 that only the person at this terminal can sign
// in to. It runs until ctx ends or the process is interrupted.
func runWeb(ctx context.Context, opts *Options, cfg *config.Config, env Env, api http.Handler) int {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	base, _, err := runtimedir.Base()
	if err != nil {
		sayf(env.Stderr, "gitbox: the web interface needs a private directory in memory for its sign-in file, and none is available: %v\n", err)
		return ExitFailure
	}
	id, err := session.NewID()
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
	name := opts.Repo
	if name == "" {
		name = "default"
	}
	mu.Lock()
	sayf(env.Stdout, "Gitbox for %s is at http://127.0.0.1:%d/ on this computer only.\n", name, srv.Port())
	sayf(env.Stdout, "To sign in, open this file in a browser on this computer:\n  %s\n", srv.LaunchPath())
	sayf(env.Stdout, "or open the address above and type the code %s. Either works once, for %d minutes.\n", code, int(web.TokenTTL/time.Minute))
	sayln(env.Stdout, "Press Ctrl-C here to stop the web interface.")
	mu.Unlock()
	if !opts.NoOpen && hasDesktop() {
		if err := openBrowser(ctx, srv.LaunchPath()); err != nil {
			sayf(env.Stderr, "gitbox: could not open a browser (%v); open the file above yourself.\n", err)
		}
	}
	select {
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
