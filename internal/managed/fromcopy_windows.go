package managed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// Bringing chosen files back from a recovery copy into the project, such as
// after an undo that was a mistake.

// CopyFile is a file that was chosen for what a copy was made before.
type CopyFile struct {
	Path string
	// Same: it is as in the copy, so there is nothing to bring back.
	Same bool
	// Changed: it is neither as in the copy nor as the undo left it, so
	// somebody has to say which one to keep. There says whether there is a
	// file now, and Had whether there was one then.
	Changed    bool
	There, Had bool
	Missing    string // why the copy does not have it

	entry *recovery.Entry
}

var errNoCopyFiles = &GiveUp{What: "That copy is not there any more.", Safe: "Nothing was changed.", Next: "Look at the copies in History."}

// FromCopy says how the files stand that were chosen when the copy id was
// made.
func (s *Session) FromCopy(ctx context.Context, id string) ([]CopyFile, error) {
	i, err := s.Copies.Store.Find(id)
	if err != nil || i == nil || i.Status != recovery.StatusOK || len(i.Manifest.Chosen) == 0 {
		return nil, errNoCopyFiles
	}
	m, p := i.Manifest, s.Project
	if err := p.free(m.Chosen); err != nil {
		return nil, err
	}
	held := map[string]*recovery.Entry{}
	for n := range m.Files {
		held[winsys.UpperName(m.Files[n].Path)] = &m.Files[n]
	}
	left := map[string]string{}
	for _, k := range m.Skipped {
		left[winsys.UpperName(k.Path)] = k.Reason
	}
	var out []CopyFile
	for _, name := range m.Chosen {
		f := CopyFile{Path: name, entry: held[winsys.UpperName(name)]}
		f.Had, f.Missing = f.entry != nil, left[winsys.UpperName(name)]
		if f.Had && f.entry.Type != "file" {
			f.Missing = "it was a link"
		}
		now, there, err := p.read(name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		f.There = there
		if f.Missing != "" {
			out = append(out, f)
			continue
		}
		f.Same = !there && !f.Had
		if there && f.Had && int64(len(now)) == f.entry.Size {
			then, err := s.Copies.text(f.entry)
			if err != nil {
				return nil, err
			}
			f.Same = string(then) == string(now)
		}
		if !f.Same {
			// What an undo leaves is what the checkpoint of then has.
			base := ""
			if m.BaseCommit != "" {
				base, _ = p.rev(ctx, m.BaseCommit+":"+name) // "" where it has none
			}
			is := ""
			if there {
				if is, err = p.blobOf(ctx, name, now); err != nil {
					return nil, err
				}
			}
			f.Changed = is != base
		}
		out = append(out, f)
	}
	return out, nil
}

// BringFiles brings the files back that were chosen when the copy id was
// made: those that were there are written, and those that were not are
// deleted. over are changed ones to write over, and leave are files to leave
// as they are. A changed file that is in neither ends it, before anything is
// done. It returns the files that are another now.
func (s *Session) BringFiles(ctx context.Context, id string, over, leave []string) ([]string, error) {
	s.Runner.writing.Lock()
	defer s.Runner.writing.Unlock()
	if s.Runner.over {
		return nil, ErrEnded
	}
	fs, err := s.FromCopy(ctx, id)
	if err != nil {
		return nil, err
	}
	in := func(list []string, name string) bool {
		for _, l := range list {
			if l == name {
				return true
			}
		}
		return false
	}
	var ws []written
	var done []string
	for _, f := range fs {
		switch {
		case f.Same || f.Missing != "" || in(leave, f.Path):
			continue
		case f.Changed && !in(over, f.Path):
			return nil, &GiveUp{What: f.Path + " was changed just now.", Safe: "Nothing was brought back.", Next: "Look again."}
		}
		w := written{name: f.Path, gone: !f.Had}
		if f.Had {
			if w.text, err = s.Copies.text(f.entry); err != nil {
				return nil, err
			}
		}
		ws, done = append(ws, w), append(done, f.Path)
	}
	if len(ws) == 0 {
		return nil, nil
	}
	if err := s.Copies.BeforeWrite(ctx, "bring-files", done); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoCopy, err)
	}
	if err := s.Project.replaceFiles(ws); err != nil {
		return nil, err
	}
	if s.Runner.After != nil {
		s.Runner.After()
	}
	return done, nil
}

// text is what the copies have of e, all of it.
func (c *Copies) text(e *recovery.Entry) ([]byte, error) {
	b, ok, err := c.Store.ReadBlob(e, recovery.DefaultMaxFileBytes)
	if err == nil && !ok {
		err = errors.New("it is too large")
	}
	if err != nil {
		return nil, fmt.Errorf("the recovery copy of %s cannot be read: %w", e.Path, err)
	}
	return b, nil
}

// read is the project's file name; there is false when there is none. What
// is not a file of its own, or lies behind a link, is refused.
func (p *Project) read(name string) (b []byte, there bool, err error) {
	if link, err := fsafe.LinkOnTheWay(p.Folder, name); err != nil {
		return nil, false, err
	} else if link {
		return nil, false, errors.New("a folder on the way to it is a link")
	}
	full := filepath.Join(p.Folder, filepath.FromSlash(name))
	fi, err := os.Lstat(full)
	switch {
	case missing(err):
		return nil, false, nil
	case err != nil:
		return nil, false, err
	case !fi.Mode().IsRegular():
		return nil, false, errors.New("something that is not a file has its name now")
	case fi.Size() > recovery.DefaultMaxFileBytes:
		return nil, false, errors.New("it is too large")
	}
	b, err = os.ReadFile(full)
	return b, err == nil, err
}

// missing is whether err says that a file, or a folder on the way to it, is
// not there.
func missing(err error) bool {
	return errors.Is(err, os.ErrNotExist)
}

// blobOf is the id under which Git would keep the file name with text.
func (p *Project) blobOf(ctx context.Context, name string, text []byte) (string, error) {
	if len(text) == 0 { // feed takes no empty input
		return emptyBlob, nil
	}
	out, err := p.feedIn(ctx, nil, string(text), transferLimit, "hash-object", "--stdin", "--path="+name)
	return strings.TrimSpace(out), err
}

const emptyBlob = "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"

// free names those of the files that another program holds.
func (p *Project) free(names []string) error {
	var held []string
	for _, n := range names {
		if fsafe.Free(filepath.Join(p.Folder, filepath.FromSlash(n))) != nil {
			held = append(held, n)
		}
	}
	if len(held) > 0 {
		return &gitop.Error{Kind: gitop.ErrInUse, Detail: some(held)}
	}
	return nil
}

// written is a file as it is to be: with text, or gone.
type written struct {
	name string
	text []byte
	gone bool
}

// replaceFiles writes and deletes files of the project's, all of them or
// none. It names those that another program holds. A program sees each file
// change once, from one whole content to the other.
func (p *Project) replaceFiles(ws []written) (err error) {
	var names []string
	for _, w := range ws {
		names = append(names, w.name)
		if link, err := fsafe.LinkOnTheWay(p.Folder, w.name); err != nil {
			return err
		} else if link {
			return fmt.Errorf("a folder on the way to %s is a link", w.name)
		}
	}
	if err := p.free(names); err != nil {
		return err
	}
	// All of it lies beside the files before the first one is replaced: the
	// new content, and the present one, should a later file fail.
	type step struct{ to, now, was string }
	var steps []step
	defer func() {
		for _, t := range steps {
			for _, tmp := range []string{t.now, t.was} {
				if tmp != "" {
					os.Remove(tmp)
				}
			}
		}
	}()
	beside := func(name string, text []byte) (string, error) {
		f, err := os.CreateTemp(filepath.Dir(name), ".gitbox-*.tmp")
		if err != nil {
			return "", err
		}
		_, err = f.Write(text)
		return f.Name(), errors.Join(err, f.Close())
	}
	for _, w := range ws {
		t := step{to: filepath.Join(p.Folder, filepath.FromSlash(w.name))}
		present, there, err := p.read(w.name)
		if err != nil {
			return fmt.Errorf("%s: %w", w.name, err)
		}
		if !there && w.gone {
			continue
		}
		if !w.gone {
			if err := os.MkdirAll(filepath.Dir(t.to), 0o755); err != nil {
				return err
			}
		}
		steps = append(steps, t)
		at := &steps[len(steps)-1]
		if there {
			if at.was, err = beside(t.to, present); err != nil {
				return fmt.Errorf("%s: %w", w.name, err)
			}
		}
		if !w.gone {
			if at.now, err = beside(t.to, w.text); err != nil {
				return fmt.Errorf("%s: %w", w.name, err)
			}
		}
	}
	for i, t := range steps {
		if t.now != "" {
			err = os.Rename(t.now, t.to)
		} else {
			err = os.Remove(t.to)
		}
		if beforeStep != nil && err == nil {
			err = beforeStep(i)
		}
		if err == nil {
			continue
		}
		for n := i; n >= 0; n-- { // the last one may be done or not
			if steps[n].was != "" {
				err = errors.Join(err, os.Rename(steps[n].was, steps[n].to))
			} else if e := os.Remove(steps[n].to); e != nil && !missing(e) {
				err = errors.Join(err, e)
			}
		}
		return err
	}
	// A folder that a file was alone in goes with it, as before the undo.
	for _, w := range ws {
		if !w.gone {
			continue
		}
		for d := filepath.Dir(filepath.FromSlash(w.name)); d != "."; d = filepath.Dir(d) {
			if os.Remove(filepath.Join(p.Folder, d)) != nil {
				break
			}
		}
	}
	return nil
}

// beforeStep, in tests, fails after so many files.
var beforeStep func(done int) error
