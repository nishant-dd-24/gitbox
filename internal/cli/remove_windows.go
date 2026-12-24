package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"sync"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/managed"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// Taking a project off this PC (D-086 t), for the page and as
// `gitbox --destroy`.

// removal is what the interfaces show and do.
func (s *managedSession) removal() *app.RemovalLink {
	if s.Backups == nil {
		return nil
	}
	var mu sync.Mutex
	var seen *managed.Leaving
	var words *app.Removal
	return &app.RemovalLink{
		Look: func(ctx context.Context) (*app.Removal, error) {
			l, err := s.Leaving(ctx)
			if err != nil {
				return nil, app.InWords(err)
			}
			mu.Lock()
			defer mu.Unlock()
			seen = l
			words = &app.Removal{Repo: s.repo, Folder: s.Project.Folder, Editor: visualStudioName,
				Branch: l.Branch, Only: l.Only, Typed: l.Typed, Made: l.Made, Copies: l.Copies}
			return words, nil
		},
		Remove: func(ctx context.Context) error {
			mu.Lock()
			defer mu.Unlock()
			if seen == nil {
				return errors.New("nobody has looked at what a removal takes away")
			}
			// Halfway there is nothing to go back to.
			if err := s.Remove(context.WithoutCancel(ctx), seen); err != nil {
				return app.InWords(err)
			}
			s.mu.Lock()
			s.gone = words.Removed()
			s.mu.Unlock()
			return nil
		},
	}
}

// runManagedDestroy is `gitbox --destroy OWNER/REPO|FOLDER`.
func runManagedDestroy(ctx context.Context, opts *Options, cfg *config.Config, env Env) (code int) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	s, code := openManaged(ctx, opts, cfg, env, stop)
	if s == nil {
		return code
	}
	defer func() {
		if c := s.end(context.WithoutCancel(ctx)); c >= 0 && code == ExitOK {
			code = c
		}
	}()
	fail := func(err error) int {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	link := s.removal()
	if link != nil && s.canSign && s.github.Grant() == nil {
		// Only GitHub can say that it has everything.
		if _, err := s.github.SignIn(ctx); err != nil {
			return fail(app.InWords(s.github.Explain(err)))
		}
	}
	if link == nil {
		_, err := s.Leaving(ctx)
		return fail(app.InWords(err))
	}
	sayln(env.Stdout, "Bringing your work to GitHub, and looking at what is only on this PC…")
	r, err := link.Look(ctx)
	if err != nil {
		return fail(err)
	}
	sayf(env.Stdout, "%s", textsafe.Text(r.Text(), 20000, ""))
	question := "Remove " + s.repo + " from this PC?"
	if r.Risky() {
		question = "Remove " + s.repo + " from this PC, and lose what is listed?"
	}
	if !confirm(env, question) {
		sayln(env.Stdout, "Nothing was removed.")
		return ExitFailure
	}
	if err := link.Remove(ctx); err != nil {
		return fail(err)
	}
	return ExitOK
}
