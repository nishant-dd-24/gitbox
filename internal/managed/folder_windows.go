package managed

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// checkNewFolder says whether the files of a new project may go to path,
// and returns its full form. The folder must not exist: Managed Mode
// begins with a fresh copy (D-086 d).
func checkNewFolder(root, path string) (string, error) {
	full, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if len(full) < 4 || full[1] != ':' || full[2] != '\\' {
		return "", refuse("%s is not on a drive of this PC", full)
	}
	drive := full[:3]
	if t := winsys.DriveType(drive); t != winsys.DriveFixed {
		return "", refuse("%s is not a built-in disk of this PC; on network and USB drives Git and Gitbox's locks are not reliable", drive)
	}
	if isUnder(full, filepath.Dir(root)) {
		return "", refuse("%s is inside Gitbox's own folder", full)
	}
	if _, err := os.Lstat(full); err == nil {
		return "", refuse("%s exists already; Gitbox puts a project only into a new folder", full)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", refuse("%s: %v", full, unwrap(err))
	}
	up := filepath.Dir(full)
	if fi, err := os.Stat(up); err != nil || !fi.IsDir() {
		return "", refuse("the folder %s does not exist", up)
	}
	if cloud := cloudFolder(full); cloud != "" {
		return "", refuse("%s is inside %s, whose files OneDrive uploads and can take off this PC; choose a folder outside it, such as %s",
			full, cloud, filepath.Join(userProfile(), "source", "repos", filepath.Base(full)))
	}
	for d := up; ; d = filepath.Dir(d) {
		// Visual Studio looks for a repository in the folders above too.
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return "", refuse("%s is inside the Git repository %s, which Visual Studio would use for this project", full, d)
		}
		if link, err := fsafe.LinkOnTheWay(filepath.VolumeName(d)+`\`, strings.TrimPrefix(d, filepath.VolumeName(d)+`\`)+`\x`); err == nil && link && d == up {
			return "", refuse("a folder above %s is a link to another place", full)
		}
		if d == filepath.Dir(d) {
			break
		}
	}
	return full, nil
}

func userProfile() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return `C:\Users\you`
	}
	return h
}

// isUnder is whether path is dir or something in it, as Windows compares
// names.
func isUnder(path, dir string) bool {
	p, d := winsys.UpperName(filepath.Clean(path)), winsys.UpperName(filepath.Clean(dir))
	return p == d || strings.HasPrefix(p, strings.TrimSuffix(d, `\`)+`\`)
}

// cloudFolder is the OneDrive folder that path would be in, or "". Known
// folders such as Desktop and Documents lie inside it when OneDrive backs
// them up.
func cloudFolder(path string) string {
	for _, v := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
		if d := os.Getenv(v); d != "" && isUnder(path, d) {
			return d
		}
	}
	// Whatever the variables say: files of a folder that a cloud service
	// keeps have these attributes, and so has the folder.
	for d := filepath.Dir(path); ; d = filepath.Dir(d) {
		if fi, err := os.Lstat(d); err == nil {
			if a, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok && a.FileAttributes&(winsys.AttributeRecallOnOpen|winsys.AttributeRecallOnData|winsys.AttributePinned|winsys.AttributeUnpinned) != 0 {
				return d
			}
		}
		if d == filepath.Dir(d) {
			return ""
		}
	}
}

// Trouble is what in a project's folder keeps Gitbox from working on it.
type Trouble struct {
	// Repositories are other .git entries: with one, Git would store a
	// pointer instead of the user's files (S11).
	Repositories []string
	// Links lead out of the folder, and Git would write through them (S13).
	Links []string
}

// None is whether there is nothing in the way.
func (t *Trouble) None() bool { return len(t.Repositories) == 0 && len(t.Links) == 0 }

func (t *Trouble) Error() string {
	switch {
	case len(t.Repositories) > 0:
		return "there is a second Git repository in the project, " + list(t.Repositories) +
			", made by Visual Studio's \"Create Git Repository\" or by another program. With it Git would leave your files out, so Gitbox saves and uploads nothing until it is gone. Your files are not affected by deleting that .git folder"
	case len(t.Links) > 0:
		return list(t.Links) + " leads to another place, outside the project. Git would write there, so Gitbox changes nothing until it is gone"
	}
	return "nothing is in the way"
}

// Plain is Error in the parts that the interfaces show (app.Explained).
func (t *Trouble) Plain() (what, safe, next string) {
	if len(t.Repositories) > 0 {
		return "There is a second Git repository in the project: " + list(t.Repositories) + ". Visual Studio's \"Create Git Repository\" makes one, and with it Git would leave your files out.",
			"Your files are as they were, and recovery copies go on.",
			"Press \u201cRepair the folder\u201d on Gitbox's page, or delete that .git folder; your files are not affected by it. Then try again."
	}
	return list(t.Links) + " leads to another place, outside the project, and Git would write there.",
		"Nothing was changed.", "Put an ordinary folder in its place, then try again."
}

func list(names []string) string {
	const show = 3
	if len(names) > show {
		return strings.Join(names[:show], ", ") + " and more"
	}
	return strings.Join(names, ", ")
}

// machineFolders hold only what programs make: nothing in them goes to
// Git, and they can hold very many files.
var machineFolders = map[string]bool{".VS": true, "BIN": true, "OBJ": true, "PACKAGES": true, "NODE_MODULES": true}

// Look walks the project's folder and reports what is in the way. Every
// step that writes or saves begins with it.
func (p *Project) Look() (*Trouble, error) {
	t := &Trouble{}
	err := filepath.WalkDir(p.Folder, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path != p.Folder && errors.Is(err, fs.ErrNotExist) {
				return nil // gone meanwhile
			}
			return err
		}
		if path == p.Folder {
			return nil
		}
		rel, err := filepath.Rel(p.Folder, path)
		if err != nil {
			return err
		}
		if strings.EqualFold(d.Name(), ".git") {
			t.Repositories = append(t.Repositories, rel)
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// A link to a folder is no folder for WalkDir, which does not
		// go into it. A plain file that is a redirection of some other
		// kind is not followed by a name in it, so it does no harm.
		if d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			if fi, err := os.Stat(path); err == nil && fi.IsDir() {
				t.Links = append(t.Links, rel)
			}
			return nil
		}
		if d.IsDir() && machineFolders[strings.ToUpper(d.Name())] {
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(t.Repositories)
	sort.Strings(t.Links)
	return t, nil
}

// maxWalk bounds walk.
const maxWalk = 200000

// walk lists the project's files without Git: all but .git folders and
// what Visual Studio makes itself.
func (p *Project) walk() ([]string, error) {
	var out []string
	err := filepath.WalkDir(p.Folder, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path != p.Folder && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			if path != p.Folder && (strings.EqualFold(d.Name(), ".git") || machineFolders[strings.ToUpper(d.Name())]) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.EqualFold(d.Name(), ".git") {
			return nil
		}
		rel, err := filepath.Rel(p.Folder, path)
		if err != nil {
			return err
		}
		if len(out) == maxWalk {
			return errors.New("the project has too many files")
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	return out, err
}
