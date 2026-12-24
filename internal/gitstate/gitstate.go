// Package gitstate reads the state of a Git repository without running
// Git: whether another program is using it, what is in progress, and a
// digest that changes when the repository does (D-074). Trusted Mode and
// Managed Mode keep the metadata in different places; both ask here.
package gitstate

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// maxPackedRefs bounds how much of packed-refs is read.
const maxPackedRefs = 256 << 20

// markers are the files and directories whose presence (and stat data)
// says an operation is in progress.
var markers = []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "sequencer"}

// State is a digest of the state in the Git directory gr: HEAD, the value
// of the branch it names, packed-refs, the index (its size, inode, mtime
// and trailing checksum), and the operations in progress. Any change to
// one of them changes the digest. It does not cover the working tree:
// Files does, for the files a status lists.
func State(gr *os.Root) (string, error) {
	h := sha256.New()
	head, err := small(gr, "HEAD", h)
	if err != nil {
		return "", err
	}
	if name, ok := strings.CutPrefix(strings.TrimSpace(head), "ref: "); ok {
		if !ValidRef(name) {
			return "", fmt.Errorf("%s/HEAD names %q, which Gitbox does not read", gr.Name(), name)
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
	for _, m := range markers {
		if err := stamp(gr, m, h); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ValidRef says whether name is a full reference name Gitbox writes:
// under refs/, valid for git, and with no part that reads as an option.
func ValidRef(name string) bool {
	rest, ok := strings.CutPrefix(name, "refs/")
	if !ok || !gitop.ValidRefName(rest) {
		return false
	}
	for _, part := range strings.Split(rest, "/") {
		if part == "" || part[0] == '-' || part[0] == '.' {
			return false
		}
	}
	return true
}

// Files is a digest of a status and of the stat data of every file it
// lists in the folder root, read without following a symbolic link: an
// edit to a listed file, a file that starts or stops being listed, and a
// change of branch, commit or operation in progress all change it.
func Files(root *os.Root, st *gitop.Status) (string, error) {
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
	fmt.Fprintf(h, "%q %v %d %d %d\n", name, fi.Mode(), fi.Size(), fi.ModTime().UnixNano(), inode(fi))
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
	f, err := root.OpenFile(name, os.O_RDONLY|openFlags, 0)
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

// lockNames are Git's own lock files at the top of the Git directory.
var lockNames = []string{"index.lock", "HEAD.lock", "ORIG_HEAD.lock", "FETCH_HEAD.lock", "config.lock", "packed-refs.lock", "shallow.lock", "MERGE_HEAD.lock"}

// maxRefEntries bounds the walk of refs/ when looking for lock files.
const maxRefEntries = 100000

// Locks lists Git's lock files present in the repository, relative to
// its Git directory. Gitbox never creates, removes or waits out one: an
// operation that meets one stops and names it (D-074, TR-REPO-006).
func Locks(gitDir string) ([]string, error) {
	var out []string
	for _, n := range lockNames {
		if _, err := os.Lstat(filepath.Join(gitDir, n)); err == nil {
			out = append(out, n)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	seen := 0
	refs := filepath.Join(gitDir, "refs")
	err := filepath.WalkDir(refs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && p == refs {
				return filepath.SkipAll
			}
			return err
		}
		if seen++; seen > maxRefEntries {
			return fmt.Errorf("%s holds more than %d entries", refs, maxRefEntries)
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".lock") {
			rel, _ := filepath.Rel(gitDir, p)
			out = append(out, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// LockedError says which of Git's lock files stopped an operation.
type LockedError struct{ Files []string }

func (e *LockedError) Error() string {
	return fmt.Sprintf("another program is using Git in this repository (%s exists); Gitbox stopped without changing anything. When that program has finished, try again; Gitbox never removes Git's lock files", strings.Join(e.Files, ", "))
}

// CheckLocks returns a *LockedError when any of Git's lock files exist.
func CheckLocks(gitDir string) error {
	l, err := Locks(gitDir)
	if err != nil {
		return err
	}
	if len(l) > 0 {
		return &LockedError{Files: l}
	}
	return nil
}

// operationNames says in plain words what each of Git's in-progress
// markers means.
var operationNames = map[string]string{
	"MERGE_HEAD":       "a merge",
	"CHERRY_PICK_HEAD": "a cherry-pick",
	"REVERT_HEAD":      "a revert",
	"rebase-merge":     "a rebase",
	"rebase-apply":     "a rebase",
	"sequencer":        "a series of cherry-picks or reverts",
}

// InProgress lists, in plain words and without duplicates, the Git
// operations that the repository's Git directory says are unfinished.
// It only looks; it never reads or changes Git's files.
func InProgress(gitDir string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, n := range markers {
		if _, err := os.Lstat(filepath.Join(gitDir, n)); err == nil {
			if w := operationNames[n]; !seen[w] {
				seen[w] = true
				out = append(out, w)
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return out, nil
}

func unwrapPath(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
