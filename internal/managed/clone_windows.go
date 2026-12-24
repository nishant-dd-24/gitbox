package managed

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// unfinished is a file in a project's private folder from before the
// files of a download are written until all of them are.
const unfinished = "unfinished"

// Clone downloads repo from GitHub into folder, which must not exist yet.
// When it fails before the first file is written, it leaves nothing.
// Should it be cut off after that, Start writes the rest.
func Clone(ctx context.Context, root, repo, folder string, g *GitHub) (*Project, error) {
	p, err := create(ctx, root, repo, folder, "", func(p *Project) error { return p.fill(ctx, g) })
	if err != nil {
		return nil, g.Explain(err)
	}
	return p, p.finish(ctx)
}

// fill brings the history in and chooses the branch to begin with.
func (p *Project) fill(ctx context.Context, g *GitHub) error {
	head, err := p.Fetch(ctx, g)
	if err != nil {
		return err
	}
	if head == "" {
		// GitHub names no default branch, or one without a commit.
		refs, err := p.tracked(ctx)
		if err != nil {
			return err
		}
		names := slices.Sorted(mapKeys(refs))
		if len(names) == 0 {
			return nil // an empty repository: the first checkpoint begins it
		}
		head = strings.TrimPrefix(names[0], tracking)
		for _, usual := range []string{"master", "main"} {
			if refs[tracking+usual] != "" {
				head = usual
			}
		}
	}
	if err := p.Supported(ctx, tracking+head); err != nil {
		var u *Unsupported
		if errors.As(err, &u) {
			u.Whole = true
		}
		return err
	}
	for _, args := range [][]string{
		{"update-ref", "refs/heads/" + head, tracking + head},
		{"symbolic-ref", "HEAD", "refs/heads/" + head},
		{"config", "branch." + head + ".remote", "origin"},
		{"config", "branch." + head + ".merge", "refs/heads/" + head},
	} {
		if _, err := p.query(ctx, args...); err != nil {
			return err
		}
	}
	return writeNew(filepath.Join(p.dir, unfinished), nil)
}

// finish writes the files of a download, if that is still to be done. A
// file that is there already stays as it is.
func (p *Project) finish(ctx context.Context) error {
	mark := filepath.Join(p.dir, unfinished)
	if _, err := fsafe.Lstat(mark); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	// Left to finish, as every change to the project's files.
	ctx = context.WithoutCancel(ctx)
	if _, err := p.feed(ctx, "", transferLimit, "read-tree", "HEAD"); err != nil {
		return err
	}
	if _, err := p.feed(ctx, "", transferLimit, "checkout-index", "--all", "--index", "--quiet"); err != nil {
		// It ends with an error when some of the files are there already;
		// whether all are is what counts.
		out, err2 := p.query(ctx, "ls-files", "--deleted", "-z")
		if err2 != nil {
			return errors.Join(err, err2)
		}
		if out != "" {
			return err
		}
	}
	return os.Remove(mark)
}

// UsualFolder is where a download goes if nobody says otherwise: where
// Visual Studio keeps its projects.
func UsualFolder(repo string) (string, error) {
	id, err := workspace.ParseID(repo)
	if err != nil {
		return "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "source", "repos", id.Repo), nil
}
