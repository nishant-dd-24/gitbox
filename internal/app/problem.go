package app

import (
	"errors"
	"fmt"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/session"
)

// Problem kinds, so a screen can choose what to offer next.
const (
	ProblemNoWorkspace   = "no-workspace"   // the repository has no workspace yet
	ProblemNotRepository = "not-repository" // the workspace holds no Git project
	ProblemNoGit         = "no-git"         // the sandbox image has no git
	ProblemInput         = "input"          // the user asked for something that does not exist or is not valid
	ProblemTooLarge      = "too-large"      // the answer passed a limit
	ProblemUntrusted     = "untrusted"      // the helper's answer was refused
	ProblemGit           = "git"            // git failed
	ProblemSandbox       = "sandbox"        // the sandbox could not run the operation
	ProblemNoIdentity    = "no-identity"    // Git has no name and email to record
	ProblemConflict      = "conflict"       // unresolved conflicts stop the operation
)

// Problem is a failure in plain language (addendum §9): what happened,
// what it means for the user's work, and what they can do. Details holds
// the technical text for an optional details section; it is untrusted
// and must be escaped when shown.
type Problem struct {
	Kind    string
	What    string // one sentence
	Safe    string // what happened to the user's work, when that matters
	Next    string // what to do
	Details string
	Err     error
}

func (p *Problem) Error() string {
	s := p.What
	if p.Details != "" {
		s += " (" + p.Details + ")"
	}
	return s
}

func (p *Problem) Unwrap() error { return p.Err }

// translate turns a runner or helper failure of op into a Problem.
func (a *App) translate(op string, err error) error {
	var ge *gitop.Error
	switch {
	case errors.Is(err, session.ErrNoWorkspace):
		return &Problem{Kind: ProblemNoWorkspace, Err: err,
			What: fmt.Sprintf("%s has no workspace on this computer yet.", a.repoName()),
			Next: "Open a session for it once; Gitbox downloads the project then."}
	case errors.As(err, &ge):
		p := &Problem{Err: err, Details: ge.Detail}
		switch ge.Kind {
		case gitop.ErrNotRepository:
			p.Kind, p.What = ProblemNotRepository, "This workspace has files but no Git project."
			p.Next = "Open a session and run git init, or clone the project into an empty workspace."
		case gitop.ErrNoGit:
			p.Kind, p.What = ProblemNoGit, "Git is not installed where Gitbox runs it."
			p.Next = "Install git on this computer (or in the container image) and try again."
		case gitop.ErrBadRevision:
			p.Kind, p.What = ProblemInput, "There is no checkpoint or branch with that name."
		case gitop.ErrBadRequest:
			p.Kind, p.What = ProblemSandbox, "Gitbox's Git helper refused the request."
			p.Next = "This is a Gitbox bug; please report it with the details."
		case gitop.ErrNoIdentity:
			p.Kind, p.What = ProblemNoIdentity, "Git does not know your name and email, which every checkpoint records."
			p.Safe = "Nothing was saved, and your files are as they were."
			p.Next = `Set them once on this computer, and Gitbox uses them for projects that set none: git config --global user.name "Your Name" && git config --global user.email you@example.com`
		case gitop.ErrNothingToSave:
			p.Kind, p.What = ProblemInput, "Those files have no changes to save."
		case gitop.ErrConflict:
			p.Kind, p.What = ProblemConflict, "Some files still hold two versions from combining work."
			p.Safe = "Nothing has been lost."
			p.Next = "Choose which changes to keep in them first."
		case gitop.ErrTooLarge:
			p.Kind, p.What = ProblemTooLarge, "The answer is too large to show."
			p.Next = "Narrow it down, for example to a few files."
		default:
			p.Kind, p.What = ProblemGit, "Git could not "+describe(op)+"."
			p.Safe = "Nothing in your workspace was changed by Gitbox."
			if gitop.Writes(op) {
				p.Safe = "Your files are as they were, and a recovery snapshot was taken before Git ran."
			}
		}
		return p
	case errors.Is(err, gitop.ErrMalformed):
		return &Problem{Kind: ProblemUntrusted, Err: err, Details: err.Error(),
			What: "Gitbox could not trust Git's answer, so it shows nothing.",
			Next: "The project may contain something unusual; open a session to look at it directly."}
	default:
		return &Problem{Kind: ProblemSandbox, Err: err, Details: err.Error(),
			What: "Gitbox could not run Git safely for " + describe(op) + ".",
			Safe: "Nothing in your workspace was changed by Gitbox."}
	}
}

func (a *App) repoName() string {
	if a.Repo == "" {
		return "The default workspace"
	}
	return a.Repo
}

func describe(op string) string {
	switch op {
	case gitop.OpStatus:
		return "read the project's state"
	case gitop.OpLog:
		return "read the history"
	case gitop.OpBranches:
		return "list the branches"
	case gitop.OpDiff:
		return "show the changes"
	case gitop.OpCommit:
		return "save the checkpoint"
	}
	return "do that"
}
