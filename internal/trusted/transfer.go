// Package trusted is Gitbox's Trusted Mode (D-071 to D-077): the user's
// own repository and tools on the host, and a sandbox only for the step
// that reaches GitHub with a credential.
package trusted

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// Transfer is a transfer repository (D-072): a bare repository that
// Gitbox writes by hand, so no git, template or configuration of the
// user's has a part in making it. Its objects/info/alternates lists the
// native repository's objects, which the network step's sandbox binds
// read-only at the same path. It is made for one network step and
// removed after it.
type Transfer struct {
	Dir     string // the bare repository, bound as /workspace
	Objects string // the native repository's objects directory, resolved
}

// ObjectFormats are the object formats a transfer repository can take.
var ObjectFormats = map[string]bool{"sha1": true, "sha256": true}

// NewTransfer makes a transfer repository at dir, a directory that must
// not exist yet, for the native repository whose objects directory is
// objects and whose object format is format, both from ObjectsOf. It is
// refused when objects has become, or is reached through, a symbolic
// link since then.
func NewTransfer(dir, objects, format string) (*Transfer, error) {
	if !ObjectFormats[format] {
		return nil, fmt.Errorf("transfer repository: unknown object format %q", format)
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !filepath.IsAbs(objects) {
		return nil, errors.New("transfer repository: paths must be absolute")
	}
	obj, err := filepath.EvalSymlinks(objects)
	if err != nil {
		return nil, fmt.Errorf("transfer repository: the native objects: %w", err)
	}
	if obj != objects {
		return nil, refuse("%s now leads to %s; Gitbox does not show another folder to the sandbox that reaches GitHub", objects, obj)
	}
	if fi, err := os.Stat(obj); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("transfer repository: %s is not a directory", obj)
	}
	if strings.ContainsAny(obj, "\n\r") || filepath.Clean(obj) != obj {
		return nil, fmt.Errorf("transfer repository: unusable path %q", obj)
	}
	if within(obj, dir) || within(dir, obj) {
		return nil, errors.New("transfer repository: overlaps the native objects")
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, fmt.Errorf("transfer repository: %w", err)
	}
	t := &Transfer{Dir: dir, Objects: obj}
	if err := t.write(format); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("transfer repository: %w", err)
	}
	return t, nil
}

func (t *Transfer) write(format string) error {
	for _, d := range []string{"objects", "objects/info", "objects/pack", "refs", "refs/heads", "refs/tags", "refs/remotes"} {
		if err := os.Mkdir(filepath.Join(t.Dir, d), 0o700); err != nil {
			return err
		}
	}
	files := map[string]string{
		"HEAD":                    "ref: refs/heads/main\n",
		"config":                  Config(format),
		"objects/info/alternates": t.Objects + "\n",
	}
	for name, body := range files {
		if err := writeNew(filepath.Join(t.Dir, name), body); err != nil {
			return err
		}
	}
	return nil
}

// Config is the transfer repository's configuration file.
func Config(format string) string {
	var b strings.Builder
	b.WriteString("[core]\n\tbare = true\n\tlogAllRefUpdates = false\n")
	if format == "sha1" {
		b.WriteString("\trepositoryformatversion = 0\n")
	} else {
		b.WriteString("\trepositoryformatversion = 1\n[extensions]\n\tobjectFormat = " + format + "\n")
	}
	for _, kv := range gitop.TransferConfig {
		if gitop.TransferFileSkips[kv[0]] {
			continue
		}
		i := strings.LastIndexByte(kv[0], '.')
		sec, key := kv[0][:i], kv[0][i+1:]
		if j := strings.IndexByte(sec, '.'); j >= 0 {
			sec = sec[:j] + ` "` + sec[j+1:] + `"`
		}
		fmt.Fprintf(&b, "[%s]\n\t%s = %q\n", sec, key, kv[1])
	}
	return b.String()
}

// Seed writes refs, name to commit id, into the transfer repository as
// its packed-refs, before anything else writes a reference there. The
// network step's fetch offers them to GitHub as what it already has.
func (t *Transfer) Seed(refs map[string]string) error {
	names := make([]string, 0, len(refs))
	for name, id := range refs {
		if !validRef(name) || !gitop.ValidID(id) {
			return fmt.Errorf("transfer repository: unusable reference %q", name)
		}
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("# pack-refs with: sorted\n")
	for _, n := range names {
		b.WriteString(refs[n] + " " + n + "\n")
	}
	return writeNew(filepath.Join(t.Dir, "packed-refs"), b.String())
}

// validRef says whether name is a full reference name Gitbox writes:
// under refs/, valid for git, and with no part that reads as an option.
func validRef(name string) bool {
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

// Remove deletes the transfer repository.
func (t *Transfer) Remove() error {
	if t == nil || t.Dir == "" {
		return errors.New("transfer repository: nothing to remove")
	}
	// Only a directory Gitbox made: a transfer repository has an
	// alternates file it wrote, and no work tree.
	if _, err := os.Lstat(filepath.Join(t.Dir, "objects", "info", "alternates")); err != nil {
		return fmt.Errorf("transfer repository: %s is not one", t.Dir)
	}
	if _, err := os.Lstat(filepath.Join(t.Dir, ".git")); err == nil {
		return fmt.Errorf("transfer repository: %s is not one", t.Dir)
	}
	return os.RemoveAll(t.Dir)
}

func writeNew(path, body string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(body); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// within says whether path is root or inside it.
func within(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, "../")))
}
