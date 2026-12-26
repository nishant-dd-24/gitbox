package managed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/vstudio"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// Taking a finished project off the PC (D-086 t, WINDOWS.md §10 S4): its
// folder, what Gitbox keeps of it, and Visual Studio's own copies of it,
// which the next student would be offered. Only once GitHub has the work,
// and after the student has seen what would be lost all the same.

// Leaving is what would become of the project's files.
type Leaving struct {
	Branch string   // the backup that has what is not uploaded; "" if all is uploaded
	Only   []string // files that are nowhere else, and why or how large
	Typed  []string // what was never saved in the editor and only a recovery copy has
	Made   []string // folders that the tools make again
	Copies int      // recovery copies
	mark   string   // the project as it was looked at
}

// Stay is why the project stays on this PC (app.Explained).
type Stay struct {
	What, Next string
	Err        error
}

func (e *Stay) Error() string { return e.What }
func (e *Stay) Unwrap() error { return e.Err }

// Plain is what happened, what it means for the user's work, and what
// they can do.
func (e *Stay) Plain() (what, safe, next string) { return e.What, "Nothing was removed.", e.Next }

// Leaving brings all the work to GitHub, and says what a removal would
// take away. A *Stay says why there can be none.
func (s *Session) Leaving(ctx context.Context) (*Leaving, error) {
	if s.Backups == nil {
		return nil, &Stay{What: "Gitbox removes a project only once GitHub has all of it, and here it does not back up to GitHub.", Next: "Turn the backup on in the configuration (recovery.automatic_remote_upload), or upload everything and delete the folder yourself."}
	}
	if s.Backups.GitHub.Grant() == nil {
		return nil, &Stay{What: "Nobody is signed in to GitHub, so Gitbox cannot see whether it has your work.", Next: "Sign in, then try again."}
	}
	p := s.Project
	e := p.Editors(s.Copies.Self, vstudio.DoList)
	if len(e.Unsaved) > 0 {
		var names []string
		for _, u := range e.Unsaved {
			names = append(names, u.Path)
		}
		return nil, &Stay{What: "Visual Studio has changes that are not saved, in " + list(names) + ".", Next: "Save them or close the files without saving, close Visual Studio, then try again."}
	}
	if len(e.Silent) > 0 {
		return nil, &Stay{What: "Visual Studio did not say whether everything is saved: " + e.Silent[0], Next: "Close Visual Studio, then try again."}
	}
	before, err := p.mark(ctx)
	if err != nil {
		return nil, err
	}
	s.Backups.todo() // GitHub is asked, whatever was so a minute ago
	if err := s.BackUpNow(ctx); err != nil && ctx.Err() != nil {
		return nil, err
	}
	st := s.Backups.State()
	if s.Backups.Waiting() || st.Trouble != "" || st.Time.IsZero() || st.Account == "" {
		why := "."
		if st.Trouble != "" {
			why = ": " + st.Trouble
		}
		return nil, &Stay{What: "GitHub does not have all your work yet" + why, Next: "Try again once the backup works."}
	}
	for _, f := range st.Found {
		if f.Here {
			return nil, &Stay{What: "A session was cut off here on " + f.Time.Local().Format("2 Jan, 15:04") + ", and what was not saved then is not in the project.",
				Next: "Bring that backup back, or delete it, then try again."}
		}
	}
	l := &Leaving{Only: slices.Clone(st.Left)}
	if !st.All {
		l.Branch = st.Branch
	}
	if err := p.ignored(ctx, l); err != nil {
		return nil, err
	}
	if l.Copies, l.Typed, err = s.typedOnly(); err != nil {
		return nil, err
	}
	if l.mark, err = p.mark(ctx); err != nil {
		return nil, err
	}
	if l.mark != before {
		return nil, &Stay{What: "Files of the project were changing while Gitbox looked at them.", Next: "Close Visual Studio and what else works on the project, then try again."}
	}
	return l, nil
}

// notInGit is the part of git status that a removal would lose or that
// tells whether something has changed.
func (p *Project) notInGit(ctx context.Context) (string, error) {
	return p.query(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored=matching", "--no-renames")
}

// ignored adds the files that Git ignores to l.
func (p *Project) ignored(ctx context.Context, l *Leaving) error {
	out, err := p.notInGit(ctx)
	if err != nil {
		return err
	}
	for _, e := range strings.Split(out, "\x00") {
		name, ok := strings.CutPrefix(e, "!! ")
		if !ok {
			continue
		}
		folder := strings.HasSuffix(name, "/")
		name = strings.TrimSuffix(name, "/")
		if folder && toolFolder(name) {
			l.Made = append(l.Made, name)
			continue
		}
		size, files := int64(0), 0
		filepath.WalkDir(filepath.Join(p.Folder, filepath.FromSlash(name)), func(_ string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				if fi, err := d.Info(); err == nil {
					size, files = size+fi.Size(), files+1
				}
			}
			return nil
		})
		switch {
		case !folder:
			l.Only = append(l.Only, fmt.Sprintf("%s (%s)", name, sizeOf(size)))
		case files > 0:
			l.Only = append(l.Only, fmt.Sprintf("%s, a folder (%s, %s)", name, some1(files, "file"), sizeOf(size)))
		}
	}
	l.Only = append(l.Only, p.asideOnly()...)
	slices.Sort(l.Only)
	return nil
}

// toolFolder is whether the tools make the folder name again.
func toolFolder(name string) bool {
	n := strings.ToUpper(name[strings.LastIndex(name, "/")+1:])
	return machineFolders[n] || n == "TESTRESULTS"
}

func sizeOf(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return some1(int(n), "byte")
}

// typedOnly counts the recovery copies, and names what they hold of the
// editor's that the project's files do not: the newest of each file.
func (s *Session) typedOnly() (copies int, typed []string, err error) {
	all, err := s.Copies.Store.List()
	if err != nil {
		return 0, nil, err
	}
	seen := map[string]bool{}
	for i := len(all) - 1; i >= 0; i-- {
		m := all[i].Manifest
		if m == nil {
			continue
		}
		copies++
		for j := range m.Files {
			e := &m.Files[j]
			if !e.Unsaved || seen[winsys.UpperName(e.Path)] {
				continue
			}
			seen[winsys.UpperName(e.Path)] = true
			text, ok, err := s.Copies.Store.ReadBlob(e, e.Size)
			if err != nil || !ok {
				continue // it cannot be brought back either
			}
			now, err := os.ReadFile(filepath.Join(s.Project.Folder, filepath.FromSlash(e.Path)))
			if err != nil || string(now) != string(text) {
				typed = append(typed, fmt.Sprintf("%s, as it was on %s (recovery copy %s)", e.Path, m.Created.Local().Format("2 Jan, 15:04"), m.ID))
			}
		}
	}
	return copies, typed, nil
}

// mark is another one as soon as a branch or a file is, but for those
// that the tools make.
func (p *Project) mark(ctx context.Context) (string, error) {
	h := sha256.New()
	refs, err := p.query(ctx, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads/")
	if err != nil {
		return "", err
	}
	out, err := p.notInGit(ctx)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(h, "%s\x00%s", refs, out)
	for _, e := range strings.Split(out, "\x00") {
		if len(e) < 4 {
			continue
		}
		name := strings.TrimSuffix(e[3:], "/")
		if strings.HasSuffix(e, "/") && toolFolder(name) {
			continue
		}
		filepath.WalkDir(filepath.Join(p.Folder, filepath.FromSlash(name)), func(path string, d fs.DirEntry, err error) error {
			if err == nil {
				if fi, err := d.Info(); err == nil {
					fmt.Fprintf(h, "\x00%s %d %d", path[len(p.Folder):], fi.Size(), fi.ModTime().UnixNano())
				}
			}
			return nil
		})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

const (
	// removing, a file in the project's private folder, says that the
	// folder may have been put aside, to be deleted.
	removing = "removing"
	// goneMark begins the name of a private folder that is being deleted.
	goneMark = "removed-"
)

// aside is where the folder waits for its deletion: beside where it was,
// as a move within a disk is one step.
func (p *Project) aside() string {
	return filepath.Join(filepath.Dir(p.Folder), "."+filepath.Base(p.Folder)+"-"+p.ID+".removed")
}

// Remove deletes the project's folder, if it is still as it was for l, and
// Visual Studio's copies. The session has only to end then, which deletes
// what Gitbox kept. While a program has a file of the project open,
// nothing is removed. Once it has begun, a deletion that is cut off is
// finished by Tidy.
func (s *Session) Remove(ctx context.Context, l *Leaving) error {
	now, err := s.Leaving(ctx)
	if err != nil {
		return err
	}
	changed := &Stay{What: "The project has changed since you looked.", Next: "Look again at what would be lost, then decide."}
	if now.mark != l.mark || !slices.Equal(now.Only, l.Only) || !slices.Equal(now.Typed, l.Typed) {
		return changed
	}
	copies := s.Project.editorCopies()
	if err := s.putAside(ctx, now.mark, changed); err != nil {
		return err
	}
	s.finish.Do(func() {
		s.stop()
		s.rounds.Wait()
	})
	for _, name := range copies {
		os.Remove(name)
		os.Remove(filepath.Dir(name)) // once it is empty
	}
	if err := deleteAll(s.Project.aside()); err != nil {
		s.notice("some files of the project could not be deleted yet, and Gitbox does that when it is started next: " + err.Error())
	}
	return nil
}

// putAside moves the folder away, after which nobody works on it.
func (s *Session) putAside(ctx context.Context, mark string, changed error) error {
	for !s.Runner.writing.TryLock() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	defer s.Runner.writing.Unlock()
	p := s.Project
	if s.Runner.over {
		return ErrEnded
	}
	if err := p.CheckFolder(); err != nil {
		return err
	}
	begun := filepath.Join(p.dir, removing)
	if err := writeNew(begun, nil); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if err := os.Rename(p.Folder, p.aside()); err != nil {
		return errors.Join(&Stay{What: "A program still has the project open.",
			Next: "Close Visual Studio, its web server, and every window that shows the folder, then try again.", Err: err}, os.Remove(begun))
	}
	moved := *p
	moved.Folder = p.aside()
	err := moved.CheckFolder()
	if err == nil {
		var at string
		if at, err = moved.mark(ctx); err == nil && at != mark {
			err = changed
		}
	}
	if err != nil {
		if e := os.Rename(p.aside(), p.Folder); e != nil {
			return fmt.Errorf("%w; the folder is now %s: %v", err, p.aside(), e)
		}
		return errors.Join(err, os.Remove(begun))
	}
	s.Runner.over = true
	s.removed = true
	return nil
}

// deleteAll deletes a folder with what is in it. A virus scanner may have
// a file open for a moment.
func deleteAll(path string) (err error) {
	for range 20 {
		if err = os.RemoveAll(path); err == nil {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return err
}

// erase deletes what Gitbox kept of a project whose folder is deleted.
// Nobody may have it locked. It counts as gone from the first step.
func (p *Project) erase() error {
	if _, err := os.Lstat(p.aside()); !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(err, errors.New("some of the project's files are still there"))
	}
	gone := filepath.Join(filepath.Dir(p.dir), goneMark+p.ID)
	var err error
	for range 20 {
		if err = os.Rename(p.dir, gone); err == nil {
			return deleteAll(gone)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// Tidy finishes the removals in root that were cut off, and takes away the
// copies of a student's folder that were.
func Tidy(root string) {
	ents, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range ents {
		if id, ok := strings.CutPrefix(e.Name(), goneMark); ok && idRe.MatchString(id) {
			os.RemoveAll(filepath.Join(root, e.Name()))
			continue
		}
		if !idRe.MatchString(e.Name()) {
			continue
		}
		has := func(mark string) bool {
			_, err := os.Lstat(filepath.Join(root, e.Name(), mark))
			return err == nil
		}
		if !has(removing) && !has(copying) {
			continue
		}
		p, err := load(root, e.Name())
		if err != nil {
			continue
		}
		lock, _, err := p.Lock()
		if err != nil {
			continue // it is being removed or copied right now
		}
		if has(copying) {
			p.abandon(lock)
			continue
		} else if !has(removing) {
			lock.Release() // the copy was finished just now
			continue
		}
		moved := *p
		moved.Folder = p.aside()
		switch err := moved.CheckFolder(); {
		case err == nil:
			err = os.RemoveAll(p.aside())
			lock.Release()
			if err == nil {
				p.erase()
			}
		case errors.Is(err, ErrFolderGone) && p.CheckFolder() == nil:
			// Cut off before anything was moved.
			os.Remove(filepath.Join(p.dir, removing))
			lock.Release()
		case errors.Is(err, ErrFolderGone):
			lock.Release()
			p.erase()
		default:
			lock.Release()
		}
	}
}

// copyRe is how Visual Studio names its copies of a file: while it is
// being edited, and after a crash.
var copyRe = regexp.MustCompile(`^(?:~AutoRecover|Recovered-[^.]+|Original-[^.]+)\.(.+)$`)

// editorRoot is where Visual Studio keeps its copies. Tests replace it.
var editorRoot = func() (string, error) {
	local, err := os.UserCacheDir()
	return filepath.Join(local, "Microsoft", "VisualStudio", "BackupFiles"), err
}

// editorCopies are the copies that Visual Studio keeps of this project's
// files, outside it. It puts them in a folder with the name of the
// project or solution and does not say where that is. So where another
// project here has the same name, none is taken for this one's.
func (p *Project) editorCopies() []string {
	names, files := p.editorNames()
	if all, _, err := List(filepath.Dir(p.dir)); err == nil {
		for _, other := range all {
			if other.ID == p.ID {
				continue
			}
			theirs, _ := other.editorNames()
			for n := range theirs {
				delete(names, n)
			}
		}
	}
	root, err := editorRoot()
	if err != nil {
		return nil
	}
	var out []string
	dirs, _ := os.ReadDir(root)
	for _, d := range dirs {
		if !d.IsDir() || !names[winsys.UpperName(d.Name())] {
			continue
		}
		dir := filepath.Join(root, d.Name())
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			if m := copyRe.FindStringSubmatch(e.Name()); m != nil && e.Type().IsRegular() && files[winsys.UpperName(m[1])] {
				out = append(out, filepath.Join(dir, e.Name()))
			}
		}
	}
	return out
}

// editorNames are the names that Visual Studio may know the project by,
// and those of its files, in capitals.
func (p *Project) editorNames() (names, files map[string]bool) {
	names, files = map[string]bool{winsys.UpperName(filepath.Base(p.Folder)): true}, map[string]bool{}
	all, _ := p.walk()
	for _, f := range all {
		base := winsys.UpperName(f[strings.LastIndexAny(f, `/\`)+1:])
		files[base] = true
		if ext := filepath.Ext(base); ext == ".SLN" || ext == ".SLNX" || strings.HasSuffix(ext, "PROJ") {
			names[strings.TrimSuffix(base, ext)] = true
		}
	}
	return names, files
}
