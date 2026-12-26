package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/managed"
	"github.com/nishant-dd-24/gitbox/internal/web"
)

// A student's folder becomes a project on GitHub (S-06): it is copied into an
// empty project of GitHub's, and the first version is uploaded.

// atStep hears of the steps on the way to GitHub: "look", "copy N" after the
// file N, "checkpoint" and "upload". Tests cut it there.
var atStep = func(step string) {}

func sourceIn(ctx context.Context, root, folder string) (*managed.Source, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("cannot find the gitbox program: %w", err)
	}
	return managed.LookIn(ctx, root, self, folder)
}

// lookIn looks at the folder that the student chose, for the page.
func lookIn(ctx context.Context, root, folder string) (*web.HomeFolder, error) {
	atStep("look")
	s, err := sourceIn(ctx, root, folder)
	if err != nil {
		return nil, err
	}
	return &web.HomeFolder{Folder: s.Folder, Name: s.Name, Files: s.Files, Bytes: s.Bytes, Solutions: s.Solutions, Project: s.Project,
		Above: s.Above, History: s.History, Ignores: s.Ignores, Secrets: s.Secrets, Large: s.Large, Links: s.Links, Databases: s.Databases,
		Machine: s.Machine, Unsaved: s.Unsaved, Held: s.Held}, nil
}

// lookAgain looks at the folder once more before it is copied: there may be
// new typing in Visual Studio since the page showed it.
func lookAgain(ctx context.Context, root, folder string) (*managed.Source, error) {
	src, err := sourceIn(ctx, root, folder)
	if err != nil {
		return nil, err
	}
	if len(src.Unsaved)+len(src.Held) > 0 {
		return nil, &managed.GiveUp{What: "Visual Studio or another program still has files of this folder open.",
			Safe: "Nothing was copied, and your folder is as it was.",
			Next: "Save everything and close Visual Studio. Then choose the folder again."}
	}
	return src, nil
}

// freeFolder is where a new copy of repo goes: another one of that name may
// be there.
func freeFolder(repo string) (string, error) {
	usual, err := managed.UsualFolder(repo)
	if err != nil {
		return "", err
	}
	folder := usual
	for n := 2; ; n++ {
		if _, err := os.Lstat(folder); errors.Is(err, fs.ErrNotExist) {
			return folder, nil
		}
		folder = fmt.Sprintf("%s-%d", usual, n)
	}
}

// nameOf is a repository's name without its owner.
func nameOf(repo string) string { return repo[strings.Index(repo, "/")+1:] }

// place copies src into repo, which is empty, in a new folder. Home says how
// far it is, and can stop it.
func (s *managedSession) place(ctx context.Context, repo string, src *managed.Source, cfg *config.Config) (*managed.Project, error) {
	folder, err := freeFolder(repo)
	if err != nil {
		return nil, err
	}
	root, err := managed.Root()
	if err != nil {
		return nil, err
	}
	if err := s.connect(ctx, repo, cfg, true); err != nil {
		return nil, err
	}
	if cfg.Auth.ClientID != "" { // the first version needs a name
		if _, err := s.github.SignIn(ctx); err != nil {
			return nil, s.github.Explain(err)
		}
	}
	undo, err := makeParents(folder)
	if err != nil {
		undo()
		return nil, err
	}
	p, err := managed.Bring(ctx, root, repo, folder, src, s.github, func(files int, _ int64) {
		s.home.Count(fmt.Sprintf("Copying %s. %d of %d files.", nameOf(repo), files, src.All))
		atStep(fmt.Sprintf("copy %d", files))
	})
	if p == nil {
		undo()
		return nil, err
	}
	s.home.Doing("Saving the first version.", false)
	return p, err
}

// firstVersion saves everything in the new folder as one checkpoint and
// uploads it. The project is there whatever comes of it, so a failure is for
// its page to tell. The backup waits until this is over.
func (s *managedSession) firstVersion(ctx context.Context, src *managed.Source, home *web.Home) *web.Arrived {
	defer close(s.hold)
	out := &web.Arrived{Name: nameOf(s.Project.Repo), Folder: s.Project.Folder, Old: src.Folder,
		LeftOut: slices.Concat(src.Secrets, src.Large), Databases: src.Databases}
	if err := s.uploadFirst(ctx, src, home); err != nil {
		if !errors.As(app.InWords(err), &out.Problem) {
			out.Problem = &app.Problem{What: "Gitbox could not put your project on GitHub.", Safe: "Your files are in the new folder on this PC.",
				Next: "Open the project and upload it from there.", Details: err.Error()}
		}
		return out
	}
	out.Uploaded = true
	return out
}

func (s *managedSession) uploadFirst(ctx context.Context, src *managed.Source, home *web.Home) error {
	atStep("checkpoint")
	a := s.app()
	plan, err := a.PlanCheckpoint(ctx, nil)
	if err != nil {
		return err
	}
	// The student's own .gitignore can let through what Gitbox's list keeps
	// out, and it counts for more.
	var paths []string
	for _, f := range plan.Files {
		if !slices.Contains(src.Secrets, f.Path) && !slices.Contains(src.Large, f.Path) {
			paths = append(paths, f.Path)
		}
	}
	if len(paths) == 0 {
		return &app.Problem{Kind: app.ProblemInput, What: "There is no file in this folder that can go to GitHub.",
			Safe: "Your files are in the new folder on this PC.", Next: "Add a page to the project. Then save a checkpoint and upload it."}
	}
	if len(paths) < len(plan.Files) {
		if plan, err = a.PlanCheckpoint(ctx, paths); err != nil {
			return err
		}
	}
	saved, err := a.Checkpoint(ctx, plan, "First version of "+filepath.Base(src.Folder))
	if err != nil {
		return err
	}
	home.Doing("Putting it on GitHub.", false)
	atStep("upload")
	up, err := a.PlanUpload(ctx, false)
	if err != nil {
		return err
	}
	if _, err := a.Upload(ctx, up); err != nil {
		return err
	}
	// GitHub is asked, so that the page does not say more than is so.
	if _, err := s.Project.Fetch(ctx, s.github); err != nil {
		return s.github.Explain(err)
	}
	there, err := a.History(ctx, "refs/remotes/origin/main", 1)
	if err != nil {
		return err
	}
	if len(there.Commits) == 0 || there.Commits[0].ID != saved.ID {
		return errors.New("GitHub's main branch is not the first version")
	}
	return nil
}
