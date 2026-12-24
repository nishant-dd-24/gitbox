package managed

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// Repairing the folder (S-08): a second repository, which Visual Studio's
// "Create Git Repository" makes, goes from the project's folder into Gitbox's
// private one. Nothing of it is deleted, and Git is not run on it, as its
// settings are somebody else's.

// Second is another repository in the project.
type Second struct {
	Path string // of its .git, in the project
	// Steps are the checkpoints that it notes, with the time of the newest;
	// -1 is that it has some, and does not say how many.
	Steps  int
	Newest time.Time
}

// Seconds are the other repositories in the project.
func (p *Project) Seconds() ([]Second, error) {
	t, err := p.Look()
	if err != nil {
		return nil, err
	}
	var out []Second
	for _, rel := range t.Repositories {
		s := Second{Path: rel}
		s.Steps, s.Newest = steps(filepath.Join(p.Folder, rel))
		out = append(out, s)
	}
	return out, nil
}

// SecondNear is where another repository is at the top of the project or in a
// folder there, "" for none. It is quick, for a look every few seconds;
// Visual Studio makes one beside the solution.
func (p *Project) SecondNear() string {
	ents, err := os.ReadDir(p.Folder)
	if err != nil {
		return ""
	}
	for _, e := range ents {
		if strings.EqualFold(e.Name(), ".git") {
			return e.Name()
		}
		if e.IsDir() && !machineFolders[strings.ToUpper(e.Name())] {
			if _, err := os.Lstat(filepath.Join(p.Folder, e.Name(), ".git")); err == nil {
				return filepath.Join(e.Name(), ".git")
			}
		}
	}
	return ""
}

const maxLog = 4 << 20

// steps reads Git's own log of what happened in a repository, a text file.
func steps(dir string) (n int, newest time.Time) {
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return -1, newest // a pointer to a repository elsewhere
	}
	if f, err := os.Open(filepath.Join(dir, "logs", "HEAD")); err == nil {
		defer f.Close()
		lines := bufio.NewScanner(io.LimitReader(f, maxLog))
		lines.Buffer(nil, 64<<10)
		for lines.Scan() {
			who, what, ok := strings.Cut(lines.Text(), "\t")
			if !ok || !strings.HasPrefix(what, "commit") {
				continue
			}
			n++
			if at := strings.Fields(who[strings.LastIndexByte(who, '>')+1:]); len(at) > 0 {
				if sec, err := strconv.ParseInt(at[0], 10, 64); err == nil && sec > 0 {
					newest = time.Unix(sec, 0)
				}
			}
		}
	}
	if n == 0 && branches(dir) {
		return -1, time.Time{}
	}
	return n, newest
}

func branches(dir string) bool {
	if fi, err := os.Stat(filepath.Join(dir, "packed-refs")); err == nil && fi.Size() > 0 {
		return true
	}
	any := false
	filepath.WalkDir(filepath.Join(dir, "refs"), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			any = true
			return fs.SkipAll
		}
		return nil
	})
	return any
}

const (
	// setAside, in the project's private folder, has what Repair moved: a
	// folder for each time, in it the place that it had in the project.
	setAside = "set-aside"
	asideDay = "20060102-150405"
	// asideNote says how it goes back.
	asideNote = "how to bring it back.txt"
)

// Repair moves every other repository out of the project, and says where to.
func (s *Session) Repair(ctx context.Context) (to string, err error) {
	for !s.Runner.writing.TryLock() {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	defer s.Runner.writing.Unlock()
	if s.Runner.over {
		return "", ErrEnded
	}
	if err := s.Project.CheckFolder(); err != nil {
		return "", err
	}
	return s.Project.repair(time.Now())
}

func (p *Project) repair(now time.Time) (to string, err error) {
	all, err := p.Seconds()
	if err != nil || len(all) == 0 {
		return "", err
	}
	to = filepath.Join(p.dir, setAside, now.Format(asideDay))
	for _, s := range all {
		dst := filepath.Join(to, s.Path)
		if err := fsafe.MkdirAll(filepath.Dir(dst)); err != nil {
			return "", err
		}
		if err := moveOut(filepath.Join(p.Folder, s.Path), dst); err != nil {
			os.Remove(filepath.Dir(dst)) // only an empty one
			os.Remove(to)
			return "", &InTheWay{Path: s.Path, Err: err}
		}
		words := fmt.Sprintf("Gitbox moved this here on %s, out of\r\n%s\r\n\r\nNothing was deleted. To bring it back, close Gitbox and move the .git here to that place.\r\nWhile it is there, Gitbox saves nothing.\r\n",
			now.Format("2 Jan 2006, 15:04"), filepath.Join(p.Folder, s.Path))
		os.WriteFile(filepath.Join(filepath.Dir(dst), asideNote), []byte("\ufeff"+words), 0o600) // without it all the same
	}
	return to, nil
}

// moveOut moves a repository, also to another disk. While a program has a
// file of it open, it stays whole where it is.
func moveOut(from, to string) error {
	err := fsafe.RenameDir(from, to)
	const otherDisk = syscall.Errno(17)
	if !errors.Is(err, otherDisk) {
		return err
	}
	waits := from + ".moving"
	if err := fsafe.RenameDir(from, waits); err != nil {
		return err
	}
	if err := copyAll(waits, to); err != nil {
		os.RemoveAll(to)
		return errors.Join(err, os.Rename(waits, from))
	}
	return deleteAll(waits)
}

// copyAll copies a folder, or a file.
func copyAll(from, to string) error {
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		switch {
		case d.IsDir():
			return fsafe.MkdirAll(dst)
		case !d.Type().IsRegular():
			return fmt.Errorf("%s is no plain file", path)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		return errors.Join(err, out.Sync(), out.Close())
	})
}

// InTheWay: a second repository could not be moved (app.Explained).
type InTheWay struct {
	Path string
	Err  error
}

func (e *InTheWay) Error() string { return "moving " + e.Path + ": " + e.Err.Error() }
func (e *InTheWay) Unwrap() error { return e.Err }

func (e *InTheWay) Plain() (what, safe, next string) {
	return "Another program is using that history right now.", "Nothing was moved, and your files are as they were.",
		"Close Visual Studio, then try again."
}

// Aside are the folders with what Repair moved, the newest first.
func (p *Project) Aside() []string {
	ents, _ := os.ReadDir(filepath.Join(p.dir, setAside))
	var out []string
	for i := len(ents) - 1; i >= 0; i-- {
		out = append(out, filepath.Join(p.dir, setAside, ents[i].Name()))
	}
	return out
}

// asideOnly says of the histories that Repair moved what a removal of the
// project would delete.
func (p *Project) asideOnly() (out []string) {
	for _, dir := range p.Aside() {
		filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !strings.EqualFold(d.Name(), ".git") {
				return nil
			}
			if n, newest := steps(path); n != 0 {
				words := "the history of another program that Gitbox set aside"
				if !newest.IsZero() {
					words += ", from " + newest.Format("2 Jan 2006")
				}
				out = append(out, words+" ("+textsafe.Line(path, 300)+")")
			}
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		})
	}
	return out
}
