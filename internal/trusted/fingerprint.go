package trusted

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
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

// maxPackedRefs bounds how much of packed-refs is read.
const maxPackedRefs = 256 << 20

// gitMarkers are the files and directories whose presence (and stat
// data) says an operation is in progress.
var gitMarkers = []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "sequencer"}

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
	h := sha256.New()
	head, err := small(gr, "HEAD", h)
	if err != nil {
		return "", err
	}
	if name, ok := strings.CutPrefix(strings.TrimSpace(head), "ref: "); ok {
		if !validRef(name) {
			return "", fmt.Errorf("%s/HEAD names %q, which Gitbox does not read", r.GitDir, name)
		}
		if _, err := small(gr, name, h); err != nil {
			return "", err
		}
	}
	if err := whole(gr, "packed-refs", h, maxPackedRefs); err != nil {
		return "", err
	}
	if err := index(gr, h); err != nil {
		return "", err
	}
	for _, m := range gitMarkers {
		if err := stamp(gr, m, h); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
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
	h := sha256.New()
	fmt.Fprintf(h, "head %q branch %q upstream %q\n", st.Head, st.Branch, st.Upstream)
	fmt.Fprintf(h, "ongoing %q %q %q %q %q\n", st.Merging, st.Reverting, st.Copying, st.Rearranging, st.Placing)
	files := append([]gitop.File(nil), st.Files...)
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	for _, f := range files {
		fmt.Fprintf(h, "file %q %q %q %q %q\n", f.Path, f.Orig, f.Kind, f.Index, f.Worktree)
		for _, p := range []string{f.Path, f.Orig} {
			if p == "" {
				continue
			}
			if err := stamp(root, strings.TrimSuffix(p, "/"), h); err != nil {
				return "", err
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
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

// stamp writes name's type and stat data, or that it is absent.
func stamp(root *os.Root, name string, h hash.Hash) error {
	fi, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(h, "%q absent\n", name)
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading %s: %w", name, unwrapPath(err))
	}
	var ino uint64
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		ino = st.Ino
	}
	fmt.Fprintf(h, "%q %v %d %d %d\n", name, fi.Mode(), fi.Size(), fi.ModTime().UnixNano(), ino)
	return nil
}

// small writes name's stat data and, when it is a small regular file,
// returns and writes its content.
func small(root *os.Root, name string, h hash.Hash) (string, error) {
	if err := stamp(root, name, h); err != nil {
		return "", err
	}
	f, ok, err := openRegular(root, name)
	if err != nil || !ok {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return "", err
	}
	if len(b) > 4096 {
		return "", fmt.Errorf("%s is larger than Git writes it", name)
	}
	h.Write(b)
	return string(b), nil
}

// whole writes name's stat data and content, up to max bytes.
func whole(root *os.Root, name string, h hash.Hash, max int64) error {
	if err := stamp(root, name, h); err != nil {
		return err
	}
	f, ok, err := openRegular(root, name)
	if err != nil || !ok {
		return err
	}
	defer f.Close()
	n, err := io.Copy(h, io.LimitReader(f, max+1))
	if err != nil {
		return err
	}
	if n > max {
		return fmt.Errorf("%s is larger than %d bytes", name, max)
	}
	return nil
}

// index writes the index's stat data and its trailing checksum, which
// Git rewrites whenever the index changes. With index.skipHash the
// checksum is zero and the stat data alone tells.
func index(root *os.Root, h hash.Hash) error {
	if err := stamp(root, "index", h); err != nil {
		return err
	}
	f, ok, err := openRegular(root, "index")
	if err != nil || !ok {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	tail := min(fi.Size(), 32)
	b := make([]byte, tail)
	if _, err := f.ReadAt(b, fi.Size()-tail); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	h.Write(b)
	return nil
}

// openRegular opens name when it is a regular file, without following a
// symbolic link; ok is false when it is absent or something else.
func openRegular(root *os.Root, name string) (*os.File, bool, error) {
	li, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("reading %s: %w", name, unwrapPath(err))
	}
	if !li.Mode().IsRegular() {
		return nil, false, nil
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("reading %s: %w", name, unwrapPath(err))
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, false, err
	}
	if !fi.Mode().IsRegular() || !os.SameFile(li, fi) {
		f.Close()
		return nil, false, fmt.Errorf("%s changed while it was read", name)
	}
	return f, true, nil
}
