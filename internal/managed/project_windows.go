// Package managed is Managed Mode (D-086): Gitbox for people who work in
// Visual Studio. The project is an ordinary folder without a .git, so
// that the IDE finds no repository and offers no sign-in of its own. The
// repository's metadata is Gitbox's, in a private folder under
// %LOCALAPPDATA%, and only Gitbox runs Git on it. This hides the metadata;
// it is no wall against a program that looks for it (WINDOWS.md §1).
package managed

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/winproc"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// Project is one repository in Managed Mode. Its private folder holds
//
//	project.json  this record
//	git\          the repository's metadata
type Project struct {
	ID      string    `json:"id"`
	Repo    string    `json:"repo"`   // OWNER/REPO
	Folder  string    `json:"folder"` // where the files are
	Volume  uint32    `json:"volume"` // which folder that is, should
	File    uint64    `json:"file"`   // another one take its place
	Created time.Time `json:"created"`
	// Account signed in last for this project: its name is on the
	// checkpoints. Nothing here opens anything.
	Account *Account `json:"account,omitempty"`

	dir string
	git string // the git.exe to use
}

// Account is what everybody can see of a GitHub account.
type Account struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Name  string `json:"name,omitempty"`
}

const (
	recordFile = "project.json"
	maxRecord  = 1 << 16
)

var idRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ErrRefused marks a folder that Gitbox does not use, and why.
var ErrRefused = errors.New("not used")

func refuse(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrRefused, fmt.Sprintf(format, args...))
}

// Root is where Gitbox keeps its managed projects.
func Root() (string, error) {
	local, err := os.UserCacheDir() // %LocalAppData%
	if err != nil {
		return "", err
	}
	return filepath.Join(local, "Gitbox", "managed"), nil
}

// private makes dir if it is missing and refuses it if others can use it.
func private(dir string) error {
	if err := fsafe.MkdirAll(dir); err != nil {
		return err
	}
	fi, err := fsafe.Lstat(dir)
	switch {
	case err != nil:
		return err
	case !fi.IsDir():
		return fmt.Errorf("%s is not a folder", dir)
	case !fi.Mine:
		return fmt.Errorf("%s belongs to %s", dir, fi.Owner)
	case fi.Others != 0:
		return fmt.Errorf("others can use %s (%s)", dir, fi.Note())
	}
	return nil
}

// GitDir is where the project's metadata is.
func (p *Project) GitDir() string { return filepath.Join(p.dir, "git") }

// Dir is the project's private folder.
func (p *Project) Dir() string { return p.dir }

// Create makes the project repo with its files in folder, which must not
// exist yet, on the branch branch, and its private folder in root, which
// is made if it is missing. It has no commit until something is
// fetched. When it fails it leaves nothing behind.
func Create(ctx context.Context, root, repo, folder, branch string) (*Project, error) {
	return create(ctx, root, repo, folder, branch, func(*Project) error { return nil })
}

// create is Create, with fill to bring the history in while the project
// does not count yet.
func create(ctx context.Context, root, repo, folder, branch string, fill func(*Project) error) (_ *Project, err error) {
	id, err := workspace.ParseID(repo)
	if err != nil {
		return nil, err
	}
	if id.Owner == "" {
		return nil, refuse("Managed Mode needs a repository on GitHub, given as OWNER/REPO")
	}
	folder, err = checkNewFolder(root, folder)
	if err != nil {
		return nil, err
	}
	gitExe, err := FindGit()
	if err != nil {
		return nil, err
	}
	if err := private(root); err != nil {
		return nil, err
	}
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return nil, err
	}
	p := &Project{ID: hex.EncodeToString(rnd[:]), Repo: id.String(), Folder: folder, Created: time.Now().UTC().Truncate(time.Second), git: gitExe}
	final := filepath.Join(root, p.ID)
	p.dir = final + ".new"
	if err := fsafe.Mkdir(p.dir); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(p.dir)
		}
	}()
	if err := p.makeGitDir(ctx, branch); err != nil {
		return nil, err
	}
	if err := fill(p); err != nil {
		return nil, err
	}
	// The project's folder comes last, and only an empty one is removed
	// again should the last step fail.
	if err := os.Mkdir(folder, 0o755); err != nil {
		return nil, refuse("%s cannot be made: %v", folder, unwrap(err))
	}
	defer func() {
		if err != nil {
			os.Remove(folder)
		}
	}()
	if p.Volume, p.File, err = identity(folder); err != nil {
		return nil, err
	}
	if err := p.writeRecord(); err != nil {
		return nil, err
	}
	if err := fsafe.RenameDir(p.dir, final); err != nil {
		return nil, err
	}
	p.dir = final
	return p, fsafe.SyncDir(root)
}

// writeRecord writes the project's record, whole or not at all.
func (p *Project) writeRecord() error {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return p.replace(recordFile, append(b, '\n'))
}

// replace writes a file of the project's private folder anew, in one step.
func (p *Project) replace(file string, b []byte) error {
	name := filepath.Join(p.dir, file)
	os.Remove(name + ".new") // left by a crash
	if err := writeNew(name+".new", b); err != nil {
		return err
	}
	if err := fsafe.Replace(name+".new", name); err != nil {
		return err
	}
	return fsafe.SyncDir(p.dir)
}

// SetAccount records who signed in for this project.
func (p *Project) SetAccount(a auth.Account) error {
	if a.ID <= 0 || a.Login == "" {
		return nil
	}
	p.Account = &Account{ID: a.ID, Login: a.Login, Name: a.Name}
	return p.writeRecord()
}

// makeGitDir makes the empty repository: no template, so no hooks, and
// the ignore list from the first moment (S8).
func (p *Project) makeGitDir(ctx context.Context, branch string) error {
	if branch == "" {
		branch = "main"
	}
	gd := p.GitDir()
	if _, err := p.run(ctx, []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"},
		"init", "--quiet", "--bare", "--template=", "--object-format=sha1", "--initial-branch="+branch, gd); err != nil {
		return err
	}
	for _, kv := range [][2]string{{"core.bare", "false"}, {"remote.origin.url", "https://github.com/" + p.Repo + ".git"},
		{"remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*"}} {
		if _, err := p.run(ctx, []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"},
			"config", "--file", filepath.Join(gd, "config"), kv[0], kv[1]); err != nil {
			return err
		}
	}
	if err := fsafe.MkdirAll(filepath.Join(gd, "info")); err != nil {
		return err
	}
	return writeNew(filepath.Join(gd, "info", "exclude"), []byte(exclude))
}

// run runs git outside the project's folder, for making the metadata.
func (p *Project) run(ctx context.Context, env []string, args ...string) (string, error) {
	c := exec.Command(p.git, args...)
	c.Dir = p.dir
	c.Env = winproc.Env(baseEnv(p.git), env...)
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := winproc.Run(ctx, c, time.Minute); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

func writeNew(name string, b []byte) error {
	f, err := fsafe.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// identity says which folder path is.
func identity(path string) (volume uint32, file uint64, err error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, err
	}
	h, err := syscall.CreateFile(name, winsys.FileReadAttributes, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return 0, 0, err
	}
	defer syscall.CloseHandle(h)
	s, err := winsys.Stat(h)
	if err != nil {
		return 0, 0, err
	}
	if s.Attributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 || s.Attributes&syscall.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return 0, 0, refuse("%s is not a plain folder", path)
	}
	return s.Volume, s.Index, nil
}

// Errors of a project whose folder is not what it was. Its history and
// recovery copies are still there.
var (
	ErrFolderGone     = errors.New("the project's folder is gone")
	ErrFolderReplaced = errors.New("another folder is in the place of the project's")
)

// Open opens the project id and checks that its folder is still the one
// Gitbox made. With ErrFolderGone or ErrFolderReplaced the project comes
// back too, for what can be done without the folder.
func Open(root, id string) (*Project, error) {
	p, err := load(root, id)
	if err != nil {
		return nil, err
	}
	if p.git, err = FindGit(); err != nil {
		return nil, err
	}
	return p, p.CheckFolder()
}

// CheckFolder is whether the project's folder is still the one Gitbox
// made: every step asks again, because the user can move it at any time.
func (p *Project) CheckFolder() error {
	v, f, err := identity(p.Folder)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ERROR_PATH_NOT_FOUND):
		return fmt.Errorf("%w: %s", ErrFolderGone, p.Folder)
	case errors.Is(err, ErrRefused):
		return fmt.Errorf("%w: %s", ErrFolderReplaced, p.Folder)
	case err != nil:
		return err
	case v != p.Volume || f != p.File:
		return fmt.Errorf("%w: %s", ErrFolderReplaced, p.Folder)
	}
	return nil
}

func load(root, id string) (*Project, error) {
	if !idRe.MatchString(id) {
		return nil, fmt.Errorf("%q is not a project", id)
	}
	dir := filepath.Join(root, id)
	for _, d := range []string{dir, filepath.Join(dir, "git")} {
		fi, err := fsafe.Lstat(d)
		if err != nil {
			return nil, err
		}
		if !fi.IsDir() || !fi.Mine || fi.Others != 0 {
			return nil, fmt.Errorf("%s is not a private folder of yours (%s, %s)", d, fi.Owner, fi.Note())
		}
	}
	f, err := fsafe.OpenFile(filepath.Join(dir, recordFile), os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxRecord+1))
	if err != nil {
		return nil, err
	}
	p := &Project{}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(p); err != nil || dec.More() || len(b) > maxRecord {
		return nil, fmt.Errorf("the record of project %s is damaged", id)
	}
	repo, err := workspace.ParseID(p.Repo)
	if err != nil || repo.Owner == "" || p.ID != id || !filepath.IsAbs(p.Folder) || filepath.Clean(p.Folder) != p.Folder {
		return nil, fmt.Errorf("the record of project %s is damaged", id)
	}
	p.dir = dir
	return p, nil
}

// List returns the projects on this PC, oldest first, with those whose
// folder is gone. bad names what looks like a project and is not whole.
func List(root string) (all []*Project, bad []string, err error) {
	ents, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	for _, e := range ents {
		if !idRe.MatchString(e.Name()) {
			continue
		}
		p, err := load(root, e.Name())
		if err != nil {
			bad = append(bad, e.Name())
			continue
		}
		all = append(all, p)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Created.Before(all[j].Created) })
	return all, bad, nil
}

// Find is the project on this PC with that ID.
func Find(root, id string) (*Project, error) {
	if !idRe.MatchString(id) {
		return nil, errors.New("no project has that number")
	}
	return load(root, id)
}

func unwrap(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
