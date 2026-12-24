package app

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// CheckpointPlan is what a checkpoint would record, shown to the user
// before it is saved (addendum §5.1).
type CheckpointPlan struct {
	Reviewed                // the state the review read (Trusted Mode)
	Branch     string       // "" when not on a branch
	Files      []gitop.File // the chosen files
	New        []string     // chosen files Git does not track yet
	Apart      []string     // files left out that belong to a chosen page
	Diff       *gitop.Diff  // the chosen tracked files against the last checkpoint; nil before the first
	Suggestion string       // a message the user can take or change
	Editor     EditorState  // what the editor has not saved, and the checkpoint lacks
	paths      []string     // what the commit records, renames' old paths included
}

// Explain is the plain description of a checkpoint (addendum §5.1).
const ExplainCheckpoint = "A checkpoint saves the chosen files as they are now, so you can always come back to this version. It stays on this computer until you upload it."

// PlanCheckpoint reviews a checkpoint of paths, or of every changed file
// when paths is empty. Nothing is changed.
func (a *App) PlanCheckpoint(ctx context.Context, paths []string) (*CheckpointPlan, error) {
	rv, err := a.review(ctx)
	if err != nil {
		return nil, err
	}
	p, err := a.planCheckpoint(ctx, paths)
	if err == nil {
		p.Editor = a.EditorState(ctx)
	}
	return withReview(p, rv, err)
}

func (a *App) planCheckpoint(ctx context.Context, paths []string) (*CheckpointPlan, error) {
	s, err := a.Status(ctx)
	if err != nil {
		return nil, err
	}
	var conflicts []string
	for _, f := range s.Files {
		if f.Kind == gitop.KindConflict {
			conflicts = append(conflicts, f.Path)
		}
	}
	if len(conflicts) > 0 {
		return nil, conflictProblem(conflicts)
	}
	if err := busy(s); err != nil {
		return nil, err
	}
	byPath := map[string]gitop.File{}
	for _, f := range s.Files {
		byPath[f.Path] = f
	}
	p := &CheckpointPlan{Branch: s.Branch}
	if len(paths) == 0 {
		p.Files = s.Files
	} else {
		seen := map[string]bool{}
		for _, name := range paths {
			f, ok := byPath[name]
			if !ok {
				return nil, &Problem{Kind: ProblemInput, What: fmt.Sprintf("%s has no changes to save.", name),
					Next: "Choose from the changed files."}
			}
			if !seen[name] {
				seen[name] = true
				p.Files = append(p.Files, f)
			}
		}
	}
	p.Apart = LeftOut(s.Files, p.Files)
	if len(p.Files) == 0 {
		pr := &Problem{Kind: ProblemInput, What: "There are no changes to save."}
		if e := a.EditorState(ctx); !e.Clear() {
			pr.Next = strings.Join(e.Words(), " ") + " Save there first."
		}
		return nil, pr
	}
	var tracked []string
	for _, f := range p.Files {
		p.paths = append(p.paths, f.Path)
		if f.Orig != "" {
			p.paths = append(p.paths, f.Orig)
		}
		if f.Kind == gitop.KindUntracked {
			p.New = append(p.New, f.Path)
		} else {
			tracked = append(tracked, f.Path)
			if f.Orig != "" {
				tracked = append(tracked, f.Orig)
			}
		}
	}
	if s.Head != "" && len(tracked) > 0 {
		r, err := a.call(ctx, gitop.Request{Op: gitop.OpDiff, Rev: "HEAD", Paths: tracked}, false)
		if err != nil {
			return nil, err
		}
		p.Diff = r.Diff
	}
	p.Suggestion = a.suggest(p.Files)
	return p, nil
}

// Checkpoint saves the plan's files with message. A recovery snapshot of
// the workspace is taken first (the Runner's write mode).
func (a *App) Checkpoint(ctx context.Context, p *CheckpointPlan, message string) (*gitop.Saved, error) {
	if strings.TrimSpace(message) == "" {
		return nil, &Problem{Kind: ProblemInput, What: "A checkpoint needs a short description of what changed."}
	}
	if len(message) > gitop.MaxMessageBytes || strings.IndexByte(message, 0) >= 0 {
		return nil, &Problem{Kind: ProblemInput, What: "The description is too long or holds characters Git cannot store."}
	}
	if err := a.unchanged(ctx, p.Reviewed); err != nil {
		return nil, err
	}
	if !strings.HasSuffix(message, "\n") {
		message += "\n"
	}
	req := gitop.Request{Op: gitop.OpCommit, Message: message, Paths: p.paths}
	if who := a.identity(); who != nil && who.Valid() {
		req.Identity = who
	}
	r, err := a.call(ctx, req, true)
	if err != nil {
		return nil, err
	}
	return r.Commit, nil
}

func conflictProblem(paths []string) *Problem {
	return &Problem{Kind: ProblemConflict,
		What: fmt.Sprintf("%s still %s two versions from combining work.", plural(len(paths), "file"), map[bool]string{true: "holds", false: "hold"}[len(paths) == 1]),
		Safe: "Nothing has been lost.",
		Next: "Choose which changes to keep in " + strings.Join(paths, ", ") + " first."}
}

// suggest proposes a checkpoint message from what changed.
func (a *App) suggest(files []gitop.File) string {
	if a.Managed {
		return suggestPages(files)
	}
	if len(files) == 1 {
		f := files[0]
		name := path.Base(f.Path)
		switch {
		case f.Kind == gitop.KindRenamed:
			return fmt.Sprintf("Rename %s to %s", path.Base(f.Orig), name)
		case f.Kind == gitop.KindUntracked || f.Index == "A":
			return "Add " + name
		case f.Worktree == "D" || f.Index == "D":
			return "Delete " + name
		}
		return "Update " + name
	}
	added := 0
	for _, f := range files {
		if f.Kind == gitop.KindUntracked || f.Index == "A" {
			added++
		}
	}
	if added == len(files) {
		return fmt.Sprintf("Add %d files", len(files))
	}
	return fmt.Sprintf("Update %d files", len(files))
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}
