package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// sessionRunner runs each Git operation as its own session (D-053).
type sessionRunner struct {
	p *session.Params
}

func (r *sessionRunner) RunGit(ctx context.Context, c app.Call) ([]byte, error) {
	var out []byte
	p := *r.p
	p.GitOp = &session.GitOp{Name: c.Name, Request: c.Request, Write: c.Write, Network: c.Network, Result: &out}
	code, err := session.Run(ctx, p)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("the Git helper exited with status %d", code)
	}
	return out, nil
}

// runGit implements `gitbox git` (PLAN 13.2).
func runGit(ctx context.Context, opts *Options, cfg *config.Config, env Env) int {
	p, done, code := prepareSession(ctx, opts, cfg, env)
	if p == nil {
		return code
	}
	defer done()
	a := &app.App{Repo: opts.Repo, Runner: &sessionRunner{p: p}, Identity: hostIdentity()}
	if l := openActivity(cfg, opts.Repo, env); l != nil {
		a.Activity, a.RecordFailed = l, activityFailed(env)
	}
	env.quiet = !cfg.UI.Explanations
	return gitActions(ctx, a, opts.Repo, opts.Git, env)
}

// runTrustedGit is `gitbox git --mode trusted PATH OP` (D-071): one
// operation in its own Trusted session.
func runTrustedGit(ctx context.Context, opts *Options, cfg *config.Config, env Env) int {
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, append(hangup(), os.Interrupt, syscall.SIGTERM)...)
	defer signal.Stop(sig)
	s, code := openTrusted(ctx, opts, cfg, env)
	if s == nil {
		return code
	}
	env.quiet = !cfg.UI.Explanations
	code = untilSignal(sig, env, func(env Env) int { return gitActions(ctx, s.app(), s.target(), opts.Git, env) })
	if c := s.close(ctx, true); c >= 0 && code == ExitOK {
		code = c
	}
	return code
}

// hangup is SIGHUP, which a closed terminal sends, unless Gitbox was
// started with it ignored (nohup), which then stays so.
func hangup() []os.Signal {
	if signal.Ignored(syscall.SIGHUP) {
		return nil
	}
	return []os.Signal{syscall.SIGHUP}
}

// untilSignal runs one operation of a Trusted session (PLAN 18.10). On
// SIGINT, SIGTERM or SIGHUP nothing new starts: a question being asked is
// treated as unanswered, and a Git step under way is left to finish,
// since stopping Git part way leaves its lock files and half-done work
// in the user's only copy. The session then ends normally, and the exit
// code is 128 plus the signal's number. A Git step that never finishes
// is ended by its own time limit, or at once by 'gitbox --panic'.
func untilSignal(sig <-chan os.Signal, env Env, op func(Env) int) int {
	in := &stoppableInput{r: env.Stdin}
	env.Stdin = in
	done := make(chan int, 1)
	select {
	case got := <-sig:
		sayf(env.Stderr, "gitbox: stopping (%s): nothing was started.\n", sigName(got))
		return sigCode(got)
	default:
	}
	go func() { done <- op(env) }()
	var got os.Signal
	select {
	case code := <-done:
		return code
	case got = <-sig:
	}
	if in.stop() {
		sayf(env.Stderr, "gitbox: stopping (%s): the question was not answered, so nothing was done.\n", sigName(got))
		// The answer may already be on its way; give the operation a
		// moment to see that it has none.
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		return sigCode(got)
	}
	sayf(env.Stderr, "gitbox: stopping (%s): the Git step under way finishes first, so that it does not leave the repository half done; nothing new starts.\n", sigName(got))
	for told := false; ; {
		select {
		case <-done:
			return sigCode(got)
		case <-sig:
			if !told {
				told = true
				sayln(env.Stderr, "gitbox: still waiting for the Git step to finish. To end Gitbox at once, run 'gitbox --panic' in another terminal.")
			}
		}
	}
}

func sigName(s os.Signal) string {
	switch s {
	case syscall.SIGTERM:
		return "SIGTERM"
	case syscall.SIGHUP:
		return "SIGHUP"
	}
	return "SIGINT"
}

func sigCode(s os.Signal) int {
	if n, ok := s.(syscall.Signal); ok {
		return 128 + int(n)
	}
	return 130
}

// stoppableInput is the terminal's input for one operation. Once stop is
// called, every read ends with no answer, a read already waiting
// included: an answer typed after the signal is not taken.
type stoppableInput struct {
	r       io.Reader
	mu      sync.Mutex
	stopped bool
	waiting int
}

func (s *stoppableInput) Read(p []byte) (int, error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return 0, io.EOF
	}
	s.waiting++
	s.mu.Unlock()
	n, err := s.r.Read(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waiting--
	if s.stopped {
		return 0, io.EOF
	}
	return n, err
}

// stop ends all reading and says whether a read was waiting.
func (s *stoppableInput) stop() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
	return s.waiting > 0
}

// gitActions carries out one `gitbox git` operation with a. repo names
// the workspace, or for Trusted Mode the mode and path, in the commands
// it suggests.
func gitActions(ctx context.Context, a *app.App, repo string, g GitArgs, env Env) int {
	var err error
	switch g.Action {
	case "status":
		var s *gitop.Status
		if s, err = a.Status(ctx); err == nil {
			showStatus(env.Stdout, s)
		}
	case "log":
		limit := g.Limit
		if limit == 0 {
			limit = 20
		}
		var l *gitop.Log
		if l, err = a.History(ctx, g.Rev, limit); err == nil {
			showLog(env.Stdout, l)
		}
	case "branches":
		var b *gitop.Branches
		if b, err = a.Branches(ctx); err == nil {
			showBranches(env.Stdout, b)
		}
	case "save":
		return runSave(ctx, a, g, env)
	case "amend":
		return runAmend(ctx, a, g, repo, env)
	case "copy":
		return runCopy(ctx, a, repo, g, env)
	case "rearrange":
		return runRearrange(ctx, a, repo, g, env)
	case "upload":
		if g.Replace {
			return runReplace(ctx, a, repo, env)
		}
		return runUpload(ctx, a, env)
	case "get":
		return runGet(ctx, a, env)
	case "new-branch":
		var m *gitop.Moved
		if m, err = a.NewBranch(ctx, g.Branch, g.From); err == nil {
			explain(env, env.Stdout, "new-branch")
			sayf(env.Stdout, "Created %s at %s and switched to it. Unsaved changes came along.\n", oneLine(m.Branch), short(m.New))
		}
	case "switch":
		return runSwitch(ctx, a, g.Branch, env)
	case "delete-branch":
		return runDeleteBranch(ctx, a, repo, g.Branch, env)
	case "combine":
		return runCombine(ctx, a, repo, g.Rev, env)
	case "conflicts":
		return runConflicts(ctx, a, repo, g.Paths, env)
	case "resolve":
		return runResolve(ctx, a, repo, g, env)
	case "finish":
		return runFinish(ctx, a, repo, env)
	case "abort":
		return runAbort(ctx, a, env)
	case "discard":
		return runDiscard(ctx, a, g.Paths, env)
	case "revert":
		return runRevert(ctx, a, repo, g, env)
	case "reset":
		return runReset(ctx, a, repo, g, env)
	case "kept":
		return runKept(ctx, a, repo, env)
	case "forget-kept":
		return runForgetKept(ctx, a, repo, g, env)
	case "diff":
		var d *gitop.Diff
		if d, err = a.Changes(ctx, g.Staged, g.Paths); err == nil {
			showDiff(env.Stdout, d, g.Staged)
		}
	}
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	return ExitOK
}

// explain prints the plain explanation of operation id, unless the user
// turned explanations off and it warns of nothing (D-062).
func explain(env Env, w io.Writer, id string) {
	if s := app.Explain(id, !env.quiet); s != "" {
		sayln(w, s)
	}
}

func showProblem(w io.Writer, err error) {
	var p *app.Problem
	if !errors.As(err, &p) {
		sayf(w, "gitbox: %v\n", err)
		return
	}
	sayf(w, "gitbox: %s\n", p.What)
	for _, s := range []string{p.Safe, p.Next} {
		if s != "" {
			sayf(w, "  %s\n", s)
		}
	}
	if p.Details != "" {
		sayf(w, "  details: %s\n", oneLine(p.Details))
	}
}

func showStatus(w io.Writer, s *gitop.Status) {
	switch {
	case s.Branch == "":
		sayf(w, "Not on a branch (at checkpoint %s).\n", short(s.Head))
	case s.Head == "":
		sayf(w, "On branch %s, with no checkpoint yet.\n", oneLine(s.Branch))
	default:
		sayf(w, "On branch %s.\n", oneLine(s.Branch))
	}
	if s.Upstream != "" {
		sayf(w, "Uploads go to %s: %s.\n", oneLine(s.Upstream), app.AheadBehind(s.Ahead, s.Behind))
	}
	if len(s.Files) == 0 {
		sayln(w, "No changes since the last checkpoint.")
		return
	}
	sayf(w, "Changed files (%d):\n", len(s.Files))
	for _, f := range s.Files {
		if f.Kind == gitop.KindRenamed {
			sayf(w, "  %-22s %s -> %s\n", app.FileState(f), oneLine(f.Orig), oneLine(f.Path))
		} else {
			sayf(w, "  %-22s %s\n", app.FileState(f), oneLine(f.Path))
		}
	}
}

func showLog(w io.Writer, l *gitop.Log) {
	if len(l.Commits) == 0 {
		sayln(w, "No checkpoints yet.")
		return
	}
	for _, c := range l.Commits {
		merge := ""
		if len(c.Parents) > 1 {
			merge = " (combines two versions)"
		}
		sayf(w, "%s  %s  %-16s %s%s\n", short(c.ID), time.Unix(c.When, 0).UTC().Format("2006-01-02"),
			oneLine(clip(c.Author, 16)), oneLine(c.Subject), merge)
	}
	if l.More {
		sayln(w, "(older checkpoints not shown; use --limit)")
	}
}

func showBranches(w io.Writer, b *gitop.Branches) {
	var local, remote []gitop.Branch
	for _, br := range b.Branches {
		if br.Remote {
			remote = append(remote, br)
		} else {
			local = append(local, br)
		}
	}
	sayf(w, "Branches on this computer (%d):\n", len(local))
	for _, br := range local {
		mark := " "
		if br.Current {
			mark = "*"
		}
		track := ""
		switch {
		case br.Gone:
			track = fmt.Sprintf("  (was uploaded to %s, which is gone)", oneLine(br.Upstream))
		case br.Upstream != "":
			track = fmt.Sprintf("  -> %s: %s", oneLine(br.Upstream), app.AheadBehind(br.Ahead, br.Behind))
		}
		sayf(w, "%s %s  %s%s\n", mark, oneLine(br.Name), short(br.Head), track)
	}
	if len(remote) > 0 {
		sayf(w, "Branches on GitHub, as last fetched (%d):\n", len(remote))
		for _, br := range remote {
			sayf(w, "  %s  %s\n", oneLine(br.Name), short(br.Head))
		}
	}
}

func showDiff(w io.Writer, d *gitop.Diff, staged bool) {
	if len(d.Files) == 0 {
		if staged {
			sayln(w, "Nothing is staged for the next checkpoint.")
		} else {
			sayln(w, "No changes to tracked files since the last checkpoint.")
		}
		return
	}
	for _, f := range d.Files {
		if f.Binary {
			sayf(w, "  binary     %s\n", oneLine(f.Path))
		} else {
			sayf(w, "  +%-4d -%-4d %s\n", f.Added, f.Deleted, oneLine(f.Path))
		}
	}
	sayln(w)
	sayf(w, "%s", d.Patch)
	if d.Truncated {
		sayf(w, "\n(the changes are longer than %d MiB; the rest is not shown)\n", gitop.MaxPatchBytes>>20)
	}
}

func short(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// oneLine keeps a name from the repository on one line.
func oneLine(s string) string { return textsafe.Line(s, 0) }

// runSave is `gitbox git REPO save`: review, describe, confirm, save
// (addendum §5.1).
func runSave(ctx context.Context, a *app.App, g GitArgs, env Env) int {
	plan, err := a.PlanCheckpoint(ctx, g.Paths)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	w := env.Stdout
	explain(env, w, "save")
	where := "not on a branch"
	if plan.Branch != "" {
		where = "on branch " + oneLine(plan.Branch)
	}
	sayf(w, "\nThe checkpoint will save %s (%s):\n", count(len(plan.Files), "file"), where)
	for _, f := range plan.Files {
		if f.Kind == gitop.KindRenamed {
			sayf(w, "  %-22s %s -> %s\n", app.FileState(f), oneLine(f.Orig), oneLine(f.Path))
		} else {
			sayf(w, "  %-22s %s\n", app.FileState(f), oneLine(f.Path))
		}
	}
	if plan.Diff != nil && len(plan.Diff.Files) > 0 {
		sayln(w, "\nChanges to files Git already tracks:")
		showDiff(w, plan.Diff, false)
	}
	in := bufio.NewReader(env.Stdin)
	message := g.Message
	if message == "" {
		sayf(w, "\nDescribe the checkpoint [%s]: ", oneLine(plan.Suggestion))
		line, err := in.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return ExitFailure
		}
		if message = strings.TrimSpace(line); message == "" {
			message = plan.Suggestion
		}
	}
	sayf(w, "Save this checkpoint as \"%s\"? [y/N] ", oneLine(message))
	line, err := in.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return ExitFailure
	}
	if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
		sayln(env.Stderr, "gitbox: not saved; nothing was changed.")
		return ExitFailure
	}
	saved, err := a.Checkpoint(ctx, plan, message)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	sayf(w, "Saved checkpoint %s. It is on this computer only until you upload it.\n", short(saved.ID))
	return ExitOK
}

// runUpload reviews and uploads the current branch (PLAN 13.4). The plan
// uses GitHub as last fetched, so the user signs in once, for the upload;
// the broker and git refuse it if GitHub has moved since.
func runUpload(ctx context.Context, a *app.App, env Env) int {
	plan, err := a.PlanUpload(ctx, false)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	w := env.Stdout
	explain(env, w, "upload")
	n := count(len(plan.Commits), "checkpoint")
	if plan.More {
		n = "more than " + n
	}
	if plan.New {
		sayf(w, "\n%s is not on GitHub yet; uploading creates it with %s:\n", oneLine(plan.Branch), n)
	} else {
		sayf(w, "\nGitHub (as last checked) is missing %s on %s:\n", n, oneLine(plan.Branch))
	}
	showLog(w, &gitop.Log{Commits: plan.Commits, More: plan.More})
	if plan.Unsaved > 0 {
		sayf(w, "%s not in a checkpoint will stay on this computer.\n", count(plan.Unsaved, "changed file"))
	}
	if !confirm(env, fmt.Sprintf("Upload %s to GitHub?", oneLine(plan.Branch))) {
		sayln(env.Stderr, "gitbox: not uploaded; nothing was changed.")
		return ExitFailure
	}
	m, err := a.Upload(ctx, plan)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	if m.Old == m.New {
		sayf(w, "GitHub already had %s at %s.\n", oneLine(m.Branch), short(m.New))
	} else {
		sayf(w, "Uploaded %s; GitHub now has it at %s.\n", oneLine(m.Branch), short(m.New))
	}
	return ExitOK
}

// runGet gets the latest of the current branch (PLAN 13.4) and lists
// what arrived.
func runGet(ctx context.Context, a *app.App, env Env) int {
	explain(env, env.Stdout, "get")
	m, l, err := a.GetLatestNow(ctx)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	w := env.Stdout
	if m.Old == m.New {
		sayf(w, "\n%s is up to date with GitHub.\n", oneLine(m.Branch))
		return ExitOK
	}
	if l == nil {
		l = &gitop.Log{}
	}
	sayf(w, "\nGot %s on %s:\n", count(len(l.Commits), "new checkpoint"), oneLine(m.Branch))
	showLog(w, l)
	sayln(w, "A recovery snapshot of how things were before is kept (gitbox recover list).")
	return ExitOK
}

// runSwitch switches branches, listing unsaved changes first and asking
// when there are any (addendum §5.4).
func runSwitch(ctx context.Context, a *app.App, branch string, env Env) int {
	plan, err := a.PlanSwitch(ctx, branch)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	w := env.Stdout
	if len(plan.Unsaved) > 0 {
		sayf(w, "%s not in a checkpoint will come with you to %s:\n", count(len(plan.Unsaved), "changed file"), oneLine(branch))
		for _, f := range plan.Unsaved {
			sayf(w, "  %-22s %s\n", app.FileState(f), oneLine(f.Path))
		}
		sayln(w, "To keep them on the branch you are on, save a checkpoint first.")
		if !confirm(env, "Switch to "+oneLine(branch)+" with them?") {
			sayln(env.Stderr, "gitbox: not switched; nothing was changed.")
			return ExitFailure
		}
	}
	m, err := a.Switch(ctx, plan)
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	if plan.FromGitHub {
		sayf(w, "Now on %s at %s, made from GitHub's copy.\n", oneLine(m.Branch), short(m.New))
	} else {
		sayf(w, "Now on %s at %s.\n", oneLine(m.Branch), short(m.New))
	}
	return ExitOK
}

// runDeleteBranch deletes a branch after a yes; a branch with work no
// other branch has also needs its name typed (addendum §7.1).
func runDeleteBranch(ctx context.Context, a *app.App, repo, branch string, env Env) int {
	env.Stdin = bufio.NewReader(env.Stdin) // one reader for both answers
	if !confirm(env, "Delete the branch "+oneLine(branch)+" on this computer? A copy on GitHub is not touched.") {
		sayln(env.Stderr, "gitbox: not deleted; nothing was changed.")
		return ExitFailure
	}
	m, err := a.DeleteBranch(ctx, branch, false)
	var p *app.Problem
	if errors.As(err, &p) && p.Kind == app.ProblemUnmerged {
		sayln(env.Stdout, p.What)
		sayf(env.Stdout, "Type %s to delete it anyway (its last checkpoint is kept): ", oneLine(branch))
		line, rerr := bufio.NewReader(env.Stdin).ReadString('\n')
		if (rerr != nil && !errors.Is(rerr, io.EOF)) || strings.TrimSpace(line) != branch {
			sayln(env.Stderr, "gitbox: not deleted; nothing was changed.")
			return ExitFailure
		}
		m, err = a.DeleteBranch(ctx, branch, true)
	}
	if err != nil {
		showProblem(env.Stderr, err)
		return ExitFailure
	}
	ws := repo
	if ws == "" {
		ws = "default"
	}
	sayf(env.Stdout, "Deleted %s. Its last checkpoint %s is kept; to bring it back: gitbox git %s new-branch %s --from %s\n",
		oneLine(m.Branch), short(m.Old), oneLine(ws), oneLine(m.Branch), m.Old)
	return ExitOK
}

// confirm asks question and says whether the answer was yes. A caller
// that asks more than once makes env.Stdin a *bufio.Reader first, which
// bufio.NewReader then reuses, so no answer is lost in a buffer.
func confirm(env Env, question string) bool {
	sayf(env.Stdout, "%s [y/N] ", question)
	line, err := bufio.NewReader(env.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes"
}

// hostIdentity is the user's name and email from the host's global Git
// configuration: the user's own file, never the workspace (D-022), read
// with no repository in reach. Nil when either is unset or unusable.
func hostIdentity() *gitop.Identity {
	get := func(key string) string {
		c := exec.Command("git", "config", "--global", "--get", key)
		c.Dir = "/"
		c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
		out, err := c.Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	id := &gitop.Identity{Name: get("user.name"), Email: get("user.email")}
	if !id.Valid() {
		return nil
	}
	return id
}
