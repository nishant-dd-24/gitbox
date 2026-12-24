package app

import (
	"context"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// CopyLink are the recovery copies as an interface uses them to bring files
// back into the project (Managed Mode). Nil where that cannot be done.
type CopyLink struct {
	// Before is the copy of how things were before the last change, or "".
	Before func() string
	// Look says how the files stand that were chosen when a copy was made.
	Look func(ctx context.Context, id string) ([]CopyFile, error)
	// Bring brings them back. over are changed files to write over, and
	// leave are files to leave as they are; a changed one in neither ends it
	// before anything is done. It returns the files that are another now.
	Bring func(ctx context.Context, id string, over, leave []string) ([]string, error)
}

// CopyFile is a file that was chosen when a copy was made.
type CopyFile struct {
	Path string
	// Same: it is as in the copy. Changed: somebody changed it since, so it
	// has to be said which one to keep. There is whether there is a file now,
	// and Had whether there was one then.
	Same, Changed, There, Had bool
	Missing                   string // why the copy does not have it
}

// FilesFrom says how the files stand that were chosen when the copy id was
// made.
func (a *App) FilesFrom(ctx context.Context, id string) ([]CopyFile, error) {
	fs, err := a.Copies.Look(ctx, id)
	if err != nil {
		return nil, a.translate(gitop.Request{Op: opBringFiles}, err)
	}
	return fs, nil
}

// opBringFiles is no request of Git's.
const opBringFiles = "bring-files"

// BringFiles brings the files back that were chosen when the copy id was
// made.
func (a *App) BringFiles(ctx context.Context, id string, over, leave []string) ([]string, error) {
	req := gitop.Request{Op: opBringFiles}
	st, err := a.Status(ctx)
	if err != nil {
		return nil, err
	}
	if err := busy(st); err != nil {
		return nil, err
	}
	if err := a.editorReady(ctx, req); err != nil {
		return nil, err
	}
	files, err := a.Copies.Bring(ctx, id, over, leave)
	if err != nil {
		return nil, a.translate(req, err)
	}
	if len(files) > 0 {
		a.add(activity.Entry{Op: opBringFiles, Summary: "Brought back " + count(len(files), "file") + ".", Branch: st.Branch, Files: files,
			Where: activity.Local, Reversible: activity.Reversible, Undo: "The recovery copy made first holds the files as they were."})
	}
	return files, nil
}

// CopyBefore is the copy of how things were before the last change, or "".
func (a *App) CopyBefore() string {
	if a.Copies == nil {
		return ""
	}
	return a.Copies.Before()
}
