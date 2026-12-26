package managed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// copying is a file in a project's private folder from before the first
// file of a student's folder is copied until all of them are. It lists what
// is copied. Nobody has been shown a project with it.
const copying = "copying"

// partName is the file that is being copied, beside where it goes.
const partName = ".gitbox-part"

// ErrNotEmpty: the project on GitHub has files, so none can begin it.
var ErrNotEmpty = errors.New("the project on GitHub has files already")

// notEmpty is ErrNotEmpty in words.
type notEmpty struct{ *GiveUp }

func (notEmpty) Unwrap() error { return ErrNotEmpty }

// Bring makes a project of the folder that src describes: a copy of it in
// folder, which must not exist yet, for the empty project repo on GitHub.
// It only reads the student's folder. progress hears how many files and
// bytes are copied, and may be nil. When it fails, or ctx ends, nothing of
// it is left; should it be cut off, Tidy sees to that.
func Bring(ctx context.Context, root, repo, folder string, src *Source, g *GitHub, progress func(files int, bytes int64)) (*Project, error) {
	err := g.with(ctx, false, func(ctx context.Context, c *courier.Client) error {
		there, err := listRefs(ctx, c, fetchService)
		if err != nil {
			return err
		}
		for _, ref := range there.order {
			if strings.HasPrefix(ref, "refs/heads/") && !strings.HasPrefix(ref, recoveryBranches) {
				name := repo[strings.LastIndex(repo, "/")+1:]
				return notEmpty{&GiveUp{name + " on GitHub has files already.", asItWas, "Make a new one there, and leave every box as it is."}}
			}
		}
		return nil
	})
	if err != nil {
		return nil, g.Explain(err)
	}
	return bring(ctx, root, repo, folder, src, progress)
}

func bring(ctx context.Context, root, repo, folder string, src *Source, progress func(int, int64)) (*Project, error) {
	if progress == nil {
		progress = func(int, int64) {}
	}
	p, err := create(ctx, root, repo, folder, "main", func(p *Project) error {
		if err := p.keepOut(slices.Concat(src.Secrets, src.Large)); err != nil {
			return err
		}
		var b strings.Builder
		for _, s := range src.seen {
			b.WriteString(s.line() + "\x00")
		}
		return writeNew(filepath.Join(p.dir, copying), []byte(b.String()))
	})
	if err != nil {
		return nil, err
	}
	lock, _, err := p.Lock()
	if err != nil {
		return nil, err // another Gitbox tidies it away just now
	}
	if err = p.copyOf(ctx, src, progress); err == nil {
		err = os.Remove(filepath.Join(p.dir, copying))
	}
	if err != nil {
		p.abandon(lock) // or the next Tidy
		return nil, err
	}
	return p, lock.Release()
}

// keepOut has Git take no notice of files, given with forward slashes.
func (p *Project) keepOut(files []string) error {
	if len(files) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString(exclude)
	for _, name := range files {
		b.WriteString("/" + pattern(name) + "\n")
	}
	list := filepath.Join(p.GitDir(), "info", "exclude")
	if err := os.Remove(list); err != nil {
		return err
	}
	return writeNew(list, []byte(b.String()))
}

// pattern is name in a list of what Git ignores.
func pattern(name string) string {
	var b strings.Builder
	end := len(strings.TrimRight(name, " "))
	for i, r := range name {
		if strings.ContainsRune(`\*?[]#!`, r) || i >= end {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// copyOf copies what src saw into the project's folder, and makes sure
// that it was still so.
func (p *Project) copyOf(ctx context.Context, src *Source, progress func(int, int64)) error {
	files, bytes := 0, int64(0)
	for _, s := range src.seen {
		if err := ctx.Err(); err != nil {
			return err
		}
		to := filepath.Join(p.Folder, filepath.FromSlash(s.name))
		if s.dir {
			if err := os.Mkdir(to, 0o755); err != nil {
				return cannotCopy(s.name, err)
			}
			continue
		}
		if err := p.copyFile(ctx, src.Folder, s, to); err != nil {
			return err
		}
		files, bytes = files+1, bytes+s.size
		progress(files, bytes)
	}
	again := &look{ctx: ctx, s: &Source{Folder: src.Folder}}
	if err := again.walk("", false); err != nil {
		return err
	}
	if !slices.Equal(again.s.seen, src.seen) {
		return errChanged
	}
	return nil
}

var errChanged = &GiveUp{"Something in the folder changed while Gitbox copied it.", asItWas, "Close Visual Studio, then choose the folder again."}

func cannotCopy(name string, err error) error {
	return &GiveUp{fmt.Sprintf("Gitbox could not copy %s: %v.", name, unwrap(err)), asItWas, "Check that this PC has enough space. Then choose the folder again."}
}

// copyFile copies one file, which gets its name once it is whole.
func (p *Project) copyFile(ctx context.Context, dir string, s seen, to string) error {
	from, err := openShared(filepath.Join(dir, filepath.FromSlash(s.name)))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errChanged
	case errors.Is(err, winsys.ErrorSharingViolation):
		return &GiveUp{"Another program is using " + s.name + ".", asItWas, "Close that program, then choose the folder again."}
	case err != nil:
		return cannotRead(s.name)
	}
	defer from.Close()
	same := func() bool {
		fi, err := from.Stat()
		return err == nil && fi.Size() == s.size && fi.ModTime().UnixNano() == s.time
	}
	if !same() {
		return errChanged
	}
	part := filepath.Join(filepath.Dir(to), partName)
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return cannotCopy(s.name, err)
	}
	r := &reading{ctx: ctx, f: from}
	n, err := io.Copy(f, r)
	if e := f.Close(); err == nil {
		err = e
	}
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case r.err != nil:
		return cannotRead(s.name)
	case err != nil:
		return cannotCopy(s.name, err)
	case n != s.size || !same():
		return errChanged
	}
	if err := os.Chtimes(part, time.Time{}, time.Unix(0, s.time)); err != nil {
		return cannotCopy(s.name, err)
	}
	if err := os.Rename(part, to); err != nil {
		return cannotCopy(s.name, err)
	}
	return nil
}

// reading reads a file until ctx ends, and keeps what went wrong with it
// apart from what goes wrong with the copy.
type reading struct {
	ctx context.Context
	f   *os.File
	err error
}

func (r *reading) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.f.Read(b)
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}

// abandon removes a copy that did not get done, and what Gitbox kept of it,
// and gives lock back. A folder that is not Gitbox's own stays, and so does
// one that somebody works in: they found it in File Explorer.
func (p *Project) abandon(lock *Lock) {
	err := p.CheckFolder()
	if err == nil && !p.used() {
		err = deleteAll(p.Folder)
	}
	lock.Release()
	if err == nil || errors.Is(err, ErrFolderGone) || errors.Is(err, ErrFolderReplaced) {
		p.erase()
	}
}

// line is a file or folder in the list of a copy. A folder's own time is not
// kept.
func (s seen) line() string {
	if s.dir {
		return "folder " + s.name
	}
	return fmt.Sprintf("%d %d %s", s.size, s.time, s.name)
}

// used is whether somebody has worked in a half copy: something is there
// that is not on its list, or not as it was copied. Times alone do not tell,
// as a file that is moved there keeps its old one.
func (p *Project) used() bool {
	b, err := os.ReadFile(filepath.Join(p.dir, copying))
	if err != nil {
		return true
	}
	ours := map[string]bool{}
	for _, l := range strings.Split(string(b), "\x00") {
		ours[l] = true
	}
	err = filepath.WalkDir(p.Folder, func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == p.Folder || !d.IsDir() && d.Name() == partName {
			return err
		}
		fi, err := os.Lstat(name)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(p.Folder, name)
		if err != nil {
			return err
		}
		if !ours[seen{name: filepath.ToSlash(rel), dir: d.IsDir(), size: fi.Size(), time: fi.ModTime().UnixNano()}.line()] {
			return fs.ErrExist
		}
		return nil
	})
	return err != nil
}
