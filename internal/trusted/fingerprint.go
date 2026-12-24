//go:build !windows

package trusted

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/gitstate"
)

// Change detection (D-074, TRUSTED-MODE §3, TR-REPO-004/005). In Trusted
// Mode the user's own programs change the repository at any moment, so
// every reviewed plan carries the state it was made from, and a plan
// whose repository has changed since is refused. The state is read on
// the host without running Git, from inside the opened folder: no
// symbolic link is followed out of it, and none inside .git is read.
// This narrows the race between a review and its operation; it cannot
// close it, because nothing stops another program between the check and
// Git's own work.

// ErrReplaced marks a repository folder that is no longer the one opened.
var ErrReplaced = errors.New("the repository's folder was moved or replaced after Gitbox opened it")

// State is a digest of the repository's Git state: HEAD, the value of
// the branch it names, packed-refs, the index (its size, inode, mtime
// and trailing checksum), and the operations in progress. Any change to
// one of them changes the digest. It does not cover the working tree:
// Files does, for the files a status lists.
func (r *Repo) State() (string, error) {
	root, err := r.root()
	if err != nil {
		return "", err
	}
	defer root.Close()
	gr, err := root.OpenRoot(".git")
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", r.GitDir, err)
	}
	defer gr.Close()
	return gitstate.State(gr)
}

// Files is a digest of a status and of the stat data of every file it
// lists, read without following a symbolic link: an edit to a listed
// file, a file that starts or stops being listed, and a change of
// branch, commit or operation in progress all change it.
func (r *Repo) Files(st *gitop.Status) (string, error) {
	root, err := r.root()
	if err != nil {
		return "", err
	}
	defer root.Close()
	return gitstate.Files(root, st)
}

// root opens the repository's folder and checks that it is still the
// one opened.
func (r *Repo) root() (*os.Root, error) {
	root, err := os.OpenRoot(r.Path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrReplaced, unwrapPath(err))
	}
	fi, err := root.Stat(".")
	if err != nil {
		root.Close()
		return nil, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Dev) != r.Dev || st.Ino != r.Ino {
		root.Close()
		return nil, ErrReplaced
	}
	return root, nil
}
