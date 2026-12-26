package managed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/broker"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/vstudio"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// Source is a folder that a student chose. Looking at it changes nothing.
type Source struct {
	Folder    string
	Name      string   // for GitHub, from RepoName
	Files     int      // that go to GitHub, as far as the look can tell
	All       int      // that are copied
	Bytes     int64    // of those
	Solutions []string // with forward slashes, as vstudio.Solutions finds them
	Project   bool     // a solution, a project file, a Web.config or an .aspx is there
	Above     string   // the folder above, if only that one has the solution
	History   bool     // it has a .git
	Ignores   bool     // it has a .gitignore of its own

	// These stay out of GitHub, with forward slashes. Links are not
	// copied either.
	Secrets, Large, Links, Databases []string
	// Machine are the folders that programs make, such as "bin": each
	// name once.
	Machine []string
	// Unsaved and Held stop it: a copy would not have what Visual Studio
	// has not saved, nor what another program keeps for itself.
	Unsaved, Held []string

	seen []seen
}

// seen is a file or folder that is copied, as it was at the look.
type seen struct {
	name       string // with forward slashes
	dir        bool
	goes       bool // to GitHub
	size, time int64
}

// Goes are the files that go to GitHub: those of Files. The student's own
// .gitignore may leave out some of them, but it adds none.
func (s *Source) Goes() map[string]bool {
	out := map[string]bool{}
	for _, f := range s.seen {
		if f.goes {
			out[f.name] = true
		}
	}
	return out
}

// MaxFile is the size of the largest file that GitHub takes.
const MaxFile = 100 << 20

// spare is what stays free on the disk beside the copy and its history.
const spare = 100 << 20

// Tests put others in their place.
var (
	mostFiles        = maxWalk
	mostUpload int64 = broker.MaxPushBody
	freeSpace        = winsys.FreeSpace
	isLink           = winsys.IsLink
)

const asItWas = "Nothing was copied, and your folder is as it was."

func cannotRead(name string) error {
	return &GiveUp{"Gitbox cannot read " + name + ".", asItWas,
		"Check that its drive is connected and that File Explorer opens it. Then choose the folder again."}
}

// LookIn looks at a folder that is not a project of Gitbox's yet. What
// cannot become one is a *GiveUp.
func LookIn(ctx context.Context, root, self, folder string) (*Source, error) {
	folder = filepath.Clean(folder)
	if err := onePlace(root, folder); err != nil {
		return nil, err
	}
	if fi, err := os.Stat(folder); err != nil || !fi.IsDir() {
		return nil, cannotRead(folder)
	}
	git, err := FindGit()
	if err != nil {
		return nil, err
	}
	l := &look{ctx: ctx, s: &Source{Folder: folder}}
	if err := l.walk("", false); err != nil {
		return nil, err
	}
	s := l.s
	s.Solutions = vstudio.SolutionsAmong(l.solutions)
	s.Name = RepoName(folder, s.Solutions)
	slices.Sort(s.Machine)
	if up := filepath.Dir(folder); len(l.solutions) == 0 && hasSolution(up) && onePlace(root, up) == nil {
		s.Above = up
	}
	if l.upload > mostUpload {
		return nil, &GiveUp{fmt.Sprintf("%s would go to GitHub, and Gitbox uploads at most %s at once.", sizeOf(l.upload), sizeOf(mostUpload)), asItWas,
			"Move videos and other large files out of the folder. Then choose it again."}
	}
	// The project's new folder and Gitbox's own are both there.
	free, err := freeSpace(userProfile())
	if err != nil {
		return nil, err
	}
	if need := 2*s.Bytes + spare; free < need {
		return nil, &GiveUp{fmt.Sprintf("There is not enough space on this PC: a copy needs %s, and %s is free.", sizeOf(need), sizeOf(free)), asItWas,
			"Empty the Recycle Bin, or delete files that you do not need. Then choose the folder again."}
	}
	s.Unsaved = askEditors(self, vstudio.DoRead, folder, winsys.SystemDirectory(), git).names()
	return s, nil
}

// onePlace refuses a folder that is no single project's, or is in use.
func onePlace(root, folder string) error {
	real := final(folder)
	for _, d := range []string{folder, real} {
		if !filepath.IsAbs(folder) || filepath.Dir(d) == d {
			return &GiveUp{folder + " is a whole drive, not a project.", asItWas, "Choose the folder that has your project's .sln file."}
		}
	}
	own := final(filepath.Dir(root))
	if isUnder(real, own) {
		return &GiveUp{"This is one of Gitbox's own folders.", asItWas, "Choose the folder that has your project's .sln file."}
	}
	home := userProfile()
	shared := []string{own, home, filepath.Join(home, "source", "repos")}
	for _, id := range []syscall.GUID{winsys.FolderDesktop, winsys.FolderDocuments, winsys.FolderDownloads} {
		if d, err := winsys.KnownFolder(id); err == nil {
			shared = append(shared, d)
		}
	}
	for _, d := range shared {
		if isUnder(final(d), real) {
			return &GiveUp{filepath.Base(folder) + " is a folder that holds more than one project.", asItWas,
				"Open it in the window, and choose your project's own folder inside it."}
		}
	}
	all, _, err := List(root)
	if err != nil {
		return err
	}
	for _, p := range all {
		if _, err := os.Lstat(p.Folder); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if at := final(p.Folder); isUnder(real, at) || isUnder(at, real) {
			return &GiveUp{p.Repo + " is in this folder already.", asItWas, "Open it on Gitbox's page, or choose another folder."}
		}
	}
	return nil
}

// final is winsys.FinalPath also for what does not exist, or not yet.
func final(path string) string {
	if to, err := winsys.FinalPath(path); err == nil {
		return to
	}
	up := filepath.Dir(path)
	if up == path {
		return path
	}
	return filepath.Join(final(up), filepath.Base(path))
}

// hasSolution is whether a solution lies directly in dir.
func hasSolution(dir string) bool {
	entries, _ := os.ReadDir(dir)
	return slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return !e.IsDir() && isSolution(e.Name()) })
}

func isSolution(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".sln" || ext == ".slnx"
}

// look is one walk over a chosen folder.
type look struct {
	ctx       context.Context
	s         *Source
	files     int
	upload    int64
	solutions []string
}

// walk looks at the folder rel, given with forward slashes. In a folder
// that programs made, a file only counts: it is copied and stays here.
func (l *look) walk(rel string, machine bool) error {
	dir := filepath.Join(l.s.Folder, filepath.FromSlash(rel))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) && rel != "" {
		return nil // gone meanwhile
	} else if err != nil {
		return l.stop(dir)
	}
	for _, e := range entries {
		if err := l.ctx.Err(); err != nil {
			return err
		}
		if err := l.entry(e, path.Join(rel, e.Name()), machine); err != nil {
			return err
		}
	}
	return nil
}

// stop is cannotRead, unless the user stopped the look.
func (l *look) stop(name string) error {
	if err := l.ctx.Err(); err != nil {
		return err
	}
	return cannotRead(name)
}

func (l *look) entry(e fs.DirEntry, rel string, machine bool) error {
	s, name := l.s, e.Name()
	full := filepath.Join(s.Folder, filepath.FromSlash(rel))
	if strings.EqualFold(name, ".git") {
		s.History = true
		return nil
	}
	dir := e.IsDir()
	if e.Type()&^fs.ModeDir != 0 {
		link, err := isLink(full)
		if err == nil && !link {
			var fi fs.FileInfo
			if fi, err = os.Stat(full); err == nil {
				dir = fi.IsDir()
			}
		}
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return l.stop(rel)
		case link:
			if !machine {
				s.Links = append(s.Links, rel)
			}
			return nil
		}
	}
	made, ignored := keptOut(name, dir)
	if ignored && dir && !machine && !slices.Contains(s.Machine, made) {
		s.Machine = append(s.Machine, made)
	}
	if dir && strings.EqualFold(name, ".vs") {
		return nil
	}
	if !holds(name) {
		return &GiveUp{fmt.Sprintf("Git cannot keep the name %q on Windows.", name), asItWas,
			"Give it another name in File Explorer. Then choose the folder again."}
	}
	if dir {
		s.seen = append(s.seen, seen{name: rel, dir: true})
		return l.walk(rel, machine || ignored)
	}

	if l.files++; l.files > mostFiles {
		return &GiveUp{fmt.Sprintf("This folder has more than %d files.", mostFiles), asItWas,
			"Choose the folder of one project, not one that holds many things."}
	}
	fi, err := l.file(e, rel, full)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return l.stop(rel)
	}
	size := fi.Size()
	s.seen = append(s.seen, seen{name: rel, size: size, time: fi.ModTime().UnixNano()})
	s.All++
	s.Bytes += size
	if machine {
		return nil
	}
	ext := strings.ToLower(path.Ext(name))
	switch {
	case isSolution(name):
		l.solutions = append(l.solutions, rel)
		s.Project = true
	case strings.HasSuffix(ext, "proj"), ext == ".aspx", strings.EqualFold(name, "Web.config"):
		s.Project = true
	case strings.EqualFold(name, ".gitignore"):
		s.Ignores = true
	case strings.EqualFold(name, ".gitattributes"):
		if err := l.attributes(rel, full); err != nil {
			return err
		}
	}
	switch {
	case ext == ".mdf":
		s.Databases = append(s.Databases, rel)
	case recovery.Sensitive(rel):
		s.Secrets = append(s.Secrets, rel)
	case ignored:
	case size > MaxFile:
		s.Large = append(s.Large, rel)
	default:
		s.seen[len(s.seen)-1].goes = true
		s.Files++
		l.upload += size
	}
	return nil
}

// file opens the file, which says whether a copy could read it. What
// OneDrive keeps online is not downloaded by that.
func (l *look) file(e fs.DirEntry, rel, full string) (fs.FileInfo, error) {
	f, err := openShared(full)
	if errors.Is(err, winsys.ErrorSharingViolation) {
		l.s.Held = append(l.s.Held, rel)
		return e.Info()
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Stat()
}

// attributes refuses a .gitattributes that asks for filter programs, as
// Supported does for a project from GitHub.
func (l *look) attributes(rel, full string) error {
	f, err := openShared(full)
	if errors.Is(err, winsys.ErrorSharingViolation) {
		return nil // it is in Held
	} else if err != nil {
		return l.stop(rel)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return l.stop(rel)
	}
	if names := filterNames(string(b)); len(names) > 0 {
		return &GiveUp{fmt.Sprintf("This project needs a program that Gitbox does not have: %s.", list(names)), asItWas,
			"Ask your team whether the project can do without it. The file " + rel + " names it."}
	}
	return nil
}

// openShared opens a file for reading and leaves every other program free
// to do with it what it wants.
func openShared(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	const shareAll = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, shareAll, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

// left is a line of exclude that keeps something out.
type left struct {
	pattern, name string
	dir           bool
}

var lefts = func() []left {
	either := regexp.MustCompile(`\[.(.)\]`) // [Bb]in
	var out []left
	for line := range strings.Lines(exclude) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == '!' {
			continue
		}
		name, dir := strings.CutSuffix(line, "/")
		out = append(out, left{strings.ToLower(name), either.ReplaceAllString(name, "$1"), dir})
	}
	return out
}()

// keptOut is whether exclude keeps a file or folder of that name out of
// GitHub, and what Gitbox calls it. Git too takes no notice of capitals on
// Windows.
func keptOut(name string, dir bool) (string, bool) {
	for _, l := range lefts {
		if l.dir && !dir {
			continue
		}
		if ok, _ := path.Match(l.pattern, strings.ToLower(name)); ok {
			if strings.Contains(l.name, "*") {
				return name, true
			}
			return l.name, true
		}
	}
	return "", false
}

// RepoName is a name for the project that GitHub takes as it is: from its
// folder's, or from its solution's.
func RepoName(folder string, solutions []string) string {
	if s := auth.ProjectName(filepath.Base(folder)); s != "" {
		return s
	}
	if len(solutions) > 0 {
		name := path.Base(solutions[0])
		if s := auth.ProjectName(strings.TrimSuffix(name, path.Ext(name))); s != "" {
			return s
		}
	}
	return "my-project"
}
