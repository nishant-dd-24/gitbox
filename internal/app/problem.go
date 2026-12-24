package app

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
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
	ProblemBehind        = "behind"         // GitHub has newer work: get it first
	ProblemDiverged      = "diverged"       // both sides have new work: combine them
	ProblemLocalChanges  = "local-changes"  // unsaved changes would be overwritten
	ProblemSignIn        = "sign-in"        // GitHub sign-in did not complete
	ProblemExists        = "exists"         // a branch with that name exists
	ProblemCurrent       = "current-branch" // the current branch cannot be deleted
	ProblemUnmerged      = "unmerged"       // the branch has work no other branch has
	ProblemProtected     = "protected"      // GitHub protects the branch
	ProblemNetwork       = "network"        // GitHub was not reached, or did not allow it
	ProblemInUse         = "in-use"         // another program has files open that Git would replace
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
	Step    string // the step that does it, when the kind does not say (Lead)
	Details string
	// Ask is a message that the user can send to whoever can solve it.
	Ask string
	Err error
}

// Steps that lead on after a refusal: an interface offers each as a button.
const (
	StepConnect = "connect" // sign in to GitHub; what was refused goes on then
	StepEditor  = "editor"  // have the editor save its files
	StepGet     = "get"
	StepCombine = "combine"
	StepSettle  = "settle" // choose in the files that hold two versions
	StepSave    = "save"
	StepUpload  = "upload"
	StepAgain   = "again" // the same once more
)

// Lead is the step that solves p, or "" when only its words can help.
// connects is whether an interface can start a sign-in to GitHub here.
func (p *Problem) Lead(connects bool) string {
	if p.Step != "" {
		return p.Step
	}
	switch p.Kind {
	case ProblemSignIn, ProblemNoIdentity:
		if connects {
			return StepConnect
		}
		return StepAgain
	case ProblemEditor:
		return StepEditor
	case ProblemBehind:
		return StepGet
	case ProblemDiverged:
		return StepCombine
	case ProblemConflict:
		return StepSettle
	case ProblemLocalChanges:
		return StepSave
	case ProblemNetwork, ProblemInUse, ProblemChanged, ProblemGit, ProblemNoGit, ProblemSandbox, ProblemUntrusted:
		return StepAgain
	}
	return ""
}

func (p *Problem) Error() string {
	s := p.What
	if p.Details != "" {
		s += " (" + p.Details + ")"
	}
	return s
}

func (p *Problem) Unwrap() error { return p.Err }

func (p *Problem) with(err error, details string) *Problem {
	p.Err, p.Details = err, details
	return p
}

// Explained is an error of a runner that has its own words for the user.
type Explained interface {
	error
	Plain() (what, safe, next string)
}

// InWords is err as a Problem, if it has words of its own.
func InWords(err error) error {
	var plain Explained
	if !errors.As(err, &plain) {
		return err
	}
	p := &Problem{Kind: ProblemInput, Err: err}
	var net interface{ SignIn() bool }
	if errors.As(err, &net) {
		p.Kind, p.Details = ProblemNetwork, err.Error()
		if net.SignIn() {
			p.Kind = ProblemSignIn
		}
	}
	p.What, p.Safe, p.Next = plain.Plain()
	var other interface{ Ask() string }
	if errors.As(err, &other) {
		p.Ask = other.Ask()
	}
	return p
}

// translate turns a runner or helper failure of req into a Problem.
func (a *App) translate(req gitop.Request, err error) error {
	op := req.Op
	var ge *gitop.Error
	var plain Explained
	switch {
	case errors.Is(err, workspace.ErrNone):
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
			if op == gitop.OpForgetKept {
				p.What = "A kept checkpoint changed or is gone since the list was made."
				p.Safe = "Nothing was forgotten."
				p.Next = "List the kept checkpoints again and choose from the new list."
			}
		case gitop.ErrBadRequest:
			p.Kind, p.What = ProblemSandbox, "Gitbox's Git helper refused the request."
			p.Next = "This is a Gitbox bug; please report it with the details."
		case gitop.ErrNoIdentity:
			p.Kind, p.What = ProblemNoIdentity, "Git does not know your name and email, which every checkpoint records."
			p.Safe = "Nothing was saved, and your files are as they were."
			if a.Managed {
				p.Next = "Sign in to GitHub first; looking for new work there asks for it too. Gitbox takes your name from the GitHub account that you sign in with. This PC may be shared, so Gitbox does not take the name that somebody set for it."
				p.Details = "" // Git's advice is to set one for the whole account
				break
			}
			p.Next = `Set them once on this computer, and Gitbox uses them for projects that set none: git config --global user.name "Your Name" && git config --global user.email you@example.com`
		case gitop.ErrNothingToSave:
			p.Kind, p.What = ProblemInput, "Those files have no changes to save."
			switch {
			case op == gitop.OpFinish && ge.Detail == gitop.EmptyAfterSettling:
				p.What = "As the files were settled, nothing changes, so nothing was recorded; it is over."
			case op == gitop.OpFinish || op == gitop.OpAbort:
				p.What = "No combination or undo is in progress."
			case op == gitop.OpRevert:
				p.What = "That checkpoint's changes are already undone here."
			case op == gitop.OpCopy:
				p.What = "That checkpoint's changes are already here."
			case op == gitop.OpRebase:
				p.What = "That is the order they are already in, so nothing changes."
			}
		case gitop.ErrConflict:
			if ge.Detail == gitop.LaterChanges {
				p.Kind, p.What = ProblemInput, "Later checkpoints changed the same lines, so Gitbox cannot undo this one by itself."
				p.Safe, p.Details = "Nothing was changed.", ""
				p.Next = "Change the files as you want them, and save another checkpoint."
				return p
			}
			if op == gitop.OpMerge || op == gitop.OpRevert || op == gitop.OpReset || op == gitop.OpCopy || op == gitop.OpAmend || op == gitop.OpRebase {
				if strings.Contains(ge.Detail, "rebase") {
					return inProgressProblem("Rearranging checkpoints").with(err, ge.Detail)
				}
				if strings.Contains(ge.Detail, "cherry-pick") {
					return inProgressProblem("Copying a checkpoint").with(err, ge.Detail)
				}
				if strings.Contains(ge.Detail, "revert") {
					return inProgressProblem("An undo (revert)").with(err, ge.Detail)
				}
				if strings.Contains(ge.Detail, "combination") {
					return inProgressProblem("A combination").with(err, ge.Detail)
				}
			}
			if op == gitop.OpResolve && strings.HasPrefix(ge.Detail, "cannot hold both") {
				p.Kind, p.What = ProblemConflict, "A file that is not text, or that one side deleted, cannot hold both versions."
				p.Safe = "Nothing was settled."
				p.Next = "Keep your version or theirs."
				return p
			}
			if op == gitop.OpResolve {
				p.Kind, p.What = ProblemConflict, "A file still holds the conflict markers (<<<<<<<, ======= and >>>>>>>)."
				p.Safe = "Nothing was settled."
				p.Next = "Edit it until only the text you want is left, then try again."
				return p
			}
			p.Kind, p.What = ProblemConflict, "Some files still hold two versions from combining work."
			p.Safe = "Nothing has been lost."
			p.Next = "Choose which changes to keep in them first."
			if op == gitop.OpFinish && ge.Detail == gitop.NextConflicts {
				p.What = "That checkpoint is placed, and the next one conflicts too."
				p.Next = "Settle its files the same way, then finish again (or abort to go back to before)."
			}
		case gitop.ErrRejected:
			if req.Lease != "" {
				return changedSinceProblem(req.Branch).with(err, ge.Detail)
			}
			return behindProblem(req.Branch, 0, false).with(err, ge.Detail)
		case gitop.ErrProtected:
			return protectedProblem(req.Branch).with(err, ge.Detail)
		case gitop.ErrDiverged:
			if op == gitop.OpBringBack {
				p.Kind, p.What = ProblemDiverged, "That backup was made before the project's first checkpoint, and there are checkpoints here now."
				p.Safe = "Nothing was changed, and the backup is still on GitHub."
				p.Next = "Look at its branch on GitHub, and copy what you need from there."
				return p
			}
			return divergedProblem(req.Branch).with(err, ge.Detail)
		case gitop.ErrLocalChanges:
			p.Kind, p.What = ProblemLocalChanges, fmt.Sprintf("Git would have to overwrite changes you have not saved to %s.", describe(op))
			p.Safe = "Nothing was changed, and your files are as they were."
			p.Next = "Save a checkpoint of them first, then try again."
			if op == gitop.OpBringBack {
				p.What = "The project has changes of its own that are in no checkpoint."
			}
			if req.Mode == gitop.ResetKeep {
				p.What = "You changed files that this would change too, and your changes are in no checkpoint."
				p.Next = "Undo your changes to them first, or keep the newer version."
				p.Kind = ProblemInput // a checkpoint of them would be in the way too
			}
		case gitop.ErrExists:
			p.Kind, p.What = ProblemExists, fmt.Sprintf("There is already a branch called %s.", req.Branch)
			p.Next = "Switch to it, or choose another name."
		case gitop.ErrCurrent:
			p.Kind, p.What = ProblemCurrent, fmt.Sprintf("You are on %s, so it cannot be deleted.", req.Branch)
			p.Next = "Switch to another branch first."
		case gitop.ErrUnmerged:
			return unmergedProblem(req.Branch, ge.Detail).with(err, "")
		case gitop.ErrIsMerge:
			p.Kind, p.What = ProblemInput, "That checkpoint combined lines of work; choose which one to keep."
			if op == gitop.OpCopy {
				p.What = "That checkpoint combined lines of work; choose the one whose changes to copy."
			}
			if op == gitop.OpRebase {
				p.What = "A checkpoint that combined lines of work is among these, and Gitbox does not rearrange those."
				p.Next = "Choose a later starting point, after the combination."
			}
		case gitop.ErrIgnored:
			p.Kind, p.What = ProblemInput, fmt.Sprintf("%s is a file Git ignores, so no recovery snapshot holds it, and Gitbox does not delete it.", ge.Detail)
			p.Safe = "Nothing was changed."
			p.Next = "Delete it yourself if you are sure, in a session."
			if a.Trusted {
				p.Next = "Delete it yourself if you are sure."
			}
		case gitop.ErrInTheWay:
			p.Kind, p.What = ProblemLocalChanges, fmt.Sprintf("The other version has files where you have your own, which are in no checkpoint: %s.", ge.Detail)
			p.Safe = "Nothing was changed, and your files are as they were."
			p.Next = "Move or rename them, then try again. Git ignores files such as databases, so a checkpoint does not hold them."
		case gitop.ErrInUse:
			p.Kind, p.What = ProblemInUse, fmt.Sprintf("Another program has files open that Git would have to replace: %s.", ge.Detail)
			p.Safe = "Nothing was changed, and your files are as they were."
			p.Next = "Close them there, then try again. A page that is running keeps its database open until you stop it in Visual Studio."
		case gitop.ErrLeftOver:
			p.Kind, p.What = ProblemInUse, fmt.Sprintf("Git did %s, but another program had files open that it could not replace: %s.", describe(op), ge.Detail)
			p.Safe = "Those files still have their earlier contents; a checkpoint of them would undo the newer version."
			p.Next = "Close them in the other program, then discard the changes to them here."
		case gitop.ErrNoUpstream:
			p.Kind, p.What = ProblemInput, "This branch is only on this computer, so there is nothing to get."
			p.Next, p.Step = "Upload it to share it.", StepUpload
		case gitop.ErrTooLarge:
			p.Kind, p.What = ProblemTooLarge, "The answer is too large to show."
			p.Next = "Narrow it down, for example to a few files."
		default:
			p.Kind, p.What = ProblemGit, "Git could not "+describe(op)+"."
			p.Safe = "Gitbox changed none of your files."
			if gitop.Writes(op) {
				p.Safe = "Your files are as they were, and a recovery snapshot was taken before Git ran."
			}
		}
		return p
	case errors.Is(err, auth.ErrDenied), errors.Is(err, auth.ErrExpired), errors.Is(err, auth.ErrNoClient),
		errors.Is(err, auth.ErrNotVisible), errors.Is(err, auth.ErrRateLimited):
		return &Problem{Kind: ProblemSignIn, Err: err, Details: err.Error(),
			What: "Gitbox could not sign in to GitHub to " + describe(op) + ".",
			Safe: "Nothing was uploaded or changed.",
			Next: "Try again, and approve the sign-in on GitHub when asked."}
	case errors.Is(err, gitop.ErrMalformed):
		p := &Problem{Kind: ProblemUntrusted, Err: err, Details: err.Error(),
			What: "Gitbox could not trust Git's answer, so it shows nothing.",
			Next: "The project may contain something unusual; open a session to look at it directly."}
		if a.Trusted {
			p.Next = "The project may contain something unusual; look at it with your own Git."
		}
		return p
	case errors.As(err, &plain):
		return InWords(err)
	default:
		return &Problem{Kind: ProblemSandbox, Err: err, Details: err.Error(),
			What: "Gitbox could not run Git safely for " + describe(op) + ".",
			Safe: "Gitbox changed none of your files."}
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
	case gitop.OpFetch:
		return "check GitHub for new work"
	case gitop.OpPush:
		return "upload"
	case gitop.OpPull:
		return "get the latest"
	case gitop.OpSwitch:
		return "switch branches"
	case gitop.OpDeleteBranch:
		return "delete the branch"
	case gitop.OpMerge:
		return "combine the work"
	case gitop.OpConflict:
		return "show the conflict"
	case gitop.OpResolve:
		return "settle the conflict"
	case gitop.OpFinish:
		return "finish combining"
	case gitop.OpAbort:
		return "go back to before combining"
	case gitop.OpDiscard:
		return "discard the changes"
	case gitop.OpRevert:
		return "undo the checkpoint"
	case gitop.OpReset:
		return "move the branch"
	case gitop.OpAmend:
		return "amend the checkpoint"
	case gitop.OpCopy:
		return "copy the checkpoint"
	case gitop.OpRebase:
		return "rearrange the checkpoints"
	case gitop.OpForgetKept:
		return "forget the kept checkpoints"
	case gitop.OpBringBack:
		return "bring the backup back"
	case opBringFiles:
		return "bring the files back"
	}
	return "do that"
}
