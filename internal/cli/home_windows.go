package cli

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/managed"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// runManagedHome is `gitbox` alone, which the Start menu runs: it shows the
// projects on this PC and asks which one to open. Whoever sits here may
// not be who used the PC last, so none is opened unasked (WINDOWS.md §10,
// S5).
//
// On a page, unless somebody wants another interface or none can be seen
// (S-01).
func runManagedHome(ctx context.Context, opts *Options, cfg *config.Config, env Env) int {
	if homeOnPage(opts, cfg) {
		path, err := settingsPath(opts)
		if err != nil {
			sayf(env.Stderr, "gitbox: %v\n", err)
			return ExitGitbox
		}
		ctx, stop := signal.NotifyContext(ctx, stopSignals...)
		defer stop()
		return runHomePage(ctx, opts, cfg, path, env, stop)
	}
	in, _ := terminalOf(env)
	if in == nil && !askAnyway {
		sayln(env.Stderr, "gitbox: name a project: OWNER/REPO, or the folder it is in. 'gitbox --list' shows those on this PC.")
		return ExitUsage
	}
	r := bufio.NewReader(env.Stdin)
	root, err := managed.Root()
	var all []*managed.Project
	if err == nil {
		managed.Tidy(root)
		all, _, err = managed.List(root)
	}
	if err != nil {
		sayf(env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 500))
		return ExitFailure
	}
	var here []*managed.Project
	for _, p := range all {
		if p.CheckFolder() == nil {
			here = append(here, p)
		}
	}
	if len(here) > 0 {
		sayf(env.Stdout, "Projects on this PC:\n\n")
	}
	for i, p := range here {
		sayf(env.Stdout, "%3d. %s  %s\n", i+1, p.Repo, textsafe.Line(p.Folder, 0))
		for _, l := range standing(p) {
			sayf(env.Stdout, "     %s\n", textsafe.Line(l, 600))
		}
	}
	if len(here) > 0 {
		sayln(env.Stdout, "\nType the number of yours. For a project that is not here, type OWNER/REPO or its address on GitHub.")
	} else {
		sayln(env.Stdout, "No projects on this PC yet. Type OWNER/REPO, or the project's address on GitHub, to download it.")
	}
	stopped := make(chan os.Signal, 1)
	signal.Notify(stopped, os.Interrupt)
	defer signal.Stop(stopped)
	for {
		sayf(env.Stdout, "Project: ")
		line, err, over := askLine(r, stopped)
		if over {
			sayln(env.Stdout, "\n"+cancelled)
			return ExitOK
		}
		line = strings.TrimSpace(line)
		if line == "" {
			if err != nil && err != io.EOF {
				sayf(env.Stderr, "gitbox: %s\n", textsafe.Line(err.Error(), 300))
			}
			sayln(env.Stdout, "Nothing was opened.")
			return ExitOK
		}
		if n, e := strconv.Atoi(line); e == nil && n >= 1 && n <= len(here) {
			opts.TrustedPath = here[n-1].Folder
			break
		}
		if repo := repoIn(line); repo != "" {
			opts.Repo = repo
			break
		}
		sayln(env.Stdout, "That is neither a number from the list nor OWNER/REPO, such as octo/StudentWeb.")
		if err != nil {
			return ExitUsage
		}
	}
	if _, isFile := env.Stdin.(*os.File); !isFile {
		env.Stdin = r // what is typed next must not be lost
	}
	return runManagedUI(ctx, opts, cfg, env)
}

// cancelled is what Ctrl-C gets before anything was done (UX-42).
const cancelled = "Cancelled. Nothing was changed."

// askLine reads a line, unless Ctrl-C comes first. Windows ends the reading
// too then, a moment before or after the signal.
func askLine(r *bufio.Reader, stopped <-chan os.Signal) (line string, err error, over bool) {
	type answer struct {
		line string
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		l, err := r.ReadString('\n')
		got <- answer{l, err}
	}()
	select {
	case <-stopped:
		return "", nil, true
	case a := <-got:
		if a.err != nil {
			select {
			case <-stopped:
				return "", nil, true
			case <-time.After(200 * time.Millisecond):
			}
		}
		return a.line, a.err, false
	}
}

// askAnyway: tests have no terminal.
var askAnyway = false

// repoIn is the OWNER/REPO in what the user typed or pasted, or "".
func repoIn(s string) string {
	s = strings.TrimSuffix(strings.Trim(s, `"`), "/")
	for _, p := range []string{"https://github.com/", "http://github.com/", "github.com/", "git@github.com:"} {
		if len(s) > len(p) && strings.EqualFold(s[:len(p)], p) {
			// .../OWNER/REPO/tree/main is what the address bar has.
			f := strings.Split(s[len(p):], "/")
			if len(f) < 2 {
				return ""
			}
			s = f[0] + "/" + f[1]
			break
		}
	}
	s = strings.TrimSuffix(s, ".git")
	if strings.ContainsAny(s, `\:`) || filepath.IsAbs(s) || !ownerRepoRE.MatchString(s) {
		return ""
	}
	return s
}
